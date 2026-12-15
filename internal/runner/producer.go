package runner

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	danube "github.com/danube-messaging/danube-go"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
	"github.com/danube-messaging/loadtest_danube/internal/payload"
)

type preparedProducer struct {
	group    config.ProducerGroup
	topicCfg config.Topic
	producer *danube.Producer
	baseIdx  uint32
}

type producerPool struct {
	client    *danube.DanubeClient
	workers   []*preparedProducer
	collector *metrics.Collector
	measuring *atomic.Bool
}

func setupProducers(ctx context.Context, cfg *config.Config, m *metrics.Collector, measuring *atomic.Bool) (*producerPool, error) {
	client, err := buildClient(cfg.Danube)
	if err != nil {
		return nil, fmt.Errorf("producer client: %w", err)
	}

	topicByName := make(map[string]config.Topic, len(cfg.Topics))
	registered := make(map[string]bool)
	for _, t := range cfg.Topics {
		topicByName[t.Name] = t
		if t.Schema != nil && t.Schema.NeedsRegistration() {
			subject := t.SchemaSubject()
			if !registered[subject] {
				if err := registerSchema(ctx, client, t); err != nil {
					_ = client.Close()
					return nil, fmt.Errorf("register schema %s: %w", subject, err)
				}
				registered[subject] = true
			}
		}
	}

	pool := &producerPool{
		client:    client,
		collector: m,
		measuring: measuring,
	}

	var nextSenderIdx uint32
	for _, pg := range cfg.Producers {
		tcfg := topicByName[pg.Topic]
		for i := 0; i < pg.Count; i++ {
			baseName := pg.Name
			if baseName == "" {
				baseName = "producer"
			}
			prodName := fmt.Sprintf("%s-%d", baseName, i)

			b := client.NewProducer().
				WithName(prodName).
				WithTopic(pg.Topic)

			if tcfg.Partitions > 0 {
				b = b.WithPartitions(int32(tcfg.Partitions))
			}
			if tcfg.Reliable {
				b = b.WithReliableDispatch()
			}
			if tcfg.Schema != nil && tcfg.Schema.NeedsRegistration() {
				b = b.WithSchemaSubject(tcfg.SchemaSubject())
			}

			prod, err := b.Build()
			if err != nil {
				pool.closeAll()
				return nil, fmt.Errorf("build producer %s: %w", prodName, err)
			}
			if err := prod.Create(ctx); err != nil {
				pool.closeAll()
				return nil, fmt.Errorf("create producer %s: %w", prodName, err)
			}

			pool.workers = append(pool.workers, &preparedProducer{
				group:    pg,
				topicCfg: tcfg,
				producer: prod,
				baseIdx:  nextSenderIdx,
			})
			nextSenderIdx += uint32(pg.Concurrency)
		}
	}

	if err := bindSchemas(ctx, client, cfg); err != nil {
		pool.closeAll()
		return nil, err
	}
	return pool, nil
}

// bindSchemas binds topics to their subject where the scenario asks for a
// validation policy. Producers never bind a topic, and a topic must exist to be
// bound, so this runs after the producers created their topics.
func bindSchemas(ctx context.Context, client *danube.DanubeClient, cfg *config.Config) error {
	produced := make(map[string]bool, len(cfg.Producers))
	for _, pg := range cfg.Producers {
		produced[pg.Topic] = true
	}
	for _, t := range cfg.Topics {
		if t.Schema == nil || t.Schema.ValidationPolicy == "" || !produced[t.Name] {
			continue
		}
		_, err := client.Schema().ConfigureTopicSchema(ctx, t.Name, t.SchemaSubject(), t.Schema.ValidationPolicy, false)
		if err != nil {
			return fmt.Errorf("bind topic %s to schema %s: %w", t.Name, t.SchemaSubject(), err)
		}
	}
	return nil
}

func (p *producerPool) start(sendCtx context.Context, wg *sync.WaitGroup) {
	for _, w := range p.workers {
		for c := 0; c < w.group.Concurrency; c++ {
			senderIdx := w.baseIdx + uint32(c)
			wg.Add(1)
			go func(wp *preparedProducer, idx uint32) {
				defer wg.Done()
				p.runSender(sendCtx, wp, idx)
			}(w, senderIdx)
		}
	}
}

func (p *producerPool) runSender(ctx context.Context, w *preparedProducer, senderIdx uint32) {
	var limiter *rate.Limiter
	if w.group.RatePerSecond > 0 {
		perGoroutine := float64(w.group.RatePerSecond) / float64(w.group.Concurrency)
		if perGoroutine < 1 {
			perGoroutine = 1
		}
		burst := int(perGoroutine)
		if burst < 1 {
			burst = 1
		}
		limiter = rate.NewLimiter(rate.Limit(perGoroutine), burst)
	}

	gen := payload.NewGenerator(w.topicCfg.PayloadMode(), w.group.MessageSize, senderIdx)
	var seq uint64
	var keyCounter uint64

	for {
		if ctx.Err() != nil {
			return
		}
		if limiter != nil {
			if err := limiter.Wait(ctx); err != nil {
				return
			}
		}

		var sendSeq uint64
		if p.measuring.Load() {
			seq++
			sendSeq = seq
		}

		nowNs := time.Now().UnixNano()
		data := gen.Build(sendSeq, nowNs)

		start := time.Now()
		var err error
		if w.group.KeyCount > 0 {
			keyCounter++
			key := fmt.Sprintf("key-%d", keyCounter%uint64(w.group.KeyCount))
			_, err = w.producer.SendWithKey(ctx, data, nil, key)
		} else {
			_, err = w.producer.Send(ctx, data, nil)
		}
		latUs := time.Since(start).Microseconds()

		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.collector.RecordError("send")
			log.Printf("send error topic=%s sender=%d: %v", w.group.Topic, senderIdx, err)
			time.Sleep(25 * time.Millisecond)
			continue
		}

		if p.measuring.Load() {
			p.collector.RecordSend(1, uint64(len(data)), latUs)
		}
	}
}

func (p *producerPool) closeAll() {
	for _, w := range p.workers {
		w.producer.Close()
	}
	if p.client != nil {
		_ = p.client.Close()
	}
}

func registerSchema(ctx context.Context, client *danube.DanubeClient, topicCfg config.Topic) error {
	schemaType, err := danube.ParseSchemaType(topicCfg.Schema.Type)
	if err != nil {
		return fmt.Errorf("invalid schema type %q: %w", topicCfg.Schema.Type, err)
	}
	b := client.Schema().RegisterSchema(topicCfg.SchemaSubject()).
		WithType(schemaType).
		WithDescription("loadtest schema")
	if topicCfg.Schema.Definition != "" {
		b = b.WithSchemaData([]byte(strings.TrimSpace(topicCfg.Schema.Definition)))
	}
	_, err = b.Execute(ctx)
	return err
}

