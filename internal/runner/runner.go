package runner

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/metrics"
	"github.com/danube-messaging/loadtest_danube/internal/report"
)

// RunOptions controls execution overrides from CLI flags.
type RunOptions struct {
	Label         string
	DanubeVersion string
	Topology      string
}

// Run executes a benchmark scenario through Setup -> Warmup -> Measure -> Drain and evaluates SLAs.
func Run(cfg *config.Config, opts RunOptions) (*report.Result, error) {
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	m := metrics.NewCollector()

	switch cfg.Mode {
	case "request_reply":
		if err := runRequestReply(ctx, cfg, m); err != nil {
			return nil, err
		}
	default:
		if err := runPubSub(ctx, cfg, m); err != nil {
			return nil, err
		}
	}

	snap := m.Snapshot()
	assertions := report.EvaluateAssertions(cfg, snap)
	res := buildResult(cfg, opts, snap, assertions)
	return res, nil
}

func runPubSub(rootCtx context.Context, cfg *config.Config, m *metrics.Collector) error {
	warmup, duration, drain, reportEvery, err := cfg.Execution.Durations()
	if err != nil {
		return err
	}

	var measuring atomic.Bool

	// Phase 1: Setup — create topics/schemas via producers, then subscribe consumers before sending.
	prodPool, err := setupProducers(rootCtx, cfg, m, &measuring)
	if err != nil {
		return fmt.Errorf("setup producers: %w", err)
	}
	defer prodPool.closeAll()

	consPool, err := setupConsumers(rootCtx, cfg, m, &measuring)
	if err != nil {
		return fmt.Errorf("setup consumers: %w", err)
	}
	defer consPool.closeAll()

	consumeCtx, cancelConsumers := context.WithCancel(context.Background())
	var consWg sync.WaitGroup
	consPool.start(consumeCtx, &consWg)

	sendCtx, cancelProducers := context.WithCancel(rootCtx)
	var prodWg sync.WaitGroup
	prodPool.start(sendCtx, &prodWg)

	// Phase 2: Warmup
	if warmup > 0 {
		log.Printf("[%s] Warming up for %s...", cfg.Name, warmup)
		select {
		case <-rootCtx.Done():
			cancelProducers()
			prodWg.Wait()
			cancelConsumers()
			consWg.Wait()
			return rootCtx.Err()
		case <-time.After(warmup):
		}
	}

	m.Reset()
	measuring.Store(true)
	log.Printf("[%s] Measuring for %s...", cfg.Name, duration)

	// Phase 3: Measure
	reportTicker := time.NewTicker(reportEvery)
	defer reportTicker.Stop()
	measureTimer := time.NewTimer(duration)
	defer measureTimer.Stop()

	elapsed := 0.0
measureLoop:
	for {
		select {
		case <-rootCtx.Done():
			break measureLoop
		case <-measureTimer.C:
			break measureLoop
		case <-reportTicker.C:
			iv := m.IntervalSnapshot()
			elapsed += iv.ElapsedSec
			log.Printf("[%s] t=%.0fs sent=%d recv=%d tx=%.1f/s (%.2f MB/s) rx=%.1f/s pub_p99=%.2fms e2e_p99=%.2fms err=%d",
				cfg.Name, elapsed, iv.MessagesSent, iv.MessagesReceived,
				iv.TxMPS, iv.TxMBPerSec, iv.RxMPS,
				iv.PublishLatency.P99Ms, iv.E2ELatency.P99Ms, iv.Errors)
		}
	}

	// Phase 4: Drain — stop producers first, wait for in-flight deliveries to settle, then close consumers.
	cancelProducers()
	prodWg.Wait()
	prodPool.closeAll()

	expectedRecv := expectedTotalReceives(cfg, m)
	if drain > 0 && len(consPool.workers) > 0 {
		drainInFlight(m, expectedRecv, drain)
	}

	cancelConsumers()
	consWg.Wait()
	consPool.closeAll()
	return nil
}

