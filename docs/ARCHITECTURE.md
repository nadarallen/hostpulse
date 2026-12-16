# Architecture — hostpulse

Status: architecture for v0.1.0 (implemented; pending release tag). The build order is in
[plans/IMPLEMENTATION_PLAN.md](plans/IMPLEMENTATION_PLAN.md). The reasoning is in
[ADR 0001](decisions/0001-architecture-and-dependencies.md). Requirement IDs refer to
[REQUIREMENTS.md](REQUIREMENTS.md).

## 1. Overview

```
                       ┌──────────────────────── hostpulse process ────────────────────────┐
 /proc, /sys, statfs ──► host collector    ─┐                                              │
 docker.sock (GET)   ──► docker collector  ─┤   scratch     ┌──────────┐   *Snapshot       │
 systemctl           ──► systemd collector ─┼─ snapshots ──►│ Gatherer │──(cached, TTL)──┐ │
 HTTP/TCP targets    ──► probe collector   ─┘  (one each)   └──────────┘                 │ │
                                                                                         ▼ │
                              ┌───────────────┬──────────────────────┬───────────────────┐ │
                              │ metrics       │ server               │ check             │ │
                              │ (const        │ /metrics /healthz    │ Evaluate → Report │ │
                              │  metrics)     │ /api/v1/snapshot     │ exit 0/1/2/3      │ │
                              └───────────────┴──────────────────────┴───────────────────┘ │
                       └───────────────────────────────────────────────────────────────────┘
```

One data model (`model.Snapshot`) feeds three views: Prometheus metrics, JSON and the `check` report.
They cannot disagree because they all read the same snapshot.

## 2. Modules

| Package | Responsibility | Depends on |
|---|---|---|
| `cmd/hostpulse` | CLI: `serve`, `check`, `validate`, `version`, `help`; flags; signals; exit codes | everything below |
| `internal/config` | YAML load, defaults, strict decoding, validation, `Duration` type, probe display targets | yaml.v3 |
| `internal/model` | `Snapshot` and its sections; JSON shape of `/api/v1/snapshot` | stdlib |
| `internal/collector` | `Collector` interface | model |
| `internal/collector/host` | `/proc`, `/sys` parsing; `statfs` with timeout and stuck-mount tracking | config, model (stdlib `syscall`) |
| `internal/collector/docker` | Engine API client over a unix socket | config, model |
| `internal/collector/systemd` | failed units via `systemctl` | config, model |
| `internal/collector/probe` | HTTP(S) and TCP probes; TLS expiry | config, model |
| `internal/gather` | runs collectors with timeouts, merges sections, single-flight TTL cache | collector, model |
| `internal/metrics` | snapshot → Prometheus const metrics; label sanitising; metric name list | client_golang, model |
| `internal/server` | HTTP routes, timeouts, graceful shutdown | gather, metrics |
| `internal/check` | threshold and rule evaluation; text and JSON report | config, model |
| `internal/buildinfo` | version/commit set via `-ldflags`; Go version | stdlib |

Rules: `internal/model` imports nothing from the project. Collectors never import each other, `gather`,
`metrics`, `server` or `check`. Only `cmd/hostpulse` and `gather.FromConfig` know the concrete collectors.

## 3. Data flow

1. **Startup.** `cmd/hostpulse` loads and validates config (`config.Load`). Any validation error exits 3
   and prints every problem.
2. **Gather.** `Gatherer.Snapshot(ctx)`:
   - returns the cached snapshot if it is younger than `cache_ttl`;
   - otherwise joins the in-flight gather or starts one (single-flight);
   - each collector runs in its own goroutine with `context.WithTimeout(collector_timeout)` and its own
     scratch `*model.Snapshot`;
   - a collector whose previous run is still outstanding is not started again; it is reported as
     failed with `previous run still in progress`;
   - when all collectors finish or time out, their sections are merged into a fresh snapshot with a
     `Collectors []CollectorStatus` list; the result is cached;
   - if the *caller's* ctx ends first, `Snapshot` returns `(nil, ctx.Err())` immediately; the gather
     continues in the background (bounded by the collector timeout) and still fills the cache.
3. **Expose.**
   - `/metrics`: snapshot with `r.Context()` → per-request `prometheus.Registry` holding a
     `SnapshotCollector` plus Go/process collectors → `promhttp.HandlerFor(..., ContinueOnError)`.
     If no snapshot is available, only build info, Go and process metrics are exposed, plus
     `hostpulse_snapshot_success 0`.
   - `/api/v1/snapshot`: JSON of the snapshot, or 503 `{"error": "..."}`.
   - `check`: `check.Evaluate(snapshot, cfg)` → text or JSON → exit code.

## 4. Interfaces and contracts

### 4.1 Collector

```go
package collector

// Collector fills exactly one section of the Snapshot it is given.
// s is private to this call; implementations must not retain it.
// Implementations must return promptly when ctx is done.
// A returned error marks the collector failed; it never aborts other collectors.
type Collector interface {
    Name() string                                       // "host", "docker", "systemd", "probes"
    Collect(ctx context.Context, s *model.Snapshot) error
}
```

