# hostpulse

[![CI](https://github.com/nadarallen/hostpulse/actions/workflows/ci.yml/badge.svg)](https://github.com/nadarallen/hostpulse/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Status: architecture/planning — implementation in progress.**
Nothing described below works yet. This repository currently holds the design, requirements and
implementation plan. Features and examples are marked *planned*.

hostpulse is a planned single static Go binary that monitors a Linux host and its Docker containers,
exposes the results as Prometheus metrics, ships a Grafana dashboard, and doubles as a one-shot health
checker for cron jobs and CI.

## The problem

On a single VPS, a homelab server or an edge box you usually want three things: host metrics, container
health and "is my site up?" probes. Today that means running and wiring together node_exporter,
cAdvisor and blackbox_exporter, and then writing shell scripts for cron alerts. That is a lot of moving
parts for one machine.

hostpulse aims to cover the common 80% in one small process with safe defaults. It is deliberately
shallower than those specialised tools and is not meant to replace them at scale.

## Who it is for

- Operators of one or a few Linux machines (VPS, homelab, edge devices) running Docker.
- People who want a `check` command with Nagios-style exit codes for cron, CI or a deployment gate.
- Anyone already running Prometheus and Grafana who wants one more lightweight target.

## Planned features

| Area | Planned capability |
|---|---|
| Host | CPU time by mode, CPU count, load, memory and swap, filesystems, network counters, uptime, thermal zones — read directly from `/proc`, `/sys` and `statfs` |
| Docker | Per-container state, health, restarts, OOM kills, exit code, CPU time and memory working set, via the Docker Engine API (read-only GET requests) |
| systemd | Optional: list of failed units |
| Probes | HTTP(S) and TCP checks with latency, status code and TLS certificate expiry (earliest in the chain, reported even when the handshake fails) |
| Prometheus | `/metrics` endpoint that passes `promtool` lint; JSON snapshot at `/api/v1/snapshot` |
| CLI | `hostpulse check` with exit codes 0 OK / 1 WARNING / 2 CRITICAL / 3 UNKNOWN, text or JSON output |
| Robustness | Every collector has a timeout; a stale NFS mount or a hung Docker daemon cannot block scrapes or `check` |
| Security | Listens on `127.0.0.1` by default (also in the container image); probe credentials come from environment variables and never appear in metrics, JSON or logs |
| Packaging | Static binary for linux/amd64 and linux/arm64, distroless container image, compose stack with Prometheus and a provisioned Grafana dashboard |

## Planned usage

> *Planned* — these commands describe the intended interface (see
> [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) §4.6). They do not work yet.

```sh
# Run the exporter on loopback with built-in defaults
hostpulse serve

# Run with a config file and expose to a Prometheus server on another machine
hostpulse serve -config /etc/hostpulse/hostpulse.yaml -listen 0.0.0.0:9877

# One-shot health check for cron or CI; exit code tells the result
hostpulse check -config /etc/hostpulse/hostpulse.yaml -timeout 30s
hostpulse check -json | jq .status

# Validate a config file
hostpulse validate -config hostpulse.yaml
```

A planned configuration excerpt:

```yaml
listen: "127.0.0.1:9877"
cache_ttl: 5s
docker:
  enabled: true
  required: false
probes:
  - name: website
    type: http
    target: https://example.com/
  - name: api
    type: http
    target: https://api.example.com/health
    bearer_token_env: API_TOKEN      # secret read from the environment, never from the file
  - name: postgres
    type: tcp
    target: "127.0.0.1:5432"
thresholds:
  disk_used_percent: {warn: 80, crit: 90}
  tls_expiry_days:   {warn: 14, crit: 7}
```

A planned cron entry:

```cron
*/5 * * * * hostpulse check -config /etc/hostpulse/hostpulse.yaml || logger -t hostpulse "health check failed"
```

## Documentation

- [Architecture](docs/ARCHITECTURE.md) — modules, data flow, interfaces, security model, layout.
- [Requirements](docs/REQUIREMENTS.md) — functional and non-functional requirements with stable IDs.
- [ADR 0001](docs/decisions/0001-architecture-and-dependencies.md) — snapshot architecture and dependency choices.
- [Implementation plan](docs/plans/IMPLEMENTATION_PLAN.md) — ordered milestones, tasks and tests, with a progress checklist.
- [Lessons from the prototype](docs/plans/LESSONS_FROM_PROTOTYPE.md) — review findings turned into must-avoid and must-test items.

## Design principles

- One data model feeds metrics, JSON and `check`, so they never disagree.
- Two direct dependencies: `prometheus/client_golang` and `gopkg.in/yaml.v3`.
- Linux only, no cgo, read-only access to the host.
- Honest docs: features are marked planned until they are implemented and tested.

## Contributing

The work is tracked in [docs/plans/IMPLEMENTATION_PLAN.md](docs/plans/IMPLEMENTATION_PLAN.md).
Contributor and coding-agent instructions are in [AGENTS.md](AGENTS.md).

## License

[MIT](LICENSE) © 2026 Allen Nadar
