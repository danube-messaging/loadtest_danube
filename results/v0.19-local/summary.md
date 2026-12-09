# Danube Benchmark Report — v0.19-local

## Test Environment

- **Label:** `v0.19-local`
- **Danube Version:** `danube 0.19.0 (ghcr.io/danube-messaging/danube:latest)`
- **Go Client:** `danube-go v0.8.0`
- **Topology / Where it ran:** Local laptop (WSL2) — single-node Docker broker
- **Broker Endpoint:** `127.0.0.1:6650`
- **Host:** `linux/amd64`, kernel `6.6.87.2-microsoft-standard-WSL2`, Intel(R) Core(TM) Ultra 9 275HX (24 CPUs), 15.3 GiB RAM, `go1.27.4`
- **Timestamp (UTC):** `2026-12-09T19:06:43Z`

> **Note — Local Laptop Baseline:** Both the Danube broker and the load generator ran on the same local machine over loopback networking, sharing CPU, memory, and local disk I/O. Treat these numbers as a **reproducible local single-node baseline** for validating features and tracking relative release-over-release changes—not as a production multi-node cluster ceiling.

## Test Suite Configuration

| Scenario | Description | Mode | Delivery | Partitions | Payload | Target Rate | Workers (TX/RX) | Phases (Warmup/Measure/Drain) |
|---|---|---|---|---:|---:|---:|---:|---|
| throughput_non_reliable | Maximum unthrottled non-reliable throughput across 3 partitions | pubsub | Non-Reliable | 3 | 1024 B | unthrottled | 12 / 3 | 5s / 20s / 3s |
| reliable_wal | Durable WAL-backed publish and end-to-end latency across 3 partitions | pubsub | Reliable (WAL) | 3 | 1024 B | 3000 msg/s | 4 / 2 | 5s / 20s / 5s |
| fanout | Single reliable topic delivered concurrently to 3 independent exclusive subscriptions | pubsub | Reliable (WAL) | 1 | 512 B | 500 msg/s | 1 / 3 | 5s / 20s / 5s |
| key_shared | Key-Shared routing across 3 partitions with per-key ordering verification | pubsub | Reliable (WAL) | 3 | 512 B | 500 msg/s | 1 / 3 | 5s / 20s / 5s |
| request_reply | Correlated request-reply RPC round-trip latency | request_reply | RPC | 0 | 256 B | 20 msg/s | 2 / 2 | 2s / 15s / 2s |
| schema_enforced | Reliable messaging with JSON Schema registered and attached via Schema Registry | pubsub | Reliable (WAL + Schema) | 1 | 512 B | 500 msg/s | 1 / 1 | 5s / 20s / 5s |

## Interpretation of Results

- **Overall Suite Health:** 6/6 scenarios passed SLA assertions with 0 total client/broker errors.
- **Unthrottled Non-Reliable (`throughput_non_reliable`):** Reached 13061.4 msg/s (12.76 MB/s) TX and 12117.8 msg/s RX across 3 partitions (broker ACK publish p99=1.93 ms vs E2E p99=82.11 ms; 20215 messages dropped under unthrottled backpressure when concurrent producers outpaced single-host consumer drain).
- **Reliable WAL (`reliable_wal`):** Sustained 2999.7 msg/s (2.93 MB/s) TX / 2999.7 msg/s RX with Pub p50=0.66 ms (p99=1.44 ms), E2E p50=0.67 ms (p99=1.52 ms), 0 loss, and 0 duplicates.
- **Fan-Out (`fanout`):** Published 499.9 msg/s and delivered 1499.8 msg/s across 3 independent subscriptions with E2E p99=0.74 ms and 0 loss.
- **Key-Shared Ordering (`key_shared`):** Sustained 499.9 msg/s with E2E p99=0.71 ms, 0 loss, and 0 key-order violations.
- **Request-Reply (`request_reply`):** Completed 20.0 RPC/s with p50=10.79 ms, p99=14.60 ms, max=17.76 ms round-trip latency and 0 errors.
- **Schema Registry (`schema_enforced`):** Sustained 500.0 msg/s with JSON Schema enforcement, Pub p99=0.79 ms, E2E p99=0.80 ms, and 0 loss.

## Summary Table

| Scenario | Mode | Payload | TX msg/s | TX MB/s | RX msg/s | Pub p50 (ms) | Pub p99 (ms) | E2E p50 (ms) | E2E p99 (ms) | Loss | Errors | SLA |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| throughput_non_reliable | pubsub | 1024 B | 13061.4 | 12.76 | 12117.8 | 0.87 | 1.93 | 62.43 | 82.11 | 20215 | 0 | PASS |
| reliable_wal | pubsub | 1024 B | 2999.7 | 2.93 | 2999.7 | 0.66 | 1.44 | 0.67 | 1.52 | 0 | 0 | PASS |
| fanout | pubsub | 512 B | 499.9 | 0.24 | 1499.8 | 0.46 | 0.71 | 0.47 | 0.74 | 0 | 0 | PASS |
| key_shared | pubsub | 512 B | 499.9 | 0.24 | 499.9 | 0.46 | 0.70 | 0.47 | 0.71 | 0 | 0 | PASS |
| request_reply | request_reply | 256 B | 20.0 | 0.00 | 20.0 | 10.79 | 14.60 | 10.79 | 14.60 | 0 | 0 | PASS |
| schema_enforced | pubsub | 512 B | 500.0 | 0.23 | 500.0 | 0.45 | 0.79 | 0.47 | 0.80 | 0 | 0 | PASS |

