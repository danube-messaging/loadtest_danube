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

