package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
)

type EnvironmentInfo struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	CPUs         int    `json:"cpus"`
	GoVersion    string `json:"go_version"`
	ServiceURL   string `json:"service_url"`
	TimestampUTC string `json:"timestamp_utc"`
}

type WorkloadSummary struct {
	Topics          int    `json:"topics"`
	TotalPartitions int    `json:"total_partitions"`
	Reliable        bool   `json:"reliable"`
	MessageSize     int    `json:"message_size"`
	SenderWorkers   int    `json:"sender_workers"`
	ReceiverWorkers int    `json:"receiver_workers"`
	Warmup          string `json:"warmup"`
	Duration        string `json:"duration"`
}

type AssertionReport struct {
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures,omitempty"`
}

// Result is the canonical benchmark artifact saved for each scenario run.
type Result struct {
	SchemaVersion string           `json:"schema_version"`
	ScenarioName  string           `json:"scenario_name"`
	Description   string           `json:"description,omitempty"`
	Mode          string           `json:"mode"`
	Label         string           `json:"label,omitempty"`
	Environment   EnvironmentInfo  `json:"environment"`
	Workload      WorkloadSummary  `json:"workload"`
	Snapshot      metrics.Snapshot `json:"snapshot"`
	Assertions    AssertionReport  `json:"assertions"`
}

// SuiteSummary aggregates multiple scenario results from `loadtest suite`.
type SuiteSummary struct {
	Label       string          `json:"label,omitempty"`
	Environment EnvironmentInfo `json:"environment"`
	Results     []Result        `json:"results"`
}

// EvaluateAssertions checks configured SLA thresholds against the final snapshot.
func EvaluateAssertions(cfg *config.Config, snap metrics.Snapshot) AssertionReport {
	if cfg.Assertions == nil {
		return AssertionReport{Passed: true}
	}
	a := cfg.Assertions
	var failures []string

	if a.MaxErrors != nil && snap.Errors > *a.MaxErrors {
		failures = append(failures, fmt.Sprintf("errors %d > max_errors %d", snap.Errors, *a.MaxErrors))
	}
	if a.MaxLoss != nil && snap.EstimatedLoss > *a.MaxLoss {
		failures = append(failures, fmt.Sprintf("estimated_loss %d > max_loss %d", snap.EstimatedLoss, *a.MaxLoss))
	}
	if a.MaxKeyOrderViolations != nil && snap.KeyOrderViolations > *a.MaxKeyOrderViolations {
		failures = append(failures, fmt.Sprintf("key_order_violations %d > max_key_order_violations %d",
			snap.KeyOrderViolations, *a.MaxKeyOrderViolations))
	}
	if a.MaxE2EP99Ms != nil && snap.E2ELatency.P99Ms > *a.MaxE2EP99Ms {
		failures = append(failures, fmt.Sprintf("e2e_p99 %.2fms > max_e2e_p99_ms %.2fms",
			snap.E2ELatency.P99Ms, *a.MaxE2EP99Ms))
	}
	if a.MaxPubP99Ms != nil && snap.PublishLatency.P99Ms > *a.MaxPubP99Ms {
		failures = append(failures, fmt.Sprintf("pub_p99 %.2fms > max_pub_p99_ms %.2fms",
			snap.PublishLatency.P99Ms, *a.MaxPubP99Ms))
	}
	if a.MinTxMPS != nil && snap.TxMPS < *a.MinTxMPS {
		failures = append(failures, fmt.Sprintf("tx_mps %.1f < min_tx_mps %.1f", snap.TxMPS, *a.MinTxMPS))
	}

	return AssertionReport{
		Passed:   len(failures) == 0,
		Failures: failures,
	}
}

// FormatSummary renders a clean console report for a single benchmark result.
func FormatSummary(r *Result) string {
	s := r.Snapshot
	var b strings.Builder
	b.WriteString("\n================ Benchmark Summary ================\n")
	fmt.Fprintf(&b, "Scenario:    %s (%s)\n", r.ScenarioName, r.Mode)
	if r.Label != "" {
		fmt.Fprintf(&b, "Label:       %s\n", r.Label)
	}
	fmt.Fprintf(&b, "Broker:      %s\n", r.Environment.ServiceURL)
	fmt.Fprintf(&b, "Environment: %s/%s (%d CPUs, %s)\n", r.Environment.OS, r.Environment.Arch, r.Environment.CPUs, r.Environment.GoVersion)
	fmt.Fprintf(&b, "Elapsed:     %.2fs (warmup=%s, duration=%s)\n", s.ElapsedSec, r.Workload.Warmup, r.Workload.Duration)
	fmt.Fprintf(&b, "Messages:    sent=%d  received=%d  errors=%d\n", s.MessagesSent, s.MessagesReceived, s.Errors)
	fmt.Fprintf(&b, "Throughput:  tx=%.1f msg/s (%.2f MB/s)  rx=%.1f msg/s (%.2f MB/s)\n",
		s.TxMPS, s.TxMBPerSec, s.RxMPS, s.RxMBPerSec)
	fmt.Fprintf(&b, "Pub Lat(ms): p50=%.2f  p95=%.2f  p99=%.2f  p99.9=%.2f  max=%.2f  (n=%d)\n",
		s.PublishLatency.P50Ms, s.PublishLatency.P95Ms, s.PublishLatency.P99Ms,
		s.PublishLatency.P999Ms, s.PublishLatency.MaxMs, s.PublishLatency.Samples)
	fmt.Fprintf(&b, "E2E Lat(ms): p50=%.2f  p95=%.2f  p99=%.2f  p99.9=%.2f  max=%.2f  (n=%d)\n",
		s.E2ELatency.P50Ms, s.E2ELatency.P95Ms, s.E2ELatency.P99Ms,
		s.E2ELatency.P999Ms, s.E2ELatency.MaxMs, s.E2ELatency.Samples)
	fmt.Fprintf(&b, "Integrity:   loss=%d  dup=%d  redeliveries=%d  key_order_violations=%d\n",
		s.EstimatedLoss, s.Duplicates, s.Redeliveries, s.KeyOrderViolations)

	if r.Assertions.Passed {
		b.WriteString("Assertions:  PASSED\n")
	} else {
		fmt.Fprintf(&b, "Assertions:  FAILED (%s)\n", strings.Join(r.Assertions.Failures, "; "))
	}
	b.WriteString("===================================================")
	return b.String()
}