## Raw Results

Machine-readable artifacts for this run are saved alongside this report in `summary.json` and per-scenario `<scenario>.json` files.

### `throughput_non_reliable`

- **Artifact:** [`throughput_non_reliable.json`](./throughput_non_reliable.json)
- **Elapsed:** 20.62s | **Messages:** sent=269292, received=249837 | **Bytes:** sent=275755008, received=255833088
- **Throughput:** TX=13061.4 msg/s (12.76 MB/s), RX=12117.8 msg/s (11.83 MB/s)
- **Integrity & SLA:** loss=20215, duplicates=3, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency | 269292 | 0.07 | 0.87 | 1.74 | 1.93 | 2.34 | 5.70 |
| E2E Latency | 249837 | 49.92 | 62.43 | 70.97 | 82.11 | 92.42 | 99.07 |

### `reliable_wal`

- **Artifact:** [`reliable_wal.json`](./reliable_wal.json)
- **Elapsed:** 20.00s | **Messages:** sent=60001, received=60001 | **Bytes:** sent=61441024, received=61441024
- **Throughput:** TX=2999.7 msg/s (2.93 MB/s), RX=2999.7 msg/s (2.93 MB/s)
- **Integrity & SLA:** loss=0, duplicates=0, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency | 60001 | 0.31 | 0.66 | 1.11 | 1.44 | 2.84 | 6.81 |
| E2E Latency | 60001 | 0.31 | 0.67 | 1.13 | 1.52 | 6.05 | 24.40 |

### `fanout`

- **Artifact:** [`fanout.json`](./fanout.json)
- **Elapsed:** 20.00s | **Messages:** sent=10000, received=30000 | **Bytes:** sent=5120000, received=15360000
- **Throughput:** TX=499.9 msg/s (0.24 MB/s), RX=1499.8 msg/s (0.73 MB/s)
- **Integrity & SLA:** loss=0, duplicates=0, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency | 10000 | 0.36 | 0.46 | 0.59 | 0.71 | 1.19 | 34.72 |
| E2E Latency | 30000 | 0.37 | 0.47 | 0.63 | 0.74 | 1.20 | 34.78 |

### `key_shared`

- **Artifact:** [`key_shared.json`](./key_shared.json)
- **Elapsed:** 20.00s | **Messages:** sent=10000, received=10000 | **Bytes:** sent=5120000, received=5120000
- **Throughput:** TX=499.9 msg/s (0.24 MB/s), RX=499.9 msg/s (0.24 MB/s)
- **Integrity & SLA:** loss=0, duplicates=0, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency | 10000 | 0.36 | 0.46 | 0.59 | 0.70 | 1.07 | 1.47 |
| E2E Latency | 10000 | 0.00 | 0.47 | 0.60 | 0.71 | 1.09 | 1.64 |

### `request_reply`

- **Artifact:** [`request_reply.json`](./request_reply.json)
- **Elapsed:** 15.00s | **Messages:** sent=300, received=300 | **Bytes:** sent=76800, received=76800
- **Throughput:** TX=20.0 msg/s (0.00 MB/s), RX=20.0 msg/s (0.00 MB/s)
- **Integrity & SLA:** loss=0, duplicates=0, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency (RTT) | 300 | 7.06 | 10.79 | 13.67 | 14.60 | 17.76 | 17.76 |
| E2E Latency (RTT) | 300 | 7.06 | 10.79 | 13.67 | 14.60 | 17.76 | 17.76 |

### `schema_enforced`

- **Artifact:** [`schema_enforced.json`](./schema_enforced.json)
- **Elapsed:** 20.00s | **Messages:** sent=10000, received=10000 | **Bytes:** sent=4908890, received=4908890
- **Throughput:** TX=500.0 msg/s (0.23 MB/s), RX=500.0 msg/s (0.23 MB/s)
- **Integrity & SLA:** loss=0, duplicates=0, redeliveries=0, key_order_violations=0, errors=0 | **SLA:** PASSED

| Metric | Samples | Min (ms) | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Publish Latency | 10000 | 0.34 | 0.45 | 0.60 | 0.79 | 1.51 | 3.96 |
| E2E Latency | 10000 | 0.35 | 0.47 | 0.62 | 0.80 | 1.55 | 4.01 |

