package metrics

import (
	"sync"
	"sync/atomic"
	"time"

	hdr "github.com/HdrHistogram/hdrhistogram-go"
)

const (
	histMinUs   int64 = 1
	histMaxUs   int64 = 60_000_000 // 60s
	histSigFigs int   = 3
	maxAheadWin       = 65_536
)

type trackerKey struct {
	Topic        string
	Subscription string
	ProducerIdx  uint32
}

type keyOrderKey struct {
	Topic        string
	Subscription string
	ProducerIdx  uint32
	RoutingKey   string
}

type seqTracker struct {
	Min        uint64
	Max        uint64
	Base       uint64 // highest contiguous sequence seen starting from Min-1
	UniqueSeen uint64
	Duplicates uint64
	Ahead      map[uint64]struct{}
	Initialized bool
}

func (s *seqTracker) record(seq uint64) {
	if seq == 0 {
		return
	}
	if !s.Initialized {
		s.Initialized = true
		s.Min = seq
		s.Max = seq
		s.Base = seq
		s.UniqueSeen = 1
		s.Ahead = make(map[uint64]struct{}, 64)
		return
	}

	if seq < s.Min {
		s.Min = seq
	}
	if seq > s.Max {
		s.Max = seq
	}

	if seq <= s.Base {
		if seq >= s.Min {
			s.Duplicates++
		}
		return
	}

	if _, seen := s.Ahead[seq]; seen {
		s.Duplicates++
		return
	}

	s.UniqueSeen++
	if seq == s.Base+1 {
		s.Base = seq
		for {
			next := s.Base + 1
			if _, ok := s.Ahead[next]; ok {
				delete(s.Ahead, next)
				s.Base = next
			} else {
				break
			}
		}
		return
	}

	if len(s.Ahead) >= maxAheadWin {
		// Evict oldest window boundary if out-of-order window grows huge
		s.Base++
		delete(s.Ahead, s.Base)
	}
	s.Ahead[seq] = struct{}{}
}

func (s *seqTracker) loss() uint64 {
	if !s.Initialized || s.Max < s.Min {
		return 0
	}
	expected := s.Max - s.Min + 1
	if expected > s.UniqueSeen {
		return expected - s.UniqueSeen
	}
	return 0
}

// Collector aggregates thread-safe throughput, HDR latency histograms, integrity, and errors.
type Collector struct {
	start        time.Time
	lastInterval time.Time

	sent               atomic.Uint64
	received           atomic.Uint64
	bytesSent          atomic.Uint64
	bytesReceived      atomic.Uint64
	redeliveries       atomic.Uint64
	keyOrderViolations atomic.Uint64
	errors             atomic.Uint64

	intervalSent     atomic.Uint64
	intervalReceived atomic.Uint64
	intervalBytesTx  atomic.Uint64
	intervalBytesRx  atomic.Uint64
	intervalErrors   atomic.Uint64

	mu              sync.Mutex
	pubHist         *hdr.Histogram
	e2eHist         *hdr.Histogram
	intervalPubHist *hdr.Histogram
	intervalE2EHist *hdr.Histogram
	errorsByKind    map[string]uint64
	trackers        map[trackerKey]*seqTracker
	keyLastSeq      map[keyOrderKey]uint64
}

// NewCollector creates a ready Collector instance.
func NewCollector() *Collector {
	now := time.Now()
	return &Collector{
		start:           now,
		lastInterval:    now,
		pubHist:         hdr.New(histMinUs, histMaxUs, histSigFigs),
		e2eHist:         hdr.New(histMinUs, histMaxUs, histSigFigs),
		intervalPubHist: hdr.New(histMinUs, histMaxUs, histSigFigs),
		intervalE2EHist: hdr.New(histMinUs, histMaxUs, histSigFigs),
		errorsByKind:    make(map[string]uint64),
		trackers:        make(map[trackerKey]*seqTracker),
		keyLastSeq:      make(map[keyOrderKey]uint64),
	}
}

