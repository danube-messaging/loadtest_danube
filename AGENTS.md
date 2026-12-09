# AGENTS.md — `loadtest_danube`

Guidance for coding agents working on the Danube Go benchmark suite.

## Repository Layout

- `cmd/loadtest/main.go` — Cobra CLI (`run`, `suite`, `compare`, `validate`).
- `internal/config/` — YAML config schema (`Config`), defaults/env loading (`DANUBE_BROKER_URL`, `DANUBE_TOKEN`), and validation (`validator.go`).
- `internal/payload/` — 24-byte `DNBL` binary header + JSON envelope encoder/decoder (`Generator`, `Decode`). Sequence `seq == 0` marks warmup messages.
- `internal/metrics/` — `Collector` using bounded HDR histograms (`hdrhistogram-go`, µs resolution clamped `[1, 60_000_000]`), bounded sliding-window sequence tracking (`seqTracker`), and per-key order checking (`RecordKeySeq`).
- `internal/runner/` — 4-phase runner (`Setup -> Warmup -> Measure -> Drain`), TLS/mTLS/JWT client builder (`client.go`), producer & consumer pools, and `request_reply.go`.
- `internal/report/` — SLA assertion evaluation, terminal summary, JSON export, Markdown suite reports, and `CompareFiles`.
- `scenarios/` — Curated scenarios (`01_*` through `06_*`).
- `docker/docker-compose.yml` — Single-node Danube `v0.19+` broker (`ghcr.io/danube-messaging/danube:latest`).

## Design Invariants

1. **Zero-pollution warmup**: During warmup (`measuring == false`), producers stamp `seq = 0`, and consumers ignore metrics/integrity until `measuring == true` after `collector.Reset()`.
2. **Subscribe before sending**: Always wait for `SetupConsumers` (`Subscribe` + `Receive`) before launching producers so non-reliable and `Latest` subscriptions never suffer artificial startup loss.
3. **Clean teardown**: Stop producers and drain in-flight messages (`drainInFlight`) before cancelling consumers and calling `consumer.Close()` + `client.Close()`.
4. **No unbounded per-message allocations in `metrics`**: Never reintroduce unbounded `[]float64` slices or unbounded `map[uint64]struct{}` in the hot path.

## Common Commands

```bash
go vet ./...
go test -race -v ./...
go build -o /tmp/loadtest ./cmd/loadtest
/tmp/loadtest validate scenarios/
```

Live smoke suite against `docker/docker-compose.yml`:

```bash
cd docker && docker compose up -d --wait && cd ..
/tmp/loadtest suite --dir scenarios --duration 5s --warmup 2s --drain 3s --out /tmp/loadtest-smoke
cd docker && docker compose down -v
```

## Running a Baseline for a New Danube Release

Follow this runbook whenever a new Danube broker/client release is published so baselines remain comparable across versions:

1. **Sync client & broker versions, then validate offline**:
   - Update `github.com/danube-messaging/danube-go` in `go.mod` if a new client release is available (`go get github.com/danube-messaging/danube-go@vX.Y.Z && go mod tidy`).
   - Update or pull the Danube broker image in `docker/docker-compose.yml` (`docker compose pull` for `:latest` or pin the release tag).
   - Run checks:
     ```bash
     go vet ./...
     go test -race ./...
     go run ./cmd/loadtest validate scenarios/
     ```
2. **Start a fresh single-node broker and record its exact version**:
   ```bash
   cd docker && docker compose down -v && docker compose up -d --wait && cd ..
   docker exec danube-bench-broker danube --version
   docker image inspect --format '{{index .RepoDigests 0}}' ghcr.io/danube-messaging/danube:latest
   ```
3. **Run the full-duration benchmark suite** (do **not** override `--duration`, `--warmup`, or `--drain` so runs stay apples-to-apples with prior baselines):
   ```bash
   go run ./cmd/loadtest suite \
     --dir scenarios \
     --label "vX.Y-local" \
     --danube-version "vX.Y.Z (ghcr.io/danube-messaging/danube:latest)" \
     --topology "Local laptop (<OS/WSL2>) — single-node Docker broker" \
     --out results/vX.Y-local
   ```
   - For multi-node cluster runs, use a distinct label and directory so local laptop baselines are never mixed with cluster numbers:
     ```bash
     go run ./cmd/loadtest suite \
       --dir scenarios \
       --broker "<cluster-url>:6650" \
       --label "vX.Y-cluster" \
       --danube-version "vX.Y.Z" \
       --topology "3-node Danube cluster (<infra details>)" \
       --out results/vX.Y-cluster
     ```
4. **Compare against the previous baseline**:
   ```bash
   go run ./cmd/loadtest compare \
     results/vPREV-local/summary.json \
     results/vX.Y-local/summary.json > results/vX.Y-local/comparison-vs-vPREV.md
   ```
5. **Tear down, review, and commit**:
   - Stop Docker cleanly: `cd docker && docker compose down -v && cd ..`
   - Inspect `results/vX.Y-local/summary.md` and `comparison-vs-vPREV.md` for SLA failures, latency regressions, or unexpected drops.
   - Update `README.md` (`## Published Baselines`) to link the new report and commit `results/vX.Y-local/`.

