# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed
- README: screenshots of the Grafana dashboard and `hostpulse check`, and a "How it works" section.
- Grafana dashboard: readable units, and the container table lists every container with its state, restarts, health and out-of-memory kills.

## [0.1.0] - 2026-12-16

### Added
- Configuration loader (`internal/config`) with `config.Duration`, strict YAML decoding (`KnownFields`), built-in safe defaults, and multi-error validation (`listen`, timeouts, probes, thresholds).
- Unified snapshot data model (`internal/model`) and collector interface (`internal/collector`).
- Host collector (`internal/collector/host`) reading `/proc` and `/sys` with timeout-guarded `statfs` and stuck-mount tracking.
- Docker collector (`internal/collector/docker`) querying the Docker Engine API over a unix socket with `GET`-only requests and bounded concurrency.
- Optional systemd collector (`internal/collector/systemd`) reporting failed units via `systemctl`.
- HTTP(S) and TCP probe collector (`internal/collector/probe`) with environment-variable credentials, secret redaction, and TLS chain expiry inspection even on handshake verification failures.
- Single-flight TTL-cached gatherer (`internal/gather`) with per-collector timeouts and panic recovery.
- Prometheus exporter (`internal/metrics`) emitting const metrics with UTF-8 label sanitization, and HTTP server (`internal/server`) serving `/metrics`, `/healthz`, `/api/v1/snapshot`, and `/` with defensive timeouts and graceful shutdown.
- Health evaluator (`internal/check`) and CLI (`cmd/hostpulse`: `serve`, `check`, `validate`, `version`, `help`).
- Multi-stage non-root distroless `Dockerfile`, hardened `docker-compose.yml` with Prometheus and Grafana dashboard, GoReleaser v2 config, and GitHub Actions CI and release workflows.

### Security
- Loopback default listener (`127.0.0.1:9877`) in both the binary and container image.
- Probe credentials read from environment variables only (`basic_auth.password_env`, `bearer_token_env`) and never embedded in URLs, labels, JSON, or logs.
- Grafana compose service requires `GRAFANA_ADMIN_PASSWORD` without an insecure default.
- CI privacy check enforces zero absolute home-directory paths in the repository tree.
