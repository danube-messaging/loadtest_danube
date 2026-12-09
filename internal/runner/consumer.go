package runner

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	danube "github.com/danube-messaging/danube-go"
	"github.com/danube-messaging/danube-go/proto"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
	"github.com/danube-messaging/loadtest_danube/internal/payload"
)

type preparedConsumer struct {
	group    config.ConsumerGroup
	consumer *danube.Consumer
	stream   chan *proto.StreamMessage
}

type consumerPool struct {
	client    *danube.DanubeClient
	workers   []*preparedConsumer
	collector *metrics.Collector
	measuring *atomic.Bool
}

func setupConsumers(ctx context.Context, cfg *config.Config, m *metrics.Collector, measuring *atomic.Bool) (*consumerPool, error) {
	client, err := buildClient(cfg.Danube)
	if err != nil {
		return nil, fmt.Errorf("consumer client: %w", err)
	}

	pool := &consumerPool{
		client:    client,
		collector: m,
		measuring: measuring,
	}

	for _, cg := range cfg.Consumers {
		subType := mapSubType(cg.SubscriptionType)
		initPos := mapInitialPosition(cg.InitialPosition)

		for i := 0; i < cg.Count; i++ {
			baseName := cg.Name
			if baseName == "" {
				baseName = "consumer"
			}
			consName := fmt.Sprintf("%s-%d", baseName, i)

			b := client.NewConsumer().
				WithConsumerName(consName).
				WithTopic(cg.Topic).
				WithSubscription(cg.Subscription).
				WithSubscriptionType(subType).
				WithInitialPosition(initPos)

			if len(cg.KeyFilters) > 0 {
				b = b.WithKeyFilters(cg.KeyFilters)
			}

			cons, err := b.Build()
			if err != nil {
				pool.closeAll()
				return nil, fmt.Errorf("build consumer %s: %w", consName, err)
			}

			if err := subscribeWithRetry(ctx, cons); err != nil {
				cons.Close()
				pool.closeAll()
				return nil, fmt.Errorf("subscribe consumer %s: %w", consName, err)
			}

			stream, err := cons.Receive(ctx)
			if err != nil {
				cons.Close()
				pool.closeAll()
				return nil, fmt.Errorf("receive consumer %s: %w", consName, err)
			}

			pool.workers = append(pool.workers, &preparedConsumer{
				group:    cg,
				consumer: cons,
				stream:   stream,
			})
		}
	}

	return pool, nil
}

func (p *consumerPool) start(consumeCtx context.Context, wg *sync.WaitGroup) {
	for _, w := range p.workers {
		wg.Add(1)
		go func(wc *preparedConsumer) {
			defer wg.Done()
			p.runWorker(consumeCtx, wc)
		}(w)
	}
}

func (p *consumerPool) runWorker(ctx context.Context, w *preparedConsumer) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-w.stream:
			if !ok {
				return
			}

			if p.measuring.Load() {
				nowNs := time.Now().UnixNano()
				hdr, decoded := payload.Decode(msg.GetPayload())

				var e2eUs int64 = -1
				if decoded && hdr.SendUnixNano > 0 {
					e2eUs = (nowNs - hdr.SendUnixNano) / 1000
					if e2eUs < 0 {
						e2eUs = 0
					}
				} else if pub := msg.GetPublishTime(); pub > 0 {
					latMs := time.Now().UnixMilli() - int64(pub)
					if latMs >= 0 {
						e2eUs = latMs * 1000
					}
				}

				p.collector.RecordReceive(uint64(len(msg.GetPayload())), e2eUs, msg.GetDeliveryCount() > 1)
				if decoded && hdr.Seq > 0 {
					p.collector.RecordSeq(w.group.Topic, w.group.Subscription, hdr.ProducerIdx, hdr.Seq)
					if rk := msg.GetRoutingKey(); rk != "" {
						p.collector.RecordKeySeq(w.group.Topic, w.group.Subscription, hdr.ProducerIdx, rk, hdr.Seq)
					}
				}
			}

			if _, err := w.consumer.Ack(ctx, msg); err != nil {
				if ctx.Err() != nil {
					return
				}
				p.collector.RecordError("ack")
				log.Printf("ack error topic=%s sub=%s: %v", w.group.Topic, w.group.Subscription, err)
			}
		}
	}
}

func (p *consumerPool) closeAll() {
	for _, w := range p.workers {
		w.consumer.Close()
	}
	if p.client != nil {
		_ = p.client.Close()
	}
}

func subscribeWithRetry(ctx context.Context, cons *danube.Consumer) error {
	const (
		maxAttempts = 15
		backoff     = 200 * time.Millisecond
	)
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if lastErr = cons.Subscribe(ctx); lastErr == nil {
			return nil
		}
		time.Sleep(backoff)
	}
	return lastErr
}

func mapSubType(s string) danube.SubType {
	switch strings.ToLower(s) {
	case "exclusive":
		return danube.Exclusive
	case "shared":
		return danube.Shared
	case "failover":
		return danube.FailOver
	case "key_shared":
		return danube.KeyShared
	default:
		return danube.Exclusive
	}
}

func mapInitialPosition(s string) danube.InitialPosition {
	if strings.EqualFold(s, "earliest") {
		return danube.InitialPositionEarliest
	}
	return danube.InitialPositionLatest
}