Section ownership: host → `s.Host`, docker → `s.Docker`, systemd → `s.Systemd`, probes → `s.Probes`.
`Docker` and `Systemd` collectors set `Available=false` plus `Error` (and return `nil`) when the
daemon or `systemctl` is unreachable, so `docker_up`/`systemd_up` can be exported as 0.

### 4.2 Gatherer

```go
package gather

type Options struct {
    TTL              time.Duration // 0 disables caching
    CollectorTimeout time.Duration // per collector, > 0
    Log              *slog.Logger
    Now              func() time.Time // tests
    Hostname         string
}
func New(cs []collector.Collector, o Options) *Gatherer
func FromConfig(cfg config.Config, log *slog.Logger) *Gatherer
func (g *Gatherer) Snapshot(ctx context.Context) (*model.Snapshot, error) // result is read-only
```

### 4.3 HTTP API (FR-02..FR-04)

| Method | Path | 200 response | Errors |
|---|---|---|---|
| GET, HEAD | `/metrics` | Prometheus text format (`text/plain; version=0.0.4` or OpenMetrics by negotiation) | never 500 for a bad series (ContinueOnError) |
| GET, HEAD | `/healthz` | `ok\n` | — |
| GET, HEAD | `/api/v1/snapshot` | `application/json`, `model.Snapshot` | 503 `{"error":"..."}` when the snapshot is unavailable |
| GET | `/` | small HTML index linking the above | — |
| other methods | any known path | — | 405 with `Allow: GET, HEAD` |
| any | unknown path | — | 404 |

Server timeouts: `ReadHeaderTimeout` 5 s, `ReadTimeout` 10 s, `WriteTimeout` 30 s, `IdleTimeout` 60 s,
`MaxHeaderBytes` 64 KiB. Shutdown grace 10 s (FR-14).

### 4.4 Snapshot JSON (excerpt)

```json
{
  "timestamp": "2026-12-15T10:00:00Z",
  "hostname": "web-1",
  "host": { "uptime_seconds": 0, "cpu": {"count": 4, "times_seconds": {"user": 0}, "usage_percent": 0},
            "load": {"load1": 0, "load5": 0, "load15": 0}, "memory": {}, "filesystems": [], "network": [],
            "temperatures": [] },
  "docker": { "available": true, "containers": [ {"name": "db", "state": "running", "restart_count": 0} ] },
  "systemd": { "available": true, "failed_units": [] },
  "probes": [ {"name": "site", "type": "http", "target": "https://example.com/", "success": true,
               "status_code": 200, "tls_not_after": 1767225600, "tls_verified": true} ],
  "collectors": [ {"name": "host", "success": true, "duration_seconds": 0.01} ]
}
```

`probes[].target` is always the **display target** (§7). Field names are snake_case and stable once
v0.1.0 is tagged.

### 4.5 Metrics contract (all prefixed `hostpulse_`)

| Name | Type | Labels |
|---|---|---|
| `build_info` | gauge (1) | version, commit, go_version |
| `snapshot_success` | gauge | — |
| `collector_success`, `collector_duration_seconds` | gauge | collector |
| `cpu_seconds_total` | counter | mode |
| `cpus` | gauge | — |
| `load1`, `load5`, `load15` | gauge | — |
| `memory_total_bytes`, `memory_available_bytes`, `swap_total_bytes`, `swap_free_bytes` | gauge | — |
| `uptime_seconds` | gauge | — |
| `filesystem_size_bytes`, `filesystem_free_bytes`, `filesystem_avail_bytes` | gauge | device, mountpoint, fstype |
| `filesystem_stuck` | gauge | mountpoint |
| `network_{receive,transmit}_{bytes,errors,dropped}_total` | counter | interface |
| `temperature_celsius` | gauge | zone, type |
| `docker_up` | gauge | — |
| `docker_container_state` | gauge (state-set) | name, image, state |
| `docker_container_restarts` | gauge | name, image |
| `docker_container_cpu_usage_seconds_total` | counter | name, image |
| `docker_container_memory_working_set_bytes`, `docker_container_memory_limit_bytes` | gauge | name, image |
| `docker_container_unhealthy`, `docker_container_oom_killed` | gauge | name, image |
| `systemd_up`, `systemd_failed_units` | gauge | — |
| `systemd_unit_failed` | gauge | unit |
| `probe_success`, `probe_duration_seconds` | gauge | name, type, target |
| `probe_http_status_code` | gauge | name, target |
| `probe_tls_cert_expiry_timestamp_seconds` | gauge | name, target |
| `probe_tls_verified` | gauge | name, target |

No gauge ends in `_count`, `_sum`, `_bucket` or `_total` (reserved suffixes). The exported slice
`metrics.Names` lists every name; tests check the dashboard and README against it.

### 4.6 CLI contract (FR-10, FR-11, FR-21)

```
hostpulse serve    [-config FILE] [-listen ADDR]
hostpulse check    [-config FILE] [-json] [-timeout DURATION]   exit 0 OK, 1 WARNING, 2 CRITICAL, 3 UNKNOWN
hostpulse validate  -config FILE
hostpulse version
hostpulse help
```