// WriteResultJSON writes an individual scenario result to a JSON file.
func WriteResultJSON(dir string, r *Result) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("%s.json", sanitizeName(r.ScenarioName)))
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o644)
}

// WriteSuiteFiles exports summary.json, summary.md, and per-scenario JSON files into outDir.
func WriteSuiteFiles(outDir, label string, results []Result) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for i := range results {
		if _, err := WriteResultJSON(outDir, &results[i]); err != nil {
			return err
		}
	}

	var env EnvironmentInfo
	if len(results) > 0 {
		env = results[0].Environment
	}
	summary := SuiteSummary{
		Label:       label,
		Environment: env,
		Results:     results,
	}
	jb, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "summary.json"), jb, 0o644); err != nil {
		return err
	}

	md := RenderSuiteMarkdown(label, results)
	return os.WriteFile(filepath.Join(outDir, "summary.md"), []byte(md), 0o644)
}

// RenderSuiteMarkdown formats a suite summary as publishable Markdown with hardware context.
func RenderSuiteMarkdown(label string, results []Result) string {
	var b strings.Builder
	b.WriteString("# Danube Benchmark Report\n\n")
	if len(results) > 0 {
		env := results[0].Environment
		if label != "" {
			fmt.Fprintf(&b, "- **Label:** `%s`\n", label)
		}
		fmt.Fprintf(&b, "- **Target:** `%s`\n", env.ServiceURL)
		fmt.Fprintf(&b, "- **Host:** `%s/%s`, %d CPUs, `%s`\n", env.OS, env.Arch, env.CPUs, env.GoVersion)
		fmt.Fprintf(&b, "- **Timestamp:** `%s`\n\n", env.TimestampUTC)
	}

	b.WriteString("| Scenario | Mode | Payload | TX msg/s | TX MB/s | RX msg/s | Pub p99 (ms) | E2E p99 (ms) | Loss | Errors | SLA |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---|\n")
	for _, r := range results {
		s := r.Snapshot
		sla := "PASS"
		if !r.Assertions.Passed {
			sla = "FAIL"
		}
		fmt.Fprintf(&b, "| %s | %s | %d B | %.1f | %.2f | %.1f | %.2f | %.2f | %d | %d | %s |\n",
			r.ScenarioName, r.Mode, r.Workload.MessageSize,
			s.TxMPS, s.TxMBPerSec, s.RxMPS,
			s.PublishLatency.P99Ms, s.E2ELatency.P99Ms,
			s.EstimatedLoss, s.Errors, sla)
	}
	return b.String()
}

// CompareFiles loads two benchmark JSON files (either Result or SuiteSummary) and returns a Markdown comparison table.
func CompareFiles(basePath, candPath string) (string, error) {
	baseResults, err := loadResultsFile(basePath)
	if err != nil {
		return "", fmt.Errorf("load baseline %s: %w", basePath, err)
	}
	candResults, err := loadResultsFile(candPath)
	if err != nil {
		return "", fmt.Errorf("load candidate %s: %w", candPath, err)
	}

	candByName := make(map[string]Result, len(candResults))
	for _, r := range candResults {
		candByName[r.ScenarioName] = r
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Danube Benchmark Comparison\n\n- **Baseline:** `%s`\n- **Candidate:** `%s`\n\n", basePath, candPath)
	b.WriteString("| Scenario | TX msg/s (Base → Cand) | Δ TX | Pub p99 ms | Δ Pub p99 | E2E p99 ms | Δ E2E p99 | Loss (B/C) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")

	for _, br := range baseResults {
		cr, ok := candByName[br.ScenarioName]
		if !ok {
			continue
		}
		bs, cs := br.Snapshot, cr.Snapshot
		fmt.Fprintf(&b, "| %s | %.1f → %.1f | %s | %.2f → %.2f | %s | %.2f → %.2f | %s | %d / %d |\n",
			br.ScenarioName,
			bs.TxMPS, cs.TxMPS, pctDelta(bs.TxMPS, cs.TxMPS),
			bs.PublishLatency.P99Ms, cs.PublishLatency.P99Ms, pctDelta(bs.PublishLatency.P99Ms, cs.PublishLatency.P99Ms),
			bs.E2ELatency.P99Ms, cs.E2ELatency.P99Ms, pctDelta(bs.E2ELatency.P99Ms, cs.E2ELatency.P99Ms),
			bs.EstimatedLoss, cs.EstimatedLoss)
	}
	return b.String(), nil
}

func loadResultsFile(path string) ([]Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var suite SuiteSummary
	if err := json.Unmarshal(b, &suite); err == nil && len(suite.Results) > 0 {
		return suite.Results, nil
	}
	var single Result
	if err := json.Unmarshal(b, &single); err != nil {
		return nil, err
	}
	return []Result{single}, nil
}

func pctDelta(base, cand float64) string {
	if base == 0 {
		if cand == 0 {
			return "0.0%"
		}
		return "n/a"
	}
	pct := ((cand - base) / base) * 100.0
	return fmt.Sprintf("%+.1f%%", pct)
}

func sanitizeName(name string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
}

