package config

import "testing"

func TestValidatePubSubAndDefaults(t *testing.T) {
	cfg := &Config{
		Name: "test-pubsub",
		Topics: []Topic{
			{Name: "/default/orders", Partitions: 3, Reliable: true},
		},
		Producers: []ProducerGroup{
			{Name: "p", Topic: "/default/orders", Count: 1, KeyCount: 8},
		},
		Consumers: []ConsumerGroup{
			{Name: "c", Topic: "/default/orders", Subscription: "sub", SubscriptionType: "key_shared", Count: 2},
		},
	}
	cfg.ApplyDefaults()
	if errs := Validate(cfg); len(errs) != 0 {
		t.Fatalf("expected valid config, got %v", errs)
	}
	if cfg.Danube.ServiceURL == "" || cfg.Execution.Duration == "" {
		t.Fatalf("expected defaults applied: %+v", cfg)
	}
}

func TestValidateRequestReplyAndErrors(t *testing.T) {
	cfg := &Config{
		Name: "test-rr",
		Mode: "request_reply",
		RequestReply: &RequestReplyConfig{
			RequestTopic: "/default/req",
			ReplyTopic:   "/default/rep",
			Responders:   1,
			Callers:      1,
		},
	}
	cfg.ApplyDefaults()
	if errs := Validate(cfg); len(errs) != 0 {
		t.Fatalf("expected valid request_reply config, got %v", errs)
	}

	bad := &Config{Name: "bad", Mode: "unknown"}
	bad.ApplyDefaults()
	if errs := Validate(bad); len(errs) == 0 {
		t.Fatalf("expected validation error for unknown mode")
	}
}

