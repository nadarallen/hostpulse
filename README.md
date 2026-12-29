# hostpulse

[![CI](https://github.com/nadarallen/hostpulse/actions/workflows/ci.yml/badge.svg)](https://github.com/nadarallen/hostpulse/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Status: v0.1.0 released** — see [Releases](https://github.com/nadarallen/hostpulse/releases).

hostpulse is a single static Go binary for Linux (`amd64` and `arm64`, `CGO_ENABLED=0`) that monitors a Linux host, its Docker containers, optional failed systemd units, and HTTP(S)/TCP endpoints. One snapshot model drives the Prometheus `/metrics` endpoint, the `/api/v1/snapshot` JSON endpoint, and the one-shot `check` CLI.

## Screenshots

The Grafana dashboard that comes with the Compose stack:

![Grafana dashboard with CPU, memory, load, disks, network, temperatures, containers and probes](docs/images/grafana.png)

`hostpulse check` answers the same questions once, for cron or CI. Here a container that ended with an error gives a warning, and a service that doesn't answer makes the result critical:

![Terminal output of hostpulse check with fifteen OK lines, one warning, one critical line and exit code 2](docs/images/check.png)

*Taken on a laptop with made-up shop containers.*

## How it works

hostpulse takes one picture of the machine (a snapshot) and shows it in three ways: as metrics for Prometheus, as JSON, and as a one-time check. All three use the same collectors and the same data format.

```mermaid
flowchart LR
    Proc["/proc, /sys,<br/>disks"] --> Host["Host collector"]
    Sock["Docker socket"] --> Docker["Docker collector"]
    Ctl["systemctl"] --> Sys["systemd collector"]
    Net["Websites and<br/>TCP ports"] --> Probe["Probe collector"]
    Host --> Snap["Snapshot<br/>(kept for 5 seconds)"]
    Docker --> Snap
    Sys --> Snap
    Probe --> Snap
    Snap --> M["/metrics"]
    Snap --> J["/api/v1/snapshot"]
    Snap --> C["hostpulse check"]
    M --> Prom["Prometheus"]
    Prom --> Graf["Grafana"]
    C --> Exit["Exit code 0 to 3"]
```

1. **Start.** hostpulse reads its YAML file. If anything is wrong, it lists every mistake and stops.
2. **Collect.** When someone asks for data, up to four collectors run at the same time: host, Docker, systemd and probes. Each can be turned off. Each has its own time limit.
3. **Stay up when something hangs.** A slow collector is marked as failed, and the others still report. A disk that doesn't answer is remembered and skipped.
4. **Join.** The parts become one snapshot, which is kept for 5 seconds. Several requests at once share one collection, so asking more often doesn't slow the machine down.
5. **Show.** Prometheus reads `/metrics`, and Grafana draws the graphs. Scripts can read the JSON.
6. **Judge.** `hostpulse check` compares the snapshot with your limits and ends with 0 (OK), 1 (warning), 2 (critical) or 3 (unknown), as Nagios does.

| Part | What it does | Code |
|---|---|---|
| Commands | `serve`, `check`, `validate`, `version` | `cmd/hostpulse` |
| Settings | YAML file, defaults and checks | `internal/config` |
| Collectors | Host, Docker, systemd, probes | `internal/collector/` |
| Gatherer | Runs collectors, time limits, joins and keeps the snapshot | `internal/gather` |
| Metrics and web server | Prometheus format, JSON, health page | `internal/metrics`, `internal/server` |
| Check | Limits, report and exit code | `internal/check` |
| Dashboard and stack | Grafana, Prometheus and Compose files | `deploy/`, `docker-compose.yml` |

More in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Features

| Area | Capability |
|---|---|
| Host | CPU time by mode, logical CPU count, load averages, memory and swap, filesystems, per-interface network counters, uptime, and thermal zones read from `/proc`, `/sys`, and `statfs` |
| Docker | Per-container state, health, restart count, OOM-killed flag, exit code, CPU time, and memory working set via the Docker Engine API over a unix socket (GET requests only) |
| systemd | Optional failed-unit reporting via `systemctl list-units --state=failed` |
| Probes | Concurrent HTTP(S) and TCP checks with latency, HTTP status code, and earliest TLS certificate chain expiry (reported even on verification failures) |
| Prometheus & API | `/metrics` (`promhttp` with `ContinueOnError` and UTF-8 label sanitization), `/healthz`, `/api/v1/snapshot` |
| CLI | `serve`, `check` (Nagios-compatible exit codes `0` OK / `1` WARN / `2` CRIT / `3` UNKNOWN, text or `-json`), `validate`, `version`, `help` |
| Robustness | Single-flight TTL snapshot cache (`cache_ttl: 0` disables caching), per-collector timeouts, and timeout-guarded `statfs` that remembers and skips hung mounts |
| Packaging | Multi-stage non-root distroless `Dockerfile`, hardened `docker-compose.yml` with Prometheus and provisioned Grafana dashboard, GoReleaser v2 config |

## Usage

```sh
# Run the exporter on loopback (127.0.0.1:9877) with built-in defaults
hostpulse serve

# Run with a config file and listen override
hostpulse serve -config /etc/hostpulse/hostpulse.yaml -listen 0.0.0.0:9877

# One-shot health check for cron or CI; exit code tells the result (0/1/2/3)
hostpulse check -config /etc/hostpulse/hostpulse.yaml -timeout 30s
hostpulse check -json

# Validate a YAML config file
hostpulse validate -config configs/hostpulse.example.yaml

# Print version metadata or CLI usage
hostpulse version
hostpulse help
```

See [configs/hostpulse.example.yaml](configs/hostpulse.example.yaml) for every configuration key and its default (`cache_ttl: 0` or `0s` disables caching; `host.fs_types` excludes network filesystems such as `nfs` and `cifs` unless explicitly opted in).

Example cron entry:

```cron
*/5 * * * * hostpulse check -config /etc/hostpulse/hostpulse.yaml || logger -t hostpulse "health check failed"
```

## Docker Compose stack

A hardened Compose setup for hostpulse, Prometheus, and Grafana lives in [docker-compose.yml](docker-compose.yml):

```sh
export GRAFANA_ADMIN_PASSWORD="change-me"
export DOCKER_GID=$(stat -c %g /var/run/docker.sock)
docker compose up -d
```

All services bind to `127.0.0.1` (`9877`, `9090`, `3000`) and Grafana refuses to start unless `GRAFANA_ADMIN_PASSWORD` is set. Set `DOCKER_GID` to match the host's Docker socket group (defaults to `999` in [docker-compose.yml](docker-compose.yml)) so the non-root container can read `/var/run/docker.sock`.

In container deployments, `host.rootfs_path` in [deploy/hostpulse.compose.yaml](deploy/hostpulse.compose.yaml) (`/host`) must match the host-root bind mount target in [docker-compose.yml](docker-compose.yml) (`- /:/host:ro,rslave`).

## Metrics

All metrics exposed on `/metrics` (in addition to standard Go and process collectors):

| Metric | Type | Labels |
|---|---|---|
| `hostpulse_build_info` | gauge | `version`, `commit`, `go_version` |
| `hostpulse_snapshot_success` | gauge | — |
| `hostpulse_collector_success` | gauge | `collector` |
| `hostpulse_collector_duration_seconds` | gauge | `collector` |
| `hostpulse_cpu_seconds_total` | counter | `mode` |
| `hostpulse_cpus` | gauge | — |
| `hostpulse_load1` | gauge | — |
| `hostpulse_load5` | gauge | — |
| `hostpulse_load15` | gauge | — |
| `hostpulse_memory_total_bytes` | gauge | — |
| `hostpulse_memory_available_bytes` | gauge | — |
| `hostpulse_swap_total_bytes` | gauge | — |
| `hostpulse_swap_free_bytes` | gauge | — |
| `hostpulse_uptime_seconds` | gauge | — |
| `hostpulse_filesystem_size_bytes` | gauge | `device`, `mountpoint`, `fstype` |
| `hostpulse_filesystem_free_bytes` | gauge | `device`, `mountpoint`, `fstype` |
| `hostpulse_filesystem_avail_bytes` | gauge | `device`, `mountpoint`, `fstype` |
| `hostpulse_filesystem_stuck` | gauge | `mountpoint` |
| `hostpulse_network_receive_bytes_total` | counter | `interface` |
| `hostpulse_network_receive_errors_total` | counter | `interface` |
| `hostpulse_network_receive_dropped_total` | counter | `interface` |
| `hostpulse_network_transmit_bytes_total` | counter | `interface` |
| `hostpulse_network_transmit_errors_total` | counter | `interface` |
| `hostpulse_network_transmit_dropped_total` | counter | `interface` |
| `hostpulse_temperature_celsius` | gauge | `zone`, `type` |
| `hostpulse_docker_up` | gauge | — |
| `hostpulse_docker_container_state` | gauge | `name`, `image`, `state` |
| `hostpulse_docker_container_restarts` | gauge | `name`, `image` |
| `hostpulse_docker_container_cpu_usage_seconds_total` | counter | `name`, `image` |
| `hostpulse_docker_container_memory_working_set_bytes` | gauge | `name`, `image` |
| `hostpulse_docker_container_memory_limit_bytes` | gauge | `name`, `image` |
| `hostpulse_docker_container_unhealthy` | gauge | `name`, `image` |
| `hostpulse_docker_container_oom_killed` | gauge | `name`, `image` |
| `hostpulse_systemd_up` | gauge | — |
| `hostpulse_systemd_failed_units` | gauge | — |
| `hostpulse_systemd_unit_failed` | gauge | `unit` |
| `hostpulse_probe_success` | gauge | `name`, `type`, `target` |
| `hostpulse_probe_duration_seconds` | gauge | `name`, `type`, `target` |
| `hostpulse_probe_http_status_code` | gauge | `name`, `target` |
| `hostpulse_probe_tls_cert_expiry_timestamp_seconds` | gauge | `name`, `target` |
| `hostpulse_probe_tls_verified` | gauge | `name`, `target` |

## Security

- **Loopback by default:** Both the binary and the [Dockerfile](Dockerfile) default to `127.0.0.1:9877`. Exposing hostpulse beyond loopback requires explicitly setting `listen` or `-listen` (or placing an authenticating reverse proxy in front of it).
- **Docker socket privileges:** Mounting `/var/run/docker.sock:ro` does **not** restrict Docker Engine API access; read access to the Docker socket is effectively root-equivalent on the host. hostpulse only sends `GET` requests, and operators should disable `docker.enabled` where container metrics are not needed.
- **Credentials via environment:** Probe secrets use `basic_auth.password_env` and `bearer_token_env`, never inline URL userinfo (`user:pass@` is rejected by validation). Probe targets are redacted to `scheme://host[:port]/path` and error strings are scrubbed before reaching metrics, JSON, `check` output, or logs.

## Verification

Verified locally before release:

- `make ci` (`gofmt -l .`, `go vet ./...`, `golangci-lint run` v2.16.0, `go test -race ./...`) — 0 lint issues; all packages pass.
- `make build && ./bin/hostpulse version && ./bin/hostpulse check -config configs/hostpulse.example.yaml` — builds static binary and evaluates live host/Docker metrics.
- `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath ./...` — cross-compiles cleanly.
- `docker build -t hostpulse:dev .` and `docker run --rm hostpulse:dev version` / `serve` — builds distroless non-root image and logs `addr=127.0.0.1:9877`.
- `docker compose config -q` — fails without `GRAFANA_ADMIN_PASSWORD` and passes when set.
- `GOTOOLCHAIN=local goreleaser check` and `goreleaser release --snapshot --clean` — produces `linux/amd64` and `linux/arm64` archives and `checksums.txt`.
- `actionlint` and `govulncheck ./...` — clean (`No vulnerabilities found.`).

## Documentation

- [Architecture](docs/ARCHITECTURE.md) — modules, data flow, interfaces, security model, layout.
- [Requirements](docs/REQUIREMENTS.md) — functional and non-functional requirements with stable IDs.
- [ADR 0001](docs/decisions/0001-architecture-and-dependencies.md) — snapshot architecture and dependency choices.
- [Implementation plan](docs/plans/IMPLEMENTATION_PLAN.md) — ordered milestones, tasks, and completion checklist.
- [Lessons from the prototype](docs/plans/LESSONS_FROM_PROTOTYPE.md) — QA rules and regression tests.
- [Changelog](CHANGELOG.md) — release history.
- [Contributing](AGENTS.md) — contributor and coding-agent guidelines.

## License

[MIT](LICENSE) © 2026 Allen Nadar
