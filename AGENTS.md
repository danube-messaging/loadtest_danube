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