// Reset clears all counters, histograms, and integrity trackers (used after warmup).
func (c *Collector) Reset() {
	now := time.Now()
	c.sent.Store(0)
	c.received.Store(0)
	c.bytesSent.Store(0)
	c.bytesReceived.Store(0)
	c.redeliveries.Store(0)
	c.keyOrderViolations.Store(0)
	c.errors.Store(0)
	c.intervalSent.Store(0)
	c.intervalReceived.Store(0)
	c.intervalBytesTx.Store(0)
	c.intervalBytesRx.Store(0)
	c.intervalErrors.Store(0)

	c.mu.Lock()
	c.start = now
	c.lastInterval = now
	c.pubHist.Reset()
	c.e2eHist.Reset()
	c.intervalPubHist.Reset()
	c.intervalE2EHist.Reset()
	c.errorsByKind = make(map[string]uint64)
	c.trackers = make(map[trackerKey]*seqTracker)
	c.keyLastSeq = make(map[keyOrderKey]uint64)
	c.mu.Unlock()
}

func (c *Collector) RecordSend(n uint64, bytes uint64, latencyUs int64) {
	c.sent.Add(n)
	c.bytesSent.Add(bytes)
	c.intervalSent.Add(n)
	c.intervalBytesTx.Add(bytes)
	if latencyUs >= 0 {
		v := clampUs(latencyUs)
		c.mu.Lock()
		_ = c.pubHist.RecordValue(v)
		_ = c.intervalPubHist.RecordValue(v)
		c.mu.Unlock()
	}
}

func (c *Collector) RecordReceive(bytes uint64, e2eUs int64, isRedelivery bool) {
	c.received.Add(1)
	c.bytesReceived.Add(bytes)
	c.intervalReceived.Add(1)
	c.intervalBytesRx.Add(bytes)
	if isRedelivery {
		c.redeliveries.Add(1)
	}
	if e2eUs >= 0 {
		v := clampUs(e2eUs)
		c.mu.Lock()
		_ = c.e2eHist.RecordValue(v)
		_ = c.intervalE2EHist.RecordValue(v)
		c.mu.Unlock()
	}
}

func (c *Collector) RecordSeq(topic, subscription string, producerIdx uint32, seq uint64) {
	if seq == 0 {
		return
	}
	k := trackerKey{Topic: topic, Subscription: subscription, ProducerIdx: producerIdx}
	c.mu.Lock()
	t, ok := c.trackers[k]
	if !ok {
		t = &seqTracker{}
		c.trackers[k] = t
	}
	t.record(seq)
	c.mu.Unlock()
}

func (c *Collector) RecordKeySeq(topic, subscription string, producerIdx uint32, routingKey string, seq uint64) {
	if seq == 0 || routingKey == "" {
		return
	}
	k := keyOrderKey{
		Topic:        topic,
		Subscription: subscription,
		ProducerIdx:  producerIdx,
		RoutingKey:   routingKey,
	}
	c.mu.Lock()
	if prev, ok := c.keyLastSeq[k]; ok && seq < prev {
		c.keyOrderViolations.Add(1)
	}
	if prev, ok := c.keyLastSeq[k]; !ok || seq > prev {
		c.keyLastSeq[k] = seq
	}
	c.mu.Unlock()
}

func (c *Collector) RecordError(kind string) {
	c.errors.Add(1)
	c.intervalErrors.Add(1)
	c.mu.Lock()
	c.errorsByKind[kind]++
	c.mu.Unlock()
}

func (c *Collector) Counts() (sent, recv, errs uint64) {
	return c.sent.Load(), c.received.Load(), c.errors.Load()
}

