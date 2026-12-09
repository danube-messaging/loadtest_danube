package metrics

import "testing"

func TestCollectorHistogramsAndIntegrity(t *testing.T) {
	c := NewCollector()

	for i := uint64(1); i <= 100; i++ {
		c.RecordSend(1, 512, int64(i*100)) // 100us .. 10ms
		if i == 50 {
			continue // simulate loss of seq 50
		}
		c.RecordReceive(512, int64(i*200), i == 10)
		c.RecordSeq("/default/t", "sub", 0, i)
		if i == 25 {
			c.RecordSeq("/default/t", "sub", 0, 25) // simulate duplicate
		}
	}

	snap := c.Snapshot()
	if snap.MessagesSent != 100 || snap.MessagesReceived != 99 {
		t.Fatalf("unexpected counts: sent=%d recv=%d", snap.MessagesSent, snap.MessagesReceived)
	}
	if snap.EstimatedLoss != 1 {
		t.Fatalf("expected loss=1, got %d", snap.EstimatedLoss)
	}
	if snap.Duplicates != 1 {
		t.Fatalf("expected dup=1, got %d", snap.Duplicates)
	}
	if snap.Redeliveries != 1 {
		t.Fatalf("expected redeliveries=1, got %d", snap.Redeliveries)
	}
	if snap.PublishLatency.P99Ms <= snap.PublishLatency.P50Ms {
		t.Fatalf("expected pub p99 > p50: %+v", snap.PublishLatency)
	}
	if snap.E2ELatency.P99Ms <= snap.E2ELatency.P50Ms {
		t.Fatalf("expected e2e p99 > p50: %+v", snap.E2ELatency)
	}

	c.Reset()
	after := c.Snapshot()
	if after.MessagesSent != 0 || after.EstimatedLoss != 0 || after.PublishLatency.Samples != 0 {
		t.Fatalf("expected clean reset, got %+v", after)
	}
}

func TestCollectorKeyOrderingAndOutOfOrderWindow(t *testing.T) {
	c := NewCollector()

	// Out-of-order arrival of seq 1..10 should result in 0 loss
	for _, seq := range []uint64{1, 3, 2, 5, 4, 6} {
		c.RecordSeq("/default/t", "sub", 1, seq)
	}
	if snap := c.Snapshot(); snap.EstimatedLoss != 0 || snap.Duplicates != 0 {
		t.Fatalf("expected 0 loss/dup for out-of-order window, got loss=%d dup=%d", snap.EstimatedLoss, snap.Duplicates)
	}

	c.RecordKeySeq("/default/t", "ks", 0, "k1", 10)
	c.RecordKeySeq("/default/t", "ks", 0, "k1", 20)
	c.RecordKeySeq("/default/t", "ks", 0, "k1", 15) // violation!
	if snap := c.Snapshot(); snap.KeyOrderViolations != 1 {
		t.Fatalf("expected 1 key order violation, got %d", snap.KeyOrderViolations)
	}
}

