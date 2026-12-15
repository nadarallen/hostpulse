# Requirements — hostpulse

IDs are stable. A requirement is never renumbered or silently dropped; changes are logged at the bottom.
Every task in [plans/IMPLEMENTATION_PLAN.md](plans/IMPLEMENTATION_PLAN.md) cites the IDs it satisfies.

Priority: **Must** = required for v0.1.0, **Should** = planned for v0.1.0 unless explicitly deferred,
**Could** = later.

## Functional

| ID | Requirement | Priority |
|---|---|---|
| FR-01 | `hostpulse serve` runs an HTTP server until SIGINT or SIGTERM. | Must |
| FR-02 | `GET /metrics` serves the Prometheus text exposition format using the official `client_golang` library. | Must |
| FR-03 | `GET /healthz` returns 200 `ok` as a liveness signal of the process (not of the host). | Must |
| FR-04 | `GET /api/v1/snapshot` returns the full current snapshot as JSON; it returns 503 with a JSON error body if no snapshot can be produced in time. | Must |
| FR-05 | The host collector reports CPU time by mode, logical CPU count, load averages, memory, swap, filesystems, per-interface network counters, uptime and thermal zones, read from `/proc`, `/sys` and `statfs(2)`. | Must |
| FR-06 | The Docker collector reports, per container: state, health, restart count, OOM-killed flag, exit code, CPU time and memory working set, via the Docker Engine API over a unix socket (GET requests only). | Must |
| FR-07 | If Docker is unreachable, the server keeps running, `hostpulse_docker_up` is 0, and other collectors are unaffected. | Must |
| FR-08 | An optional systemd collector reports failed units by running `systemctl`. | Should |
| FR-09 | Configurable HTTP(S) and TCP probes report success, duration, HTTP status code and the TLS certificate expiry. | Must |
| FR-10 | `hostpulse check` runs all enabled collectors once and evaluates thresholds and rules. | Must |
| FR-11 | `check` exits 0 (OK), 1 (WARNING), 2 (CRITICAL) or 3 (UNKNOWN: usage, config, timeout or internal error); `-json` prints a machine-readable report. | Must |
| FR-12 | Configuration is YAML with defaults, strict rejection of unknown keys, and validation that reports every problem at once; `hostpulse validate -config FILE` checks a file. | Must |
| FR-13 | Structured logging with `log/slog`, text or JSON format, configurable level. | Must |
| FR-14 | Graceful shutdown: in-flight requests get a 10 s grace period before the process exits. | Must |
| FR-15 | A multi-stage Dockerfile produces a static, non-root, distroless image. | Must |
| FR-16 | A compose example runs hostpulse with Prometheus and Grafana and a provisioned dashboard. | Should |
| FR-17 | CI runs gofmt, `go vet`, `golangci-lint`, race-enabled tests and a build on every push and pull request. | Must |
| FR-18 | Tagged releases (`v*`) build Linux amd64/arm64 archives and checksums with goreleaser and attach them to a GitHub Release. No container registry publishing. | Should |
| FR-19 | Probe credentials are supplied through dedicated config fields that read secrets from environment variables (`basic_auth.password_env`, `bearer_token_env`); credentials embedded in a probe URL are rejected by validation. | Must |
| FR-20 | `check` evaluates TLS certificate expiry against `thresholds.tls_expiry_days` (warn/crit, lower is worse). | Should |
| FR-21 | `hostpulse version` prints version, commit and Go version; `hostpulse help` and a bare `hostpulse` print a usage text that lists every subcommand and every flag. | Must |

## Non-functional

| ID | Requirement | Target |
|---|---|---|
| NFR-01 | Single static binary. | `CGO_ENABLED=0`; Linux amd64 and arm64. |
| NFR-02 | Secure defaults. | Listener binds `127.0.0.1:9877` unless configured, including in the container image; Docker socket and `/proc` are only read; one collector's failure never aborts another. |
| NFR-03 | Tests. | `go test -race ./...` is green; host parsing is tested on fixture files; Docker on a fake unix-socket server; probes on `httptest`; no test needs root, Docker, systemd or network access beyond loopback. |
| NFR-04 | Bounded latency. | Every collector honours a timeout. A hung syscall (e.g. `statfs` on a stale NFS mount) can never block `/metrics`, `/api/v1/snapshot` or `check` beyond its configured timeout. |
| NFR-05 | Bounded overhead. | The snapshot is cached (default 5 s) and concurrent requests share one in-flight gather. Goroutines and file descriptors stay flat across repeated and cancelled requests. |
| NFR-06 | Small dependency surface. | Direct dependencies: `prometheus/client_golang`, `gopkg.in/yaml.v3`. Anything else needs an ADR. |
| NFR-07 | No secret leakage. | Secrets never appear in metric labels, JSON output, `check` output or logs. Probe targets are shown in a redacted display form (no userinfo, no query string). |
| NFR-08 | Exposition correctness. | Metric output passes `promtool check metrics` lint (verified in tests with `testutil.CollectAndLint`). A label value that is not valid UTF-8 cannot break a scrape. |
| NFR-09 | Honest documentation. | README claims only what is implemented and verified; status lines are updated as milestones land; no stale "will be" claims after the fact. |
| NFR-10 | Privacy of the repository. | No absolute local paths, personal e-mail addresses or secrets in the tree or the history (enforced by a CI check). |
| NFR-11 | Toolchain. | `go.mod` declares `go 1.27.0` so any Go 1.27.x toolchain builds it with `GOTOOLCHAIN=local`. |

## Out of scope (v0.1.0)

Windows and macOS, Kubernetes, alert routing and notification (Prometheus/Alertmanager do that),
historical storage, authentication or TLS on hostpulse's own HTTP endpoint (bind to loopback or use a
reverse proxy), per-process metrics, GPU, disk I/O statistics, per-container network statistics.

## Open questions

- Native basic auth / TLS for `/metrics` (currently out of scope).
- Disk I/O from `/proc/diskstats` and per-container network counters (candidates for v0.2).

## Change log

- 2026-12-15: Baseline for the implementation. Derived from the project brief and the QA review of a
  throwaway prototype (see [plans/LESSONS_FROM_PROTOTYPE.md](plans/LESSONS_FROM_PROTOTYPE.md)).
  IDs are stable from this version on.
- 2026-12-16: Owner confirmed: network filesystems (`nfs`, `nfs4`, `cifs`, `smb3`) are opt-in, not in the
  default `fs_types`; FR-20 (`tls_expiry_days`), the `hostpulse_probe_tls_verified` metric and the
  `govulncheck` CI step stay in scope; golangci-lint is pinned to v2.5.
- 2026-12-16: golangci-lint pin changed from v2.5 to v2.16.0: v2.5 fails on Go 1.27 (`export data version 5`);
  v2.16.0 verified clean against Go 1.27.5.
