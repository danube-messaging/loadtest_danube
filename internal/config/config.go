package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config defines a complete Danube benchmark scenario.
type Config struct {
	Name         string              `yaml:"name"`
	Description  string              `yaml:"description,omitempty"`
	Mode         string              `yaml:"mode,omitempty"` // pubsub (default) | request_reply
	Danube       DanubeConfig        `yaml:"danube"`
	Execution    ExecutionConfig     `yaml:"execution"`
	Topics       []Topic             `yaml:"topics,omitempty"`
	Producers    []ProducerGroup     `yaml:"producers,omitempty"`
	Consumers    []ConsumerGroup     `yaml:"consumers,omitempty"`
	RequestReply *RequestReplyConfig `yaml:"request_reply,omitempty"`
	Assertions   *AssertionsConfig   `yaml:"assertions,omitempty"`
}

type DanubeConfig struct {
	ServiceURL string `yaml:"service_url"`
	TLSCA      string `yaml:"tls_ca,omitempty"`
	TLSCert    string `yaml:"tls_cert,omitempty"`
	TLSKey     string `yaml:"tls_key,omitempty"`
	Token      string `yaml:"token,omitempty"`
}

type ExecutionConfig struct {
	Warmup         string `yaml:"warmup,omitempty"`
	Duration       string `yaml:"duration"`
	Drain          string `yaml:"drain,omitempty"`
	ReportInterval string `yaml:"report_interval,omitempty"`
	UniqueTopics   bool   `yaml:"unique_topics,omitempty"`
}

type Topic struct {
	Name       string        `yaml:"name"`
	Partitions int           `yaml:"partitions,omitempty"`
	Reliable   bool          `yaml:"reliable,omitempty"`
	Schema     *SchemaConfig `yaml:"schema,omitempty"`
}

type SchemaConfig struct {
	Subject    string `yaml:"subject,omitempty"`
	Type       string `yaml:"type"` // json_schema | avro | bytes | string | number
	Definition string `yaml:"definition,omitempty"`
	// ValidationPolicy binds the topic to the subject once producers created it:
	// none | warn | enforce. Empty leaves the topic unbound (producers never bind it).
	ValidationPolicy string `yaml:"validation_policy,omitempty"`
}

type ProducerGroup struct {
	Name          string `yaml:"name"`
	Topic         string `yaml:"topic"`
	Count         int    `yaml:"count"`
	Concurrency   int    `yaml:"concurrency,omitempty"`
	RatePerSecond int    `yaml:"rate_per_second,omitempty"` // 0 = unthrottled per-worker
	MessageSize   int    `yaml:"message_size,omitempty"`
	KeyCount      int    `yaml:"key_count,omitempty"` // > 0 uses SendWithKey across key-0..key-(N-1)
}

type ConsumerGroup struct {
	Name             string   `yaml:"name"`
	Topic            string   `yaml:"topic"`
	Subscription     string   `yaml:"subscription"`
	SubscriptionType string   `yaml:"subscription_type"`          // exclusive | shared | failover | key_shared
	InitialPosition  string   `yaml:"initial_position,omitempty"` // latest (default) | earliest
	KeyFilters       []string `yaml:"key_filters,omitempty"`
	Count            int      `yaml:"count"`
}

type RequestReplyConfig struct {
	RequestTopic  string `yaml:"request_topic"`
	ReplyTopic    string `yaml:"reply_topic"`
	Responders    int    `yaml:"responders"`
	Callers       int    `yaml:"callers"`
	RatePerSecond int    `yaml:"rate_per_second,omitempty"`
	MessageSize   int    `yaml:"message_size,omitempty"`
	Timeout       string `yaml:"timeout,omitempty"`
}

type AssertionsConfig struct {
	MaxErrors             *uint64  `yaml:"max_errors,omitempty"`
	MaxLoss               *uint64  `yaml:"max_loss,omitempty"`
	MaxKeyOrderViolations *uint64  `yaml:"max_key_order_violations,omitempty"`
	MaxE2EP99Ms           *float64 `yaml:"max_e2e_p99_ms,omitempty"`
	MaxPubP99Ms           *float64 `yaml:"max_pub_p99_ms,omitempty"`
	MinTxMPS              *float64 `yaml:"min_tx_mps,omitempty"`
}

// PayloadMode returns "json" or "bytes" depending on the topic schema.
func (t *Topic) PayloadMode() string {
	if t.Schema != nil && (strings.EqualFold(t.Schema.Type, "json_schema") || strings.EqualFold(t.Schema.Type, "json")) {
		return "json"
	}
	return "bytes"
}

