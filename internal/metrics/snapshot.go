package metrics

import "sort"

// LatencyStats summarizes microsecond-measured latencies converted to milliseconds.
type LatencyStats struct {
	Samples int64   `json:"samples"`
	MinMs   float64 `json:"min_ms"`
	P50Ms   float64 `json:"p50_ms"`
	P95Ms   float64 `json:"p95_ms"`
	P99Ms   float64 `json:"p99_ms"`
	P999Ms  float64 `json:"p999_ms"`
	MaxMs   float64 `json:"max_ms"`
}

// IntegrityEntry breaks down sequence completeness for one (topic, subscription, producer) stream.
type IntegrityEntry struct {
	Topic        string `json:"topic"`
	Subscription string `json:"subscription"`
	ProducerIdx  uint32 `json:"producer_idx"`
	MinSeq       uint64 `json:"min_seq"`
	MaxSeq       uint64 `json:"max_seq"`
	UniqueSeen   uint64 `json:"unique_seen"`
	Loss         uint64 `json:"loss"`
	Duplicates   uint64 `json:"duplicates"`
}

// Snapshot holds aggregated benchmark metrics over an elapsed window.
type Snapshot struct {
	ElapsedSec         float64           `json:"elapsed_sec"`
	MessagesSent       uint64            `json:"messages_sent"`
	MessagesReceived   uint64            `json:"messages_received"`
	BytesSent          uint64            `json:"bytes_sent"`
	BytesReceived      uint64            `json:"bytes_received"`
	TxMPS              float64           `json:"tx_mps"`
	RxMPS              float64           `json:"rx_mps"`
	TxMBPerSec         float64           `json:"tx_mb_per_sec"`
	RxMBPerSec         float64           `json:"rx_mb_per_sec"`
	PublishLatency     LatencyStats      `json:"publish_latency"`
	E2ELatency         LatencyStats      `json:"e2e_latency"`
	EstimatedLoss      uint64            `json:"estimated_loss"`
	Duplicates         uint64            `json:"duplicates"`
	Redeliveries       uint64            `json:"redeliveries"`
	KeyOrderViolations uint64            `json:"key_order_violations"`
	Errors             uint64            `json:"errors"`
	ErrorsByKind       map[string]uint64 `json:"errors_by_kind,omitempty"`
	IntegrityBreakdown []IntegrityEntry  `json:"integrity_breakdown,omitempty"`
}

func sortIntegrity(entries []IntegrityEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Topic != entries[j].Topic {
			return entries[i].Topic < entries[j].Topic
		}
		if entries[i].Subscription != entries[j].Subscription {
			return entries[i].Subscription < entries[j].Subscription
		}
		return entries[i].ProducerIdx < entries[j].ProducerIdx
	})
}

