# Lessons from the prototype

A throwaway prototype of hostpulse was built and reviewed before this plan was written. Its QA review
found 0 blockers, 5 majors and 11 minors. Every finding is restated here as a **must avoid** rule and a
**must test** item. Each item names the plan task that covers it; a task is not done until its
must-test items pass.

> **Reference:** the prototype lives on a local-only git branch named `prototype` in the original
> working copy. It is **not** pushed to GitHub. If you have access to that working copy, you may read it
> (`git show prototype:<path>`) for parsing details and fixtures. Do not merge, cherry-pick or copy it
> wholesale: re-implement against this plan so that every lesson below is applied.

## What worked (keep)

- The snapshot model (one data path for metrics, JSON and `check`).
- Hand-parsed `/proc` with fixture files; a fake Docker daemon on a unix socket in tests; `httptest` for probes.
- Const metrics built from the snapshot; counters vs gauges and units were correct.
- `used%` computed as `used / (used + avail)`, matching `df`.
- Docker client that only sends GET; keep-alives disabled on probe transports; no goroutine or fd leaks.
- Loopback default listener in the binary; `ReadHeaderTimeout` set.
- Hardened compose service (non-root, read-only, `cap_drop: ALL`, `no-new-privileges`).

## Majors

### L-01 A hung `statfs` froze everything (prototype M-1)
- **Must avoid:** calling `syscall.Statfs` (or any blocking syscall) without a timeout; holding the
  gatherer mutex while waiting on collectors; `check -timeout` that only checks `ctx.Err()` after the
  gather returns; network filesystems in the default `fs_types`.
- **Must test:**
  - `TestFilesystemsStatfsHangReturnsWithinTimeout`: an injected statfs that blocks forever → `Collect`
    returns within `statfs_timeout + 500ms`; the mount is marked `Stuck`.
  - `TestFilesystemsSkipsMountStillStuck`: second collect while the first call is outstanding → statfs is
    not called again for that mount (call counter stays 1).
  - `TestSnapshotReturnsWhenCollectorBlocks` (gather): a collector that ignores ctx → `Snapshot` returns
    by the collector timeout with that collector `Success:false`, `Error` contains `timed out`.
  - `TestSnapshotHonoursCallerContext` (gather): caller ctx 100 ms, collector blocks → returns
    `context.DeadlineExceeded` within 300 ms.
  - `TestCheckTimeoutExitsUnknown` (cmd): blocking collector, `-timeout 200ms` → exit 3 within 1 s.
  - `TestDefaultsExcludeNetworkFilesystems` (config).
- **Tasks:** T2.2, T3.3, T7.1, T10.2.

### L-02 Probe credentials leaked into labels, JSON and check output (prototype M-2)
- **Must avoid:** printing `config.Probe.Target` anywhere; accepting `user:pass@` in URLs; logging
  secrets or full URLs with query strings.
- **Must test:**
  - `TestValidateRejectsUserinfoInTarget`, `TestDisplayTargetStripsQueryAndFragment`.
  - `TestProbeBasicAuthFromEnv`, `TestProbeBearerTokenFromEnv`, `TestProbeMissingEnvFailsWithoutValue`.
  - `TestMetricsProbeLabelUsesDisplayTarget`, `TestCheckProbeMessageHasNoSecret`,
    `TestSnapshotJSONHasNoSecret` (server).
- **Tasks:** T2.2, T6.1, T8.2, T9.1, T10.1.

### L-03 The container image listened on 0.0.0.0 (prototype M-3)
- **Must avoid:** `CMD ["serve", "-listen", "0.0.0.0:9877"]` or any non-loopback default.
- **Must test:** `TestDockerfileDefaultIsLoopback` (reads `Dockerfile`, asserts no `0.0.0.0` in `CMD`),
  and a CI smoke step that runs the image and checks the log line `listening addr=127.0.0.1:9877`.
- **Tasks:** T11.1.

### L-04 Personal paths and private tooling files in the public tree and history (prototype M-4)
- **Must avoid:** absolute local paths (`/home/<user>/…`, `/Users/<user>/…`), personal e-mail addresses,
  editor/agent-specific config files, empty template documents, ADRs left "Proposed" for implemented
  designs.
- **Must test:** the CI privacy step (`git grep` for home-directory paths) stays green; reviewers check
  `git log -p` before any push.
- **Tasks:** T1.2 (CI step), every task's definition of done.

### L-05 One non-UTF-8 label value turned every scrape into HTTP 500 (prototype M-5)
- **Must avoid:** `prometheus.MustNewConstMetric` on data-dependent values; the default
  `promhttp.HTTPErrorOnError`.