// SchemaSubject returns the configured subject or defaults to "<topic>-value".
func (t *Topic) SchemaSubject() string {
	if t.Schema != nil && t.Schema.Subject != "" {
		return t.Schema.Subject
	}
	return strings.TrimPrefix(strings.ReplaceAll(t.Name, "/", "-"), "-") + "-value"
}

// NeedsRegistration reports whether the schema type has a structured definition to register.
func (s *SchemaConfig) NeedsRegistration() bool {
	if s == nil {
		return false
	}
	switch strings.ToLower(s.Type) {
	case "json_schema", "avro":
		return true
	default:
		return false
	}
}

// LoadFile reads, parses, applies defaults, and normalizes a YAML scenario config.
func LoadFile(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse YAML %s: %w", path, err)
	}
	cfg.ApplyDefaults()
	return &cfg, nil
}

// ApplyDefaults populates missing optional values and env fallbacks.
func (c *Config) ApplyDefaults() {
	if c.Mode == "" {
		c.Mode = "pubsub"
	}
	if c.Danube.ServiceURL == "" {
		if env := os.Getenv("DANUBE_BROKER_URL"); env != "" {
			c.Danube.ServiceURL = env
		} else {
			c.Danube.ServiceURL = "127.0.0.1:6650"
		}
	}
	if c.Danube.Token == "" {
		if env := os.Getenv("DANUBE_TOKEN"); env != "" {
			c.Danube.Token = env
		}
	}
	if c.Execution.Warmup == "" {
		c.Execution.Warmup = "5s"
	}
	if c.Execution.Duration == "" {
		c.Execution.Duration = "30s"
	}
	if c.Execution.Drain == "" {
		c.Execution.Drain = "5s"
	}
	if c.Execution.ReportInterval == "" {
		c.Execution.ReportInterval = "5s"
	}
	for i := range c.Producers {
		if c.Producers[i].Concurrency <= 0 {
			c.Producers[i].Concurrency = 1
		}
		if c.Producers[i].MessageSize <= 0 {
			c.Producers[i].MessageSize = 1024
		}
	}
	for i := range c.Consumers {
		if c.Consumers[i].InitialPosition == "" {
			c.Consumers[i].InitialPosition = "latest"
		}
	}
	if c.RequestReply != nil {
		if c.RequestReply.MessageSize <= 0 {
			c.RequestReply.MessageSize = 256
		}
		if c.RequestReply.Timeout == "" {
			c.RequestReply.Timeout = "5s"
		}
	}
}

// Durations parses the execution durations cleanly.
func (e ExecutionConfig) Durations() (warmup, duration, drain, report time.Duration, err error) {
	if warmup, err = time.ParseDuration(e.Warmup); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("invalid execution.warmup %q: %w", e.Warmup, err)
	}
	if duration, err = time.ParseDuration(e.Duration); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("invalid execution.duration %q: %w", e.Duration, err)
	}
	if drain, err = time.ParseDuration(e.Drain); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("invalid execution.drain %q: %w", e.Drain, err)
	}
	if report, err = time.ParseDuration(e.ReportInterval); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("invalid execution.report_interval %q: %w", e.ReportInterval, err)
	}
	return warmup, duration, drain, report, nil
}

// NamespaceSuffix rewrites topic names cleanly with a unique suffix when requested.
func (c *Config) ApplyUniqueSuffix(suffix string) {
	if suffix == "" {
		return
	}
	topicMap := make(map[string]string, len(c.Topics))
	for i := range c.Topics {
		old := c.Topics[i].Name
		updated := old + "-" + suffix
		topicMap[old] = updated
		c.Topics[i].Name = updated
		if c.Topics[i].Schema != nil && c.Topics[i].Schema.Subject != "" {
			c.Topics[i].Schema.Subject = c.Topics[i].Schema.Subject + "-" + suffix
		}
	}
	for i := range c.Producers {
		if updated, ok := topicMap[c.Producers[i].Topic]; ok {
			c.Producers[i].Topic = updated
		}
	}
	for i := range c.Consumers {
		if updated, ok := topicMap[c.Consumers[i].Topic]; ok {
			c.Consumers[i].Topic = updated
		}
	}
	if c.RequestReply != nil {
		c.RequestReply.RequestTopic = c.RequestReply.RequestTopic + "-" + suffix
		c.RequestReply.ReplyTopic = c.RequestReply.ReplyTopic + "-" + suffix
	}
}