// IntervalSnapshot returns stats for the interval since the previous call and resets interval accumulators.
func (c *Collector) IntervalSnapshot() Snapshot {
	now := time.Now()
	sent := c.intervalSent.Swap(0)
	recv := c.intervalReceived.Swap(0)
	bytesTx := c.intervalBytesTx.Swap(0)
	bytesRx := c.intervalBytesRx.Swap(0)
	errs := c.intervalErrors.Swap(0)

	c.mu.Lock()
	elapsed := now.Sub(c.lastInterval).Seconds()
	if elapsed <= 0 {
		elapsed = 1e-6
	}
	c.lastInterval = now
	pub := histStats(c.intervalPubHist)
	e2e := histStats(c.intervalE2EHist)
	c.intervalPubHist.Reset()
	c.intervalE2EHist.Reset()
	c.mu.Unlock()

	return Snapshot{
		ElapsedSec:     elapsed,
		MessagesSent:   sent,
		MessagesReceived: recv,
		BytesSent:      bytesTx,
		BytesReceived:  bytesRx,
		TxMPS:          float64(sent) / elapsed,
		RxMPS:          float64(recv) / elapsed,
		TxMBPerSec:     float64(bytesTx) / (1024 * 1024) / elapsed,
		RxMBPerSec:     float64(bytesRx) / (1024 * 1024) / elapsed,
		PublishLatency: pub,
		E2ELatency:     e2e,
		Errors:         errs,
	}
}

// Snapshot computes overall cumulative metrics for the measurement phase.
func (c *Collector) Snapshot() Snapshot {
	sent := c.sent.Load()
	recv := c.received.Load()
	bytesTx := c.bytesSent.Load()
	bytesRx := c.bytesReceived.Load()
	errs := c.errors.Load()

	c.mu.Lock()
	elapsed := time.Since(c.start).Seconds()
	if elapsed <= 0 {
		elapsed = 1e-6
	}
	pub := histStats(c.pubHist)
	e2e := histStats(c.e2eHist)

	var totalLoss, totalDup uint64
	breakdown := make([]IntegrityEntry, 0, len(c.trackers))
	for k, t := range c.trackers {
		if !t.Initialized {
			continue
		}
		l := t.loss()
		totalLoss += l
		totalDup += t.Duplicates
		breakdown = append(breakdown, IntegrityEntry{
			Topic:        k.Topic,
			Subscription: k.Subscription,
			ProducerIdx:  k.ProducerIdx,
			MinSeq:       t.Min,
			MaxSeq:       t.Max,
			UniqueSeen:   t.UniqueSeen,
			Loss:         l,
			Duplicates:   t.Duplicates,
		})
	}
	sortIntegrity(breakdown)

	errMap := make(map[string]uint64, len(c.errorsByKind))
	for k, v := range c.errorsByKind {
		errMap[k] = v
	}
	c.mu.Unlock()

	return Snapshot{
		ElapsedSec:         elapsed,
		MessagesSent:       sent,
		MessagesReceived:   recv,
		BytesSent:          bytesTx,
		BytesReceived:      bytesRx,
		TxMPS:              float64(sent) / elapsed,
		RxMPS:              float64(recv) / elapsed,
		TxMBPerSec:         float64(bytesTx) / (1024 * 1024) / elapsed,
		RxMBPerSec:         float64(bytesRx) / (1024 * 1024) / elapsed,
		PublishLatency:     pub,
		E2ELatency:         e2e,
		EstimatedLoss:      totalLoss,
		Duplicates:         totalDup,
		Redeliveries:       c.redeliveries.Load(),
		KeyOrderViolations: c.keyOrderViolations.Load(),
		Errors:             errs,
		ErrorsByKind:       errMap,
		IntegrityBreakdown: breakdown,
	}
}

func histStats(h *hdr.Histogram) LatencyStats {
	total := h.TotalCount()
	if total == 0 {
		return LatencyStats{}
	}
	return LatencyStats{
		Samples: total,
		MinMs:   float64(h.Min()) / 1000.0,
		P50Ms:   float64(h.ValueAtQuantile(50)) / 1000.0,
		P95Ms:   float64(h.ValueAtQuantile(95)) / 1000.0,
		P99Ms:   float64(h.ValueAtQuantile(99)) / 1000.0,
		P999Ms:  float64(h.ValueAtQuantile(99.9)) / 1000.0,
		MaxMs:   float64(h.Max()) / 1000.0,
	}
}

func clampUs(us int64) int64 {
	if us < histMinUs {
		return histMinUs
	}
	if us > histMaxUs {
		return histMaxUs
	}
	return us
}

