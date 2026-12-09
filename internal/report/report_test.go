package report

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
)

func TestEvaluateAssertionsAndCompare(t *testing.T) {
	maxLoss := uint64(0)
	minTx := 500.0
	cfg := &config.Config{
		Assertions: &config.AssertionsConfig{
			MaxLoss:  &maxLoss,
			MinTxMPS: &minTx,
		},
	}

	okSnap := metrics.Snapshot{TxMPS: 600, EstimatedLoss: 0}
	if ar := EvaluateAssertions(cfg, okSnap); !ar.Passed {
		t.Fatalf("expected assertions to pass, got %+v", ar)
	}

	failSnap := metrics.Snapshot{TxMPS: 200, EstimatedLoss: 2}
	if ar := EvaluateAssertions(cfg, failSnap); ar.Passed || len(ar.Failures) != 2 {
		t.Fatalf("expected 2 failures, got %+v", ar)
	}

	dir := t.TempDir()
	base := []Result{{
		ScenarioName: "reliable_wal",
		Mode:         "pubsub",
		Workload:     WorkloadSummary{MessageSize: 1024},
		Snapshot:     metrics.Snapshot{TxMPS: 1000, PublishLatency: metrics.LatencyStats{P99Ms: 5.0}, E2ELatency: metrics.LatencyStats{P99Ms: 10.0}},
		Assertions:   AssertionReport{Passed: true},
	}}
	cand := []Result{{
		ScenarioName: "reliable_wal",
		Mode:         "pubsub",
		Workload:     WorkloadSummary{MessageSize: 1024},
		Snapshot:     metrics.Snapshot{TxMPS: 1200, PublishLatency: metrics.LatencyStats{P99Ms: 4.0}, E2ELatency: metrics.LatencyStats{P99Ms: 8.0}},
		Assertions:   AssertionReport{Passed: true},
	}}

	if err := WriteSuiteFiles(filepath.Join(dir, "base"), "v1", base); err != nil {
		t.Fatal(err)
	}
	if err := WriteSuiteFiles(filepath.Join(dir, "cand"), "v2", cand); err != nil {
		t.Fatal(err)
	}

	cmp, err := CompareFiles(filepath.Join(dir, "base", "summary.json"), filepath.Join(dir, "cand", "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmp, "+20.0%") || !strings.Contains(cmp, "-20.0%") {
		t.Fatalf("unexpected comparison markdown:\n%s", cmp)
	}
}

func TestRenderSuiteMarkdownHumanReadable(t *testing.T) {
	results := []Result{
		{
			ScenarioName: "throughput_non_reliable",
			Description:  "Unthrottled non-reliable throughput",
			Mode:         "pubsub",
			Label:        "v0.19-local",
			Environment: EnvironmentInfo{
				OS:            "linux",
				Arch:          "amd64",
				Kernel:        "6.6.87",
				CPUModel:      "Intel Core Ultra 9 275HX",
				CPUs:          24,
				MemoryTotalGB: 15.0,
				GoVersion:     "go1.27.4",
				ClientVersion: "v0.8.0",
				DanubeVersion: "0.19.0",
				Topology:      "Local laptop (WSL2) — single-node Docker broker",
				ServiceURL:    "127.0.0.1:6650",
				TimestampUTC:  "2026-12-09T19:00:00Z",
			},
			Workload: WorkloadSummary{
				Topics:          1,
				TotalPartitions: 3,
				Reliable:        false,
				MessageSize:     1024,
				TargetRateMPS:   0,
				SenderWorkers:   12,
				ReceiverWorkers: 3,
				Warmup:          "5s",
				Duration:        "20s",
				Drain:           "3s",
			},
			Snapshot: metrics.Snapshot{
				ElapsedSec:       20.1,
				MessagesSent:     200000,
				MessagesReceived: 199500,
				TxMPS:            9950.0,
				TxMBPerSec:       9.72,
				RxMPS:            9925.0,
				PublishLatency:   metrics.LatencyStats{Samples: 200000, P50Ms: 0.7, P99Ms: 1.9},
				E2ELatency:       metrics.LatencyStats{Samples: 199500, P50Ms: 12.4, P99Ms: 45.0},
				EstimatedLoss:    500,
			},
			Assertions: AssertionReport{Passed: true},
		},
	}

	md := RenderSuiteMarkdown("v0.19-local", results)
	required := []string{
		"## Test Environment",
		"## Test Suite Configuration",
		"## Interpretation of Results",
		"## Summary Table",
		"## Raw Results",
		"Local Laptop Baseline",
		"0.19.0",
		"v0.8.0",
		"Intel Core Ultra 9 275HX",
		"Local laptop (WSL2)",
		"unthrottled",
	}
	for _, want := range required {
		if !strings.Contains(md, want) {
			t.Fatalf("expected %q in rendered markdown:\n%s", want, md)
		}
	}
}

