package runner

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	danube "github.com/danube-messaging/danube-go"
	"github.com/danube-messaging/danube-go/proto"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
	"github.com/danube-messaging/loadtest_danube/internal/payload"
)

func runRequestReply(rootCtx context.Context, cfg *config.Config, m *metrics.Collector) error {
	rr := cfg.RequestReply
	warmup, duration, _, reportEvery, err := cfg.Execution.Durations()
	if err != nil {
		return err
	}
	rpcTimeout, err := time.ParseDuration(rr.Timeout)
	if err != nil {
		return err
	}

	client, err := buildClient(cfg.Danube)
	if err != nil {
		return fmt.Errorf("request_reply client: %w", err)
	}
	defer client.Close()

	// Pre-create request and reply topics so the first RPC has zero topic-init cold skew.
	for _, t := range []string{rr.RequestTopic, rr.ReplyTopic} {
		initProd, err := client.NewProducer().
			WithTopic(t).
			WithName("rr-bench-init").
			Build()
		if err != nil {
			return err
		}
		if err := initProd.Create(rootCtx); err != nil {
			return err
		}
		initProd.Close()
	}

	respCtx, cancelResp := context.WithCancel(rootCtx)
	var respWg sync.WaitGroup
	var replyMu sync.Mutex
	replyProds := make(map[string]*danube.Producer)
	consumers := make([]*danube.Consumer, 0, rr.Responders)

	getReplyProducer := func(replyTopic string) (*danube.Producer, error) {
		replyMu.Lock()
		defer replyMu.Unlock()
		if p, ok := replyProds[replyTopic]; ok {
			return p, nil
		}
		p, err := client.NewProducer().
			WithTopic(replyTopic).
			WithName(fmt.Sprintf("rr-bench-reply-%d", len(replyProds))).
			Build()
		if err != nil {
			return nil, err
		}
		if err := p.Create(respCtx); err != nil {
			return nil, err
		}
		replyProds[replyTopic] = p
		return p, nil
	}

	cleanupResponders := func() {
		cancelResp()
		respWg.Wait()
		for _, c := range consumers {
			c.Close()
		}
		replyMu.Lock()
		for _, p := range replyProds {
			p.Close()
		}
		replyMu.Unlock()
	}
	defer cleanupResponders()

	for i := 0; i < rr.Responders; i++ {
		cons, err := client.NewConsumer().
			WithTopic(rr.RequestTopic).
			WithConsumerName(fmt.Sprintf("rr-responder-%d", i)).
			WithSubscription("rr-responders").
			WithSubscriptionType(danube.Shared).
			Build()
		if err != nil {
			return err
		}
		if err := subscribeWithRetry(respCtx, cons); err != nil {
			cons.Close()
			return err
		}
		stream, err := cons.Receive(respCtx)
		if err != nil {
			cons.Close()
			return err
		}
		consumers = append(consumers, cons)

		respWg.Add(1)
		go func(c *danube.Consumer, ch <-chan *proto.StreamMessage) {
			defer respWg.Done()
			for {
				select {
				case <-respCtx.Done():
					return
				case msg, ok := <-ch:
					if !ok {
						return
					}
					attrs := msg.GetAttributes()
					corrID := attrs[danube.AttrCorrelationID]
					replyTo := attrs[danube.AttrReplyTo]
					if replyTo == "" {
						replyTo = rr.ReplyTopic
					}
					rp, err := getReplyProducer(replyTo)
					if err != nil {
						if respCtx.Err() == nil {
							m.RecordError("reply_create")
						}
						continue
					}
					if _, err := rp.Send(respCtx, msg.GetPayload(), map[string]string{
						danube.AttrCorrelationID: corrID,
					}); err != nil {
						if respCtx.Err() == nil {
							m.RecordError("reply_send")
						}
					}
					if _, err := c.Ack(respCtx, msg); err != nil && respCtx.Err() == nil {
						m.RecordError("reply_ack")
					}
				}
			}
		}(cons, stream)
	}

	var measuring atomic.Bool
	callerCtx, cancelCallers := context.WithCancel(rootCtx)
	var callerWg sync.WaitGroup

	for i := 0; i < rr.Callers; i++ {
		callerWg.Add(1)
		go func(callerIdx uint32) {
			defer callerWg.Done()
			var limiter *rate.Limiter
			if rr.RatePerSecond > 0 {
				burst := rr.RatePerSecond
				if burst < 1 {
					burst = 1
				}
				limiter = rate.NewLimiter(rate.Limit(rr.RatePerSecond), burst)
			}

			gen := payload.NewGenerator("bytes", rr.MessageSize, callerIdx)
			var seq uint64
			for {
				if callerCtx.Err() != nil {
					return
				}
				if limiter != nil {
					if err := limiter.Wait(callerCtx); err != nil {
						return
					}
				}
				var sendSeq uint64
				if measuring.Load() {
					seq++
					sendSeq = seq
				}
				data := gen.Build(sendSeq, time.Now().UnixNano())
				start := time.Now()
				reply, err := client.RequestReply(callerCtx, rr.RequestTopic, rr.ReplyTopic, data, nil, rpcTimeout)
				latUs := time.Since(start).Microseconds()

				if err != nil {
					if callerCtx.Err() != nil {
						return
					}
					m.RecordError("request_reply")
					log.Printf("request_reply error caller=%d: %v", callerIdx, err)
					time.Sleep(25 * time.Millisecond)
					continue
				}
				if measuring.Load() {
					m.RecordSend(1, uint64(len(data)), latUs)
					m.RecordReceive(uint64(len(reply.GetPayload())), latUs, false)
				}
			}
		}(uint32(i))
	}

	if warmup > 0 {
		log.Printf("[%s] Warming up request_reply for %s...", cfg.Name, warmup)
		select {
		case <-rootCtx.Done():
			cancelCallers()
			callerWg.Wait()
			return rootCtx.Err()
		case <-time.After(warmup):
		}
	}

	m.Reset()
	measuring.Store(true)
	log.Printf("[%s] Measuring request_reply for %s...", cfg.Name, duration)

	reportTicker := time.NewTicker(reportEvery)
	defer reportTicker.Stop()
	measureTimer := time.NewTimer(duration)
	defer measureTimer.Stop()

	elapsed := 0.0
loop:
	for {
		select {
		case <-rootCtx.Done():
			break loop
		case <-measureTimer.C:
			break loop
		case <-reportTicker.C:
			iv := m.IntervalSnapshot()
			elapsed += iv.ElapsedSec
			log.Printf("[%s] t=%.0fs rpcs=%d rps=%.1f err=%d rtt(ms): p50=%.2f p95=%.2f p99=%.2f max=%.2f",
				cfg.Name, elapsed, iv.MessagesReceived, iv.RxMPS, iv.Errors,
				iv.E2ELatency.P50Ms, iv.E2ELatency.P95Ms, iv.E2ELatency.P99Ms, iv.E2ELatency.MaxMs)
		}
	}

	cancelCallers()
	callerWg.Wait()
	return nil
}
