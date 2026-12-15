# loadtest_danube

Benchmark and load-testing suite for [Danube Messaging](https://github.com/danube-messaging/danube), built on [`danube-go`](https://github.com/danube-messaging/danube-go) `v0.8.0`.

Designed to produce reproducible throughput (`msg/s`, `MB/s`), microsecond-resolution latency percentiles (publish ACK + end-to-end via HDR histograms), sequence integrity, and per-key ordering checks—plus `loadtest compare` diffs across Danube releases or cluster topologies.

## Quick Start

```bash
# 1. Start a single-node Danube broker (v0.19+)
cd docker && docker compose up -d --wait && cd ..

# 2. Build the CLI
go build -o bin/loadtest ./cmd/loadtest

# 3. Validate all curated scenarios
./bin/loadtest validate scenarios/

# 4. Run the full benchmark suite and export Markdown + JSON reports
go run ./cmd/loadtest suite \
  --dir scenarios \
  --label "v0.19-local" \
  --danube-version "0.19.0 (ghcr.io/danube-messaging/danube:latest)" \
  --topology "Local laptop — single-node Docker broker" \
  --out results/v0.19-local

# 5. Stop and clean up the local broker
cd docker && docker compose down -v
```

## Scenarios Included

| Scenario | What it tests |
|---|---|
| [`01_throughput_non_reliable.yaml`](scenarios/01_throughput_non_reliable.yaml) | Raw non-reliable throughput across 3 partitions (concurrent senders) |
| [`02_reliable_wal.yaml`](scenarios/02_reliable_wal.yaml) | Durable WAL throughput and publish/E2E latency with `loss=0` SLA |
| [`03_fanout.yaml`](scenarios/03_fanout.yaml) | 1 reliable topic fanned out to 3 independent `exclusive` subscriptions |
| [`04_key_shared.yaml`](scenarios/04_key_shared.yaml) | `key_shared` subscriptions using `SendWithKey` + per-key order verification |
| [`05_request_reply.yaml`](scenarios/05_request_reply.yaml) | `RequestReply` RPC round-trip latency across responders & callers |
| [`06_schema_enforced.yaml`](scenarios/06_schema_enforced.yaml) | JSON Schema registered, producers publish with it, topic bound with `validation_policy: enforce` |

Run a single scenario with custom overrides:

```bash
./bin/loadtest run --config scenarios/02_reliable_wal.yaml \
  --broker 127.0.0.1:6650 \
  --warmup 5s \
  --duration 30s \
  --export results/ \
  --label "laptop-single-node"
```

## Comparing Runs Across Releases

`loadtest suite` writes `summary.json`, per-scenario JSON files, and a human-readable `summary.md` (with Danube version, topology, host hardware, workload details, interpretation, and raw metrics). Pass `--danube-version` and `--topology` to record deployment metadata cleanly, and diff any two runs with:

```bash
./bin/loadtest compare results/v0.19-local/summary.json results/v0.20-local/summary.json
```

## Published Baselines

- [`results/v0.19-local/summary.md`](results/v0.19-local/summary.md) — **Danube `v0.19.0` local laptop single-node baseline** (Docker single-node broker + `loadtest` on the same host over loopback; intended for feature verification and release-over-release comparisons rather than production cluster capacity limits).

## Interpreting Results Accurately

- **4-phase lifecycle**: every run executes `Setup` (topics/schemas created, consumers subscribed **before** sending) → `Warmup` (histograms/counters reset cleanly after warmup) → `Measure` (steady-state sampling) → `Drain` (producers stopped, in-flight messages drained before closing consumers).
- **Publish vs E2E latency**: `PublishLatency` measures broker ACK time (WAL/Raft write path); `E2ELatency` measures producer-to-consumer delivery over the 24-byte `DNBL` binary header (`SendUnixNano`). On single-host benchmarks both share the host clock cleanly.
- **Hardware context matters**: laptop Docker benchmarks establish relative baselines (`v0.19` vs `v0.20`) rather than multi-node hardware ceilings. For production sizing, run `./bin/loadtest` from a dedicated client pod or VM using `--tls-ca` and `--token` (or `DANUBE_TOKEN`) against your cluster.

## Container Image (Kubernetes / Docker)

```bash
docker build -t loadtest-danube:local .
docker run --rm --network host loadtest-danube:local \
  suite --dir /scenarios --broker 127.0.0.1:6650 --duration 15s --warmup 3s
```