- **Must test:** `TestEmitInvalidUTF8MountpointDoesNotPanic`, `TestSanitizeLabel` (table),
  `TestMetricsEndpointSurvivesBadLabel` (server: 200 and other series still present).
- **Tasks:** T8.1, T8.2, T9.1.

## Minors

### L-06 `_count` suffix on gauges failed promtool lint (prototype m-1)
- **Must avoid:** `hostpulse_cpu_count`, `hostpulse_docker_container_restart_count`. Use `hostpulse_cpus`
  and `hostpulse_docker_container_restarts`.
- **Must test:** `TestMetricsLintClean` (`testutil.CollectAndLint` returns no problems);
  `TestNoReservedSuffixOnGauges`; `TestDashboardUsesKnownMetrics`.
- **Tasks:** T8.1, T8.2, T11.2.

### L-07 `cache_ttl: 0` was rejected by YAML (prototype m-2)
- **Must avoid:** plain `time.Duration` fields in YAML structs; README text that does not match behaviour.
- **Must test:** `TestDurationUnmarshal` table: `"5s"`, `"0s"`, `0` accepted; `5` and `"abc"` rejected with a
  message that mentions a unit.
- **Tasks:** T2.1.

### L-08 `go.mod` pinned a patch release (prototype m-3)
- **Must avoid:** `go 1.27.5`. Use `go 1.27.0` unless a later patch is required, and say why in the
  commit.
- **Must test:** CI uses `go-version-file: go.mod`; the release job builds with that version.
- **Tasks:** T1.1, T12.1.

### L-09 goreleaser was configured but never invoked (prototype m-4)
- **Must avoid:** a release config with no workflow.
- **Must test:** `goreleaser check` and `goreleaser release --snapshot --clean` in CI on pull requests
  that touch release files; `release.yml` triggers on `v*` tags only.
- **Tasks:** T12.1, T12.2.

### L-10 TLS expiry alert went silent on handshake failure (prototype m-5)
- **Must avoid:** reporting only the leaf `NotAfter` and only after a successful verified handshake.
- **Must test:** `TestTLSExpiryEarliestInChain`, `TestTLSExpiryReportedWhenCertExpired`,
  `TestTLSExpiryReportedWhenUntrusted` (expiry present, `tls_verified=false`, `success=false`),
  `TestCheckTLSExpiryThresholds`.
- **Tasks:** T6.2, T10.1.

### L-11 Stale and misleading text (prototype m-6)
- **Must avoid:** "will be green once …" claims, counts that are not checked ("all 18 queries"), links to
  files that do not exist.
- **Must test:** `TestDocsLinksResolve` (walks `*.md`, checks relative links exist) and
  `TestReadmeMetricsMatchNames`.
- **Tasks:** T12.3.

### L-12 CLI usage text omitted flags (prototype m-7)
- **Must avoid:** a hand-written usage string that drifts from the flag sets.
- **Must test:** `TestUsageListsEveryFlag` (iterates each subcommand's `flag.FlagSet`);
  `TestValidateRequiresConfig`.
- **Tasks:** T10.2.

### L-13 Used `Bsize` instead of `Frsize` (prototype m-8)
- **Must avoid:** `st.Bsize` for block math.
- **Must test:** `TestStatfsUsesFragmentSize` (pure function from a `syscall.Statfs_t` with Bsize≠Frsize).
- **Tasks:** T3.3.

### L-14 Scrapes ignored client cancellation (prototype m-9)
- **Must avoid:** `context.Background()` in the exporter path.
- **Must test:** `TestMetricsHandlerUsesRequestContext` (cancelled request → handler returns quickly,
  no goroutine growth).
- **Tasks:** T9.1.

### L-15 TCP targets were weakly validated (prototype m-10)
- **Must avoid:** accepting `host:abc` or ports outside 1–65535.
- **Must test:** `TestValidateTCPTarget` table.
- **Tasks:** T2.2.

### L-16 Grafana defaulted to admin/admin (prototype m-11)
- **Must avoid:** `${GRAFANA_ADMIN_PASSWORD:-admin}`.
- **Must test:** compose uses `${GRAFANA_ADMIN_PASSWORD:?…}`; `docker compose config` fails without it
  (CI step).
- **Tasks:** T11.2.

## Process lessons

- Accept the ADR before building; keep the ADR status honest.
- Keep the README status line truthful at each milestone; mark unimplemented features "planned".
- Commit after each task with a conventional message (`feat(config): …`, `test(host): …`).
- Run `go test -race ./...`, `go vet ./...` and `golangci-lint run` before marking any task done.
