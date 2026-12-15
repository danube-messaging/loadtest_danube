package config

import (
	"fmt"
	"strings"
	"time"
)

// Validate checks a Config for structural and semantic errors.
func Validate(cfg *Config) []error {
	var errs []error

	if strings.TrimSpace(cfg.Name) == "" {
		errs = append(errs, fmt.Errorf("name is required"))
	}
	if strings.TrimSpace(cfg.Danube.ServiceURL) == "" {
		errs = append(errs, fmt.Errorf("danube.service_url is required"))
	}

	if (cfg.Danube.TLSCert != "") != (cfg.Danube.TLSKey != "") {
		errs = append(errs, fmt.Errorf("danube.tls_cert and danube.tls_key must both be set for mTLS"))
	}

	warmup, dur, drain, rep, err := cfg.Execution.Durations()
	if err != nil {
		errs = append(errs, err)
	} else {
		if warmup < 0 {
			errs = append(errs, fmt.Errorf("execution.warmup must be >= 0"))
		}
		if dur <= 0 {
			errs = append(errs, fmt.Errorf("execution.duration must be > 0"))
		}
		if drain < 0 {
			errs = append(errs, fmt.Errorf("execution.drain must be >= 0"))
		}
		if rep <= 0 {
			errs = append(errs, fmt.Errorf("execution.report_interval must be > 0"))
		}
	}

	switch cfg.Mode {
	case "pubsub":
		errs = append(errs, validatePubSub(cfg)...)
	case "request_reply":
		errs = append(errs, validateRequestReply(cfg)...)
	default:
		errs = append(errs, fmt.Errorf("invalid mode %q (expected pubsub or request_reply)", cfg.Mode))
	}

	return errs
}

func validatePubSub(cfg *Config) []error {
	var errs []error
	topicSet := make(map[string]Topic, len(cfg.Topics))
	for _, t := range cfg.Topics {
		if t.Name == "" {
			errs = append(errs, fmt.Errorf("topic name cannot be empty"))
			continue
		}
		if _, dup := topicSet[t.Name]; dup {
			errs = append(errs, fmt.Errorf("duplicate topic %q", t.Name))
		}
		if t.Partitions < 0 {
			errs = append(errs, fmt.Errorf("topic %q partitions must be >= 0", t.Name))
		}
		if t.Schema != nil {
			switch strings.ToLower(t.Schema.Type) {
			case "json_schema", "avro":
				if strings.TrimSpace(t.Schema.Definition) == "" {
					errs = append(errs, fmt.Errorf("topic %q schema.definition is required for %s", t.Name, t.Schema.Type))
				}
			case "bytes", "string", "number":
			default:
				errs = append(errs, fmt.Errorf("topic %q unsupported schema.type %q (json_schema, avro, bytes, string, number)", t.Name, t.Schema.Type))
			}
			switch t.Schema.ValidationPolicy {
			case "", "none", "warn", "enforce":
			default:
				errs = append(errs, fmt.Errorf("topic %q unsupported schema.validation_policy %q (none, warn, enforce)", t.Name, t.Schema.ValidationPolicy))
			}
			if t.Schema.ValidationPolicy != "" && !t.Schema.NeedsRegistration() {
				errs = append(errs, fmt.Errorf("topic %q schema.validation_policy needs a json_schema or avro schema", t.Name))
			}
		}
		topicSet[t.Name] = t
	}

	if len(cfg.Producers) == 0 && len(cfg.Consumers) == 0 {
		errs = append(errs, fmt.Errorf("pubsub mode requires at least one producer or consumer group"))
	}

	for _, p := range cfg.Producers {
		if p.Topic == "" {
			errs = append(errs, fmt.Errorf("producer %q topic is required", p.Name))
		} else if _, ok := topicSet[p.Topic]; !ok {
			errs = append(errs, fmt.Errorf("producer %q references undeclared topic %q", p.Name, p.Topic))
		}
		if p.Count <= 0 {
			errs = append(errs, fmt.Errorf("producer %q count must be > 0", p.Name))
		}
		if p.Concurrency <= 0 {
			errs = append(errs, fmt.Errorf("producer %q concurrency must be > 0", p.Name))
		}
		if p.MessageSize < 24 {
			errs = append(errs, fmt.Errorf("producer %q message_size must be >= 24 bytes", p.Name))
		}
		if p.KeyCount < 0 {
			errs = append(errs, fmt.Errorf("producer %q key_count must be >= 0", p.Name))
		}
	}

	for _, c := range cfg.Consumers {
		if c.Topic == "" {
			errs = append(errs, fmt.Errorf("consumer %q topic is required", c.Name))
		} else if _, ok := topicSet[c.Topic]; !ok {
			errs = append(errs, fmt.Errorf("consumer %q references undeclared topic %q", c.Name, c.Topic))
		}
		if c.Subscription == "" {
			errs = append(errs, fmt.Errorf("consumer %q subscription is required", c.Name))
		}
		switch strings.ToLower(c.SubscriptionType) {
		case "exclusive", "shared", "failover", "key_shared":
		default:
			errs = append(errs, fmt.Errorf("consumer %q invalid subscription_type %q", c.Name, c.SubscriptionType))
		}
		switch strings.ToLower(c.InitialPosition) {
		case "latest", "earliest", "":
		default:
			errs = append(errs, fmt.Errorf("consumer %q invalid initial_position %q", c.Name, c.InitialPosition))
		}
		if c.Count <= 0 {
			errs = append(errs, fmt.Errorf("consumer %q count must be > 0", c.Name))
		}
	}

	return errs
}

func validateRequestReply(cfg *Config) []error {
	var errs []error
	rr := cfg.RequestReply
	if rr == nil {
		return []error{fmt.Errorf("request_reply block is required when mode is request_reply")}
	}
	if rr.RequestTopic == "" {
		errs = append(errs, fmt.Errorf("request_reply.request_topic is required"))
	}
	if rr.ReplyTopic == "" {
		errs = append(errs, fmt.Errorf("request_reply.reply_topic is required"))
	}
	if rr.Responders <= 0 {
		errs = append(errs, fmt.Errorf("request_reply.responders must be > 0"))
	}
	if rr.Callers <= 0 {
		errs = append(errs, fmt.Errorf("request_reply.callers must be > 0"))
	}
	if rr.MessageSize < 24 {
		errs = append(errs, fmt.Errorf("request_reply.message_size must be >= 24 bytes"))
	}
	if d, err := time.ParseDuration(rr.Timeout); err != nil || d <= 0 {
		errs = append(errs, fmt.Errorf("request_reply.timeout must be a positive duration"))
	}
	return errs
}

