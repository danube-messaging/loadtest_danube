package runner

import (
	"testing"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
)

func TestExpectedTotalReceivesFanout(t *testing.T) {
	m := metrics.NewCollector()
	m.RecordSend(100, 102400, 500)

	cfg := &config.Config{
		Topics: []config.Topic{{Name: "/default/events"}},
		Consumers: []config.ConsumerGroup{
			{Topic: "/default/events", Subscription: "sub-a", Count: 1},
			{Topic: "/default/events", Subscription: "sub-b", Count: 1},
			{Topic: "/default/events", Subscription: "sub-c", Count: 2},
		},
	}

	if got := expectedTotalReceives(cfg, m); got != 300 {
		t.Fatalf("expected 300 total receives across 3 distinct subscriptions, got %d", got)
	}
}

