# 0001 — Snapshot architecture and minimal dependencies

- **Status:** Accepted
- **Date:** 2026-12-15
- **Requirements:** FR-02, FR-04, FR-05, FR-06, FR-08, FR-10, NFR-01, NFR-04, NFR-05, NFR-06
- **Evidence:** a throwaway prototype built on this design passed race-enabled tests and live checks
  against a real host and Docker daemon; its QA findings are folded into this decision and into
  [../plans/LESSONS_FROM_PROTOTYPE.md](../plans/LESSONS_FROM_PROTOTYPE.md).

## Context

hostpulse needs (a) host metrics, (b) container metrics, (c) endpoint probes and (d) a CLI that
reuses the same data. The main questions are how to share one data model between the Prometheus
exporter, the JSON API and `check`, how to keep a hung data source from blocking everything, and which
dependencies are worth their weight.

## Options considered

| Option | Security | Cost | Complexity | Scalability | Maintainability | Notes |
|---|---|---|---|---|---|---|
| **A. Snapshot model:** collectors fill a `Snapshot`; exporter, API and `check` read it | Read-only | Low | Low | Fine for one host | High: one data path, easy to test | **Chosen** |
| B. Each collector registers its own Prometheus metrics; `check` re-reads separately | Same | Low | Medium: two code paths per datum | Fine | Lower: Prometheus and check logic drift | Rejected |
| **Host data: hand-parse /proc and /sys** | Read-only | Low | Low (a handful of small formats) | n/a | Fixtures test it directly | **Chosen** |
| Host data: gopsutil | Read-only | Larger dependency tree | Lowest code | n/a | Opaque; hard to test on fixtures | Rejected |
| **Docker: raw REST over the unix socket (3 GET endpoints)** | GET only | Low | Low | OK (bounded concurrency) | Engine API is stable and versioned | **Chosen** |
| Docker: official SDK | Same | Large transitive dependencies, module churn | Low | OK | Pulls in far more than needed | Rejected |
| **systemd: `systemctl list-units --state=failed --plain --no-legend`** | Needs systemctl in PATH | Zero deps | Low | n/a | Stable output with those flags | **Chosen** (optional collector) |
| systemd: D-Bus (`go-systemd`) | Needs bus socket | New dependency | Medium | n/a | Richer data | Deferred |

## Decision

1. **Snapshot architecture (A).** Collectors implement a small `Collector` interface. Each collector run
   writes only into its own section of a *private* scratch `Snapshot`; the `Gatherer` merges finished
   sections into the result. A collector that misses its deadline is reported as failed and its late
   writes go to a scratch object nobody reads, so there is no data race and no blocking.
2. **Timeouts everywhere.** Each collector runs under a per-collector timeout. Callers' contexts are
   honoured: `Gatherer.Snapshot(ctx)` returns when `ctx` ends even if a collector is stuck. Blocking
   syscalls that ignore contexts (`statfs`) run in a goroutine with a timeout, and mountpoints that hang
   are remembered and skipped while the call is outstanding.
3. **Single-flight cache.** One gather runs at a time; concurrent callers share it; results are cached
   for `cache_ttl`. The mutex is never held while waiting for collectors.
4. **Exporter from snapshot.** `/metrics` fetches the snapshot with the request context and exposes it
   through a per-request collector of const metrics. Label values are sanitised to valid UTF-8 and the
   HTTP handler uses `promhttp.ContinueOnError`, so one bad series cannot fail a scrape.
5. **Dependencies:** `prometheus/client_golang`, `gopkg.in/yaml.v3`, the standard library. No Docker
   SDK, no gopsutil, no CLI framework (stdlib `flag`).

## Consequences

- Positive: one code path per datum; fixture-based tests; two direct dependencies; static binary;
  bounded latency even with a stale NFS mount.
- Negative / accepted risks:
  - Docker per-container stats with `stream=false` take about 1 s per container (run concurrently,
    bounded); the cache bounds the cost.
  - The Engine API is called unversioned; the fields used are long-stable, but an old daemon could
    omit some.
  - CPU usage percent needs two samples; the first gather in a process waits briefly for a second sample.
  - `/proc/stat` is assumed to use USER_HZ=100 (true on mainstream Linux builds).
  - A stuck `statfs` goroutine cannot be killed; it is leaked until the kernel returns, but at most one
    per stuck mountpoint.
- Follow-ups: disk I/O, per-container network, optional native TLS/basic auth on the listener.