Without `-config`, built-in defaults are used (host collector on, Docker on, systemd off, no probes).

## 5. Configuration

YAML, strict (`KnownFields(true)`). Durations use `config.Duration`, which accepts Go duration strings
(`"5s"`, `"1m30s"`) and the bare integer `0`; any other bare integer is rejected with a hint to add a
unit. Validation collects every problem and returns them joined (`errors.Join`).

Key settings and defaults: `listen: 127.0.0.1:9877`, `cache_ttl: 5s`, `collector_timeout: 15s`,
`log.level: info`, `log.format: text`; `host.statfs_timeout: 2s`, `host.fs_types` (local filesystems
only; `nfs`, `nfs4`, `cifs` are opt-in); `docker.socket: /var/run/docker.sock`, `docker.timeout: 10s`,
`docker.required: false`; `systemd.enabled: false`; `probes: []`; thresholds `memory_used_percent`
85/95, `disk_used_percent` 80/90, `load_per_cpu` 1.5/3, `tls_expiry_days` 14/7.

Probe credentials (FR-19): `basic_auth: {username, password_env}` and `bearer_token_env` name
environment variables that are read when the probe runs. A missing variable makes that probe fail
with `environment variable X is not set`; the value is never logged.

## 6. Error handling

- **Config errors** → exit 3 with all problems listed; the server never starts on an invalid config.
- **Collector errors** → `CollectorStatus{Success:false, Error}`, `hostpulse_collector_success 0`, a
  `WARN` result in `check`, a `warn` log line; other collectors are unaffected.
- **Collector timeouts** → same as an error, with `Error: "timed out after 15s"`.
- **Unavailable dependencies** (Docker daemon, `systemctl`) → section with `Available:false`; not a
  collector failure. `check` reports Docker unavailable as OK unless `docker.required: true`.
- **Per-item errors** (one container's stats, one mountpoint) → recorded on that item; the collector
  still succeeds.
- **Exposition errors** → bad label values are sanitised; any remaining per-metric error is logged and
  the metric skipped (`ContinueOnError`).
- **Caller timeouts** → `/api/v1/snapshot` 503; `check` exit 3 with `UNKNOWN: timed out after X`.
- Errors are wrapped with `%w` and context (`fmt.Errorf("read %s: %w", path, err)`); sentinel errors
  are compared with `errors.Is`. No `panic` outside `main` initialisation; no `Must*` constructors on
  data-dependent input.

## 7. Security model

- **Exposure:** listens on `127.0.0.1:9877` by default, in the binary *and* the container image. Binding
  elsewhere is an explicit choice (`-listen`). No authentication on the endpoint (out of scope); the
  README says to bind to loopback or use a reverse proxy.
- **Read-only host access:** reads `/proc`, `/sys`, `statfs`; never writes to them. Docker client issues
  GET requests only (enforced by a test). The README notes that mounting the socket `:ro` does **not**
  restrict the Docker API — read access to the socket is root-equivalent, and the operator must decide.
- **Secrets:** never embedded in probe URLs (validation rejects userinfo); read from env at run time;
  never in labels, JSON, check output or logs. Display target = scheme + host[:port] + path, with no
  userinfo, query or fragment.
- **Container hardening (compose):** non-root distroless image, `read_only`, `cap_drop: [ALL]`,
  `no-new-privileges`, socket and host root mounted read-only; Grafana admin password must be supplied
  (`GRAFANA_ADMIN_PASSWORD`, no default).
- **Supply chain:** two direct dependencies; `go.sum` committed; CI pins actions by major version;
  goreleaser publishes checksums.
- **Repository hygiene:** CI fails on absolute home-directory paths in the tree.

## 8. Directory layout to build

```
.
├── cmd/hostpulse/            main.go, main_test.go
├── internal/
│   ├── buildinfo/            buildinfo.go
│   ├── config/               config.go, duration.go, validate.go, probe_target.go, *_test.go
│   ├── model/                model.go
│   ├── collector/            collector.go
│   │   ├── host/             host.go, parse.go, statfs.go, statfs_linux.go, *_test.go, testdata/
│   │   ├── docker/           docker.go, *_test.go
│   │   ├── systemd/          systemd.go, *_test.go
│   │   └── probe/            probe.go, tls.go, *_test.go
│   ├── gather/               gather.go, gather_test.go
│   ├── metrics/              metrics.go, names.go, sanitize.go, *_test.go
│   ├── server/               server.go, server_test.go
│   └── check/                check.go, check_test.go
├── configs/hostpulse.example.yaml
├── deploy/                   compose stack config, prometheus.yml, grafana/{dashboards,provisioning}
├── docs/                     ARCHITECTURE.md, REQUIREMENTS.md, decisions/, plans/
├── .github/workflows/        ci.yml, release.yml
├── .golangci.yml  .goreleaser.yaml  Dockerfile  .dockerignore  docker-compose.yml  Makefile
├── AGENTS.md  README.md  LICENSE  CHANGELOG.md
└── go.mod  go.sum
```