func drainInFlight(m *metrics.Collector, expectedRecv uint64, maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	var lastRecv uint64
	idleTicks := 0

	for time.Now().Before(deadline) {
		_, recv, _ := m.Counts()
		if expectedRecv > 0 && recv >= expectedRecv {
			return
		}
		if recv == lastRecv {
			idleTicks++
			// Exit early once receive count stays idle for 500ms after producers stopped.
			if idleTicks >= 5 {
				return
			}
		} else {
			lastRecv = recv
			idleTicks = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// expectedTotalReceives estimates total expected consumer deliveries from sent count and distinct subscriptions.
func expectedTotalReceives(cfg *config.Config, m *metrics.Collector) uint64 {
	sent, _, _ := m.Counts()
	if sent == 0 || len(cfg.Topics) != 1 || len(cfg.Consumers) == 0 {
		return 0
	}
	subs := make(map[string]struct{})
	for _, c := range cfg.Consumers {
		subs[c.Subscription] = struct{}{}
	}
	return sent * uint64(len(subs))
}

func buildResult(cfg *config.Config, opts RunOptions, snap metrics.Snapshot, assertions report.AssertionReport) *report.Result {
	totalPartitions := 0
	anyReliable := false
	schemaEnforced := false
	for _, t := range cfg.Topics {
		if t.Partitions > 0 {
			totalPartitions += t.Partitions
		} else {
			totalPartitions++
		}
		if t.Reliable {
			anyReliable = true
		}
		if t.Schema != nil {
			schemaEnforced = true
		}
	}

	prodWorkers := 0
	msgSize := 0
	targetRateMPS := 0
	unthrottled := false
	for _, p := range cfg.Producers {
		prodWorkers += p.Count * p.Concurrency
		msgSize = p.MessageSize
		if p.RatePerSecond <= 0 {
			unthrottled = true
		} else {
			targetRateMPS += p.Count * p.RatePerSecond
		}
	}
	if unthrottled {
		targetRateMPS = 0
	}

	consWorkers := 0
	subNames := make(map[string]struct{})
	subTypesSet := make(map[string]struct{})
	for _, c := range cfg.Consumers {
		consWorkers += c.Count
		subNames[c.Subscription] = struct{}{}
		if c.SubscriptionType != "" {
			subTypesSet[c.SubscriptionType] = struct{}{}
		}
	}
	subTypes := make([]string, 0, len(subTypesSet))
	for st := range subTypesSet {
		subTypes = append(subTypes, st)
	}
	sort.Strings(subTypes)

	if cfg.Mode == "request_reply" && cfg.RequestReply != nil {
		prodWorkers = cfg.RequestReply.Callers
		consWorkers = cfg.RequestReply.Responders
		msgSize = cfg.RequestReply.MessageSize
		if cfg.RequestReply.RatePerSecond > 0 {
			targetRateMPS = cfg.RequestReply.Callers * cfg.RequestReply.RatePerSecond
		} else {
			targetRateMPS = 0
		}
	}

	return &report.Result{
		SchemaVersion: "2.0",
		ScenarioName:  cfg.Name,
		Description:   cfg.Description,
		Mode:          cfg.Mode,
		Label:         opts.Label,
		Environment:   detectEnvironment(cfg.Danube.ServiceURL, opts),
		Workload: report.WorkloadSummary{
			Topics:           len(cfg.Topics),
			TotalPartitions:  totalPartitions,
			Reliable:         anyReliable,
			SchemaEnforced:   schemaEnforced,
			SubscriptionType: strings.Join(subTypes, ", "),
			Subscriptions:    len(subNames),
			MessageSize:      msgSize,
			TargetRateMPS:    targetRateMPS,
			SenderWorkers:    prodWorkers,
			ReceiverWorkers:  consWorkers,
			Warmup:           cfg.Execution.Warmup,
			Duration:         cfg.Execution.Duration,
			Drain:            cfg.Execution.Drain,
		},
		Snapshot:   snap,
		Assertions: assertions,
	}
}

func detectEnvironment(serviceURL string, opts RunOptions) report.EnvironmentInfo {
	topology := strings.TrimSpace(opts.Topology)
	if topology == "" {
		urlLower := strings.ToLower(serviceURL)
		if strings.Contains(urlLower, "127.0.0.1") || strings.Contains(urlLower, "localhost") {
			topology = "Local single-node (loopback)"
		} else {
			topology = "Remote Danube cluster"
		}
	}

	return report.EnvironmentInfo{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		Kernel:        readKernelRelease(),
		CPUModel:      readCPUModel(),
		CPUs:          runtime.NumCPU(),
		MemoryTotalGB: readMemoryTotalGB(),
		GoVersion:     runtime.Version(),
		ClientVersion: readDanubeGoVersion(),
		DanubeVersion: strings.TrimSpace(opts.DanubeVersion),
		Topology:      topology,
		ServiceURL:    serviceURL,
		TimestampUTC:  time.Now().UTC().Format(time.RFC3339),
	}
}

func readDanubeGoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/danube-messaging/danube-go" {
			return dep.Version
		}
	}
	return ""
}

func readKernelRelease() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readCPUModel() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "model name") {
			if _, val, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

func readMemoryTotalGB() float64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.ParseFloat(fields[1], 64)
				if err == nil && kb > 0 {
					return math.Round((kb/(1024*1024))*10) / 10
				}
			}
			break
		}
	}
	return 0
}

