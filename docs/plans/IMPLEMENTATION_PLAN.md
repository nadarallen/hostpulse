# Implementation plan — hostpulse v0.1.0

This is the build order for hostpulse. Work **milestone by milestone, task by task, in order**. Each
task lists the files to create, the API to implement, the unit tests to write (name → what it asserts),
edge cases, the acceptance command and a definition of done.

Read first: [../ARCHITECTURE.md](../ARCHITECTURE.md), [../REQUIREMENTS.md](../REQUIREMENTS.md),
[../decisions/0001-architecture-and-dependencies.md](../decisions/0001-architecture-and-dependencies.md),
[LESSONS_FROM_PROTOTYPE.md](LESSONS_FROM_PROTOTYPE.md) (L-xx items are referenced below).

## Conventions for every task

- **Acceptance command** (referred to as `ACCEPT` below), run from the repository root:
  ```sh
  test -z "$(gofmt -l .)" && go vet ./... && golangci-lint run && go test -race ./...
  ```
  After T1.1 this is also `make ci`. A task may add extra commands; they are listed in the task.
- **Definition of done (common to all tasks)**, in addition to the task's own items:
  1. `ACCEPT` passes locally with zero lint findings (no `//nolint` without a written reason).
  2. Every test named in the task exists with that exact name and passes.
  3. Exported identifiers have doc comments. Errors are wrapped with context (`%w`).
  4. No secrets, no absolute local paths, no personal data in code, tests, fixtures or commit messages.
  5. The task's checkbox in the [checklist](#progress-checklist) is ticked in the same commit.
  6. One commit per task, conventional message, e.g. `feat(config): duration type (T2.1)`.
- Tests use the standard `testing` package only (table-driven where it fits, `t.Parallel()` where safe,
  `t.TempDir()` for files). No test may need root, Docker, systemd, a real NFS mount or the internet.
- Module path: `github.com/nadarallen/hostpulse`. Go version: `go 1.27.0` in `go.mod` (L-08).
- Allowed direct dependencies: `github.com/prometheus/client_golang`, `gopkg.in/yaml.v3`. Anything
  else requires a new ADR first (NFR-06).

---

## Milestone M1 — Tooling, lint and CI

### T1.1 Build tooling, lint config and build info
- **Requirements:** FR-17, FR-21, NFR-01, NFR-11
- **Files:** `Makefile`, `.golangci.yml`, `internal/buildinfo/buildinfo.go`, `internal/buildinfo/buildinfo_test.go`
- **API:**
  ```go
  package buildinfo
  var (
      Version = "dev"  // set with -ldflags "-X github.com/nadarallen/hostpulse/internal/buildinfo.Version=..."
      Commit  = "none"
  )
  type Info struct{ Version, Commit, GoVersion string }
  func Get() Info            // GoVersion from runtime.Version()
  func (i Info) String() string // "hostpulse <version> (commit <commit>, <go version>)"
  ```
- **Makefile targets:** `build` (`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X …"` → `bin/hostpulse`),
  `test`, `race`, `vet`, `fmt` (fails if gofmt would change files), `lint`, `ci` (fmt+vet+lint+race),
  `run`, `check`, `docker`, `clean`. Version from `git describe --tags --always --dirty`, fallback `dev`.
- **`.golangci.yml`:** golangci-lint **v2.16.0** (pinned; use the same version locally and in CI; v2.5 cannot read Go 1.27 export data), v2 config format (`version: "2"`). Linters: the `standard` set plus
  `bodyclose`, `errorlint`, `gosec`, `misspell`, `noctx`, `revive`, `unconvert`, `unparam`,
  `usestdlibvars`, `copyloopvar`. Formatters: `gofmt`, `goimports`. Exclude `gosec` G304 (file paths
  from config) only in `internal/collector/host` with a comment explaining why.
- **Tests:**
  - `TestGetDefaults` — with no ldflags, `Get()` returns `Version=="dev"`, `Commit=="none"`, `GoVersion==runtime.Version()`.
  - `TestInfoString` — `Info{"1.2.3","abc","go1.27.0"}.String()` equals `hostpulse 1.2.3 (commit abc, go1.27.0)`.
- **Edge cases:** `make build` outside a git checkout (no tags) still succeeds with `dev`.
- **Acceptance:** `ACCEPT`. (`make build` is expected to fail until T10.2 adds the main package.)
- **Done when:** `make ci` runs all four checks; `golangci-lint config verify` passes.

### T1.2 Full CI workflow
- **Requirements:** FR-17, NFR-03, NFR-10
- **Files:** `.github/workflows/ci.yml` (replace the placeholder)
- **Behaviour:** on push to `main` and on pull requests; `permissions: contents: read`; jobs:
  1. `lint`: checkout, `actions/setup-go` with `go-version-file: go.mod`, gofmt check, `go vet`,
     `golangci/golangci-lint-action` with `version: v2.16.0` (pinned; do not use `latest`).
  2. `test`: `go test -race -coverprofile=coverage.out ./...`, print total coverage.
  3. `build`: `CGO_ENABLED=0` build for `linux/amd64` and `linux/arm64` (matrix).
  4. `privacy`: `git grep -nE '/(home|Users)/[a-z][a-z0-9_-]+/'` excluding the workflow file itself must
     find nothing (L-04).
  5. `vuln`: `golang.org/x/vuln/cmd/govulncheck@latest ./...` (tool, not a module dependency).
- **Tests:** none in Go. Verify with `actionlint` (run via `go run github.com/rhysd/actionlint/cmd/actionlint@latest`).
- **Edge cases:** the workflow must not require secrets; it must pass on forks.
- **Acceptance:** `ACCEPT`; `actionlint` clean; the first push shows all jobs green.
- **Done when:** CI is green on `main` and the README badge points at this workflow.

---

## Milestone M2 — Configuration, model and collector interface

### T2.1 `config.Duration`
- **Requirements:** FR-12 (L-07)
- **Files:** `internal/config/duration.go`, `internal/config/duration_test.go`
- **API:**
  ```go
  type Duration time.Duration
  func (d *Duration) UnmarshalYAML(n *yaml.Node) error // "5s", "1m30s", "0s", bare 0
  func (d Duration) MarshalYAML() (any, error)          // "5s"
  func (d Duration) Std() time.Duration
  func (d Duration) String() string
  ```
- **Tests:**
  - `TestDurationUnmarshal` — table: `"5s"`→5s, `"1m30s"`→90s, `"0s"`→0, `0`→0, `"250ms"`→250ms;
    `5`→error containing `add a unit`, `"abc"`→error, `-1s`→accepted here (range is checked by Validate),
    `[]`→error.
  - `TestDurationRoundTrip` — marshal then unmarshal yields the same value.
- **Edge cases:** YAML `null` leaves the default unchanged; quoted `"0"` is treated like bare `0`.
- **Acceptance:** `ACCEPT`. **Done when:** no other config field uses plain `time.Duration`.

### T2.2 Config structs, defaults, loading and validation
- **Requirements:** FR-12, FR-19, NFR-02, NFR-04, NFR-07 (L-01, L-02, L-15)
- **Files:** `internal/config/config.go`, `internal/config/validate.go`, `internal/config/probe_target.go`,
  `internal/config/config_test.go`, `internal/config/validate_test.go`, `internal/config/probe_target_test.go`,
  `configs/hostpulse.example.yaml`
- **API:**
  ```go
  type Config struct {
      Listen           string    `yaml:"listen"`
      CacheTTL         Duration  `yaml:"cache_ttl"`
      CollectorTimeout Duration  `yaml:"collector_timeout"`
      Log              Log       `yaml:"log"`
      Host             Host      `yaml:"host"`
      Docker           Docker    `yaml:"docker"`
      Systemd          Systemd   `yaml:"systemd"`
      Probes           []Probe   `yaml:"probes"`
      Thresholds       Thresholds `yaml:"thresholds"`
  }
  type Log struct{ Level, Format string }
  type Host struct {
      Enabled bool; ProcPath, SysPath, RootfsPath string
      ExcludeInterfaces, FSTypes []string
      StatfsTimeout Duration `yaml:"statfs_timeout"`
  }
  type Docker struct{ Enabled bool; Socket string; Timeout Duration; Required bool }
  type Systemd struct{ Enabled bool; SystemctlPath string `yaml:"systemctl_path"`; Timeout Duration }
  type Probe struct {
      Name, Type, Target string
      Timeout            Duration
      ExpectedStatus     []int      `yaml:"expected_status"`
      InsecureSkipVerify bool       `yaml:"insecure_skip_verify"`
      BasicAuth          *BasicAuth `yaml:"basic_auth"`
      BearerTokenEnv     string     `yaml:"bearer_token_env"`
  }
  type BasicAuth struct{ Username string; PasswordEnv string `yaml:"password_env"` }
  type Threshold struct{ Warn, Crit float64 }
  type Thresholds struct {
      MemoryUsedPercent, DiskUsedPercent, LoadPerCPU Threshold // higher is worse
      TLSExpiryDays Threshold `yaml:"tls_expiry_days"`        // lower is worse
  }
  func Default() Config
  func Parse(data []byte) (Config, error)  // defaults, then strict decode (KnownFields), then Validate
  func Load(path string) (Config, error)    // reads file, wraps errors with the path
  func (c Config) Validate() error          // errors.Join of every problem, each prefixed with its key path
  func (p Probe) DisplayTarget() string     // redacted form for labels/JSON/messages
  func (l Log) SlogLevel() slog.Level
  ```
- **Defaults:** as in ARCHITECTURE §5. `FSTypes` default: `ext2 ext3 ext4 xfs btrfs vfat exfat ntfs ntfs3 f2fs zfs fuseblk`
  (no `nfs`, `nfs4`, `cifs`, `smb3`). `ExcludeInterfaces`: `lo veth* docker* br-*`. Probe `Timeout` 5s.
- **Validation rules** (each failure is one joined error naming the key, e.g. `probes[1].target: …`):
  - `listen` is `host:port` with port 1–65535 (`net.SplitHostPort` + `strconv.Atoi`).
  - `cache_ttl` ≥ 0; `collector_timeout`, `host.statfs_timeout`, `docker.timeout`, `systemd.timeout`,
    `probes[].timeout` > 0; `host.statfs_timeout` < `collector_timeout`.
  - `log.level` ∈ debug/info/warn/error; `log.format` ∈ text/json.
  - `host.exclude_interfaces` patterns are valid `path.Match` patterns.
  - Probe `name` non-empty, unique, matches `^[A-Za-z0-9_.-]+$`; `type` ∈ http/tcp.
  - http: `url.Parse` OK, scheme http/https, non-empty host, **no userinfo** (message:
    `credentials in the URL are not allowed; use basic_auth.password_env or bearer_token_env`).
    `expected_status` entries 100–599. `basic_auth` and `bearer_token_env` not both set; env var
    names match `^[A-Za-z_][A-Za-z0-9_]*$`.
  - tcp: `host:port`, host non-empty, port numeric 1–65535; `expected_status`, `basic_auth`,
    `bearer_token_env`, `insecure_skip_verify` must be unset.
  - Thresholds: non-negative; if both set, `warn ≤ crit` for higher-is-worse and `warn ≥ crit` for `tls_expiry_days`.
- **`DisplayTarget`:** http → `scheme://host[:port]/path` (no userinfo, query or fragment; empty path
  shown as `/`); tcp → `host:port` unchanged.
- **Tests:**
  - `TestDefaultValid` — `Default().Validate()` is nil.
  - `TestDefaultListenIsLoopback` — `Default().Listen == "127.0.0.1:9877"`.
  - `TestDefaultsExcludeNetworkFilesystems` — none of nfs/nfs4/cifs/smb3 in default `FSTypes` (L-01).
  - `TestParseEmptyUsesDefaults` — `Parse([]byte(""))` equals `Default()`.
  - `TestParseExampleConfig` — `configs/hostpulse.example.yaml` parses without error.
  - `TestParseRejectsUnknownKey` — `listn: x` → error mentions `listn`.
  - `TestParsePartialOverride` — setting only `docker.enabled: false` keeps every other default.
  - `TestValidateReportsAllProblems` — a config with 4 independent mistakes → `errors.Join` result whose
    message contains all 4 key paths.
  - `TestValidateListen` — table: `127.0.0.1:9877` ok, `:9877` ok, `[::1]:9877` ok, `localhost` error,
    `x:0` error, `x:70000` error.
  - `TestValidateRejectsUserinfoInTarget` — `https://u:p@h/` → error; the message does not echo the
    credentials (assert it does not contain `u:p`) (L-02).
  - `TestValidateTCPTarget` — table: `db:5432` ok, `[::1]:22` ok, `localhost:abc` error, `h:0` error,
    `h:65536` error, `:22` error (L-15).
  - `TestValidateProbeNames` — empty, duplicate and `bad name` rejected.
  - `TestValidateAuthExclusive` — both `basic_auth` and `bearer_token_env` → error.
  - `TestValidateThresholdOrder` — `warn 95, crit 85` on memory → error; `tls_expiry_days warn 7 crit 14` → error.
  - `TestDisplayTargetStripsQueryAndFragment` — `https://h:8443/p?token=x#f` → `https://h:8443/p`;
    `http://h` → `http://h/`.
  - `TestLoadMissingFile` — error wraps `fs.ErrNotExist` and contains the path.
- **Edge cases:** IPv6 literals; empty `probes` list; YAML with tabs (yaml.v3 error surfaced verbatim);
  UTF-8 BOM at file start (strip it).
- **Acceptance:** `ACCEPT`. **Done when:** the example config documents every key with its default.

### T2.3 Data model and collector interface
- **Requirements:** FR-04, FR-05, FR-06, FR-08, FR-09
- **Files:** `internal/model/model.go`, `internal/model/model_test.go`, `internal/collector/collector.go`
- **API:** as ARCHITECTURE §4.1 and §4.4. Structs: `Snapshot`, `CollectorStatus`, `Host`, `CPU`, `Load`,
  `Memory`, `Filesystem` (adds `Stuck bool \`json:"stuck,omitempty"\`` and `Error string`), `NetInterface`,
  `Temperature`, `Docker`, `Container`, `Systemd`, `Probe` (adds `TLSVerified bool \`json:"tls_verified"\``;
  `TLSNotAfter` = earliest expiry in the chain, unix seconds, 0 if none). Plus:
  ```go
  // MergeSections copies every non-nil section of src into dst.
  func MergeSections(dst, src *Snapshot)
  ```
- **Tests:**
  - `TestMergeSectionsCopiesOnlyNonNil` — src with only `Docker` set leaves dst.Host unchanged.
  - `TestSnapshotJSONFieldNames` — marshal a populated snapshot; assert keys `timestamp`, `hostname`,
    `host`, `docker`, `systemd`, `probes`, `collectors`, `tls_not_after`, `tls_verified`, `restart_count` exist.
  - `TestSnapshotJSONOmitsDisabledSections` — nil sections are absent from JSON.
- **Acceptance:** `ACCEPT`. **Done when:** `internal/model` imports only the standard library.

---

## Milestone M3 — Host collector

### T3.1 `/proc` parsers
- **Requirements:** FR-05, NFR-03
- **Files:** `internal/collector/host/parse.go`, `internal/collector/host/parse_test.go`,
  `internal/collector/host/testdata/proc/{stat,loadavg,uptime,meminfo,net/dev}`
- **API (unexported, pure functions on `[]byte`):**
  ```go
  type cpuSample struct{ times map[string]float64; total, idle float64; count int }
  func parseStat(data []byte) (cpuSample, error)        // "cpu " line, USER_HZ=100; count = number of cpuN lines
  func parseLoad(data []byte) (model.Load, error)
  func parseUptime(data []byte) (float64, error)
  func parseMeminfo(data []byte) (model.Memory, error)  // kB → bytes; Used = Total - Available
  func parseNetDev(data []byte, exclude []string) ([]model.NetInterface, error)
  func cpuUsagePercent(prev, cur cpuSample) float64     // non-idle delta / total delta * 100, clamp 0..100
  ```
- **Tests:**
  - `TestParseStat` — fixture: modes user, nice, system, idle, iowait, irq, softirq, steal present in
    seconds; `count` equals number of `cpuN` lines.
  - `TestParseStatMissingCPULine` — error.
  - `TestParseLoad`, `TestParseLoadMalformed`.
  - `TestParseUptime`.
  - `TestParseMeminfo` — bytes = kB×1024; `UsedPercent` rounded to 2 decimals.
  - `TestParseMeminfoNoMemAvailable` — old kernels: falls back to `MemFree+Buffers+Cached`.
  - `TestParseNetDev` — excludes `lo` and `veth*`; counters parsed; interface names with dots/dashes.
  - `TestCPUUsagePercent` — table including counter reset (cur < prev → 0) and zero delta → 0.
- **Edge cases:** trailing whitespace, missing fields, extra unknown fields (ignore), huge counters (uint64).
- **Acceptance:** `ACCEPT`.

### T3.2 Mounts and thermal zones
- **Requirements:** FR-05
- **Files:** `internal/collector/host/mounts.go`, `internal/collector/host/thermal.go`, tests and
  `testdata/proc/mounts`, `testdata/sys/class/thermal/thermal_zone{0,1}/{temp,type}`
- **API:**
  ```go
  type mount struct{ device, mountpoint, fstype string }
  func parseMounts(data []byte, allowed []string) []mount // dedupe by mountpoint (last wins), skip non-allowed types
  func unescapeMount(s string) string                     // octal escapes \040 \011 \012 \134
  func readThermal(sysPath string) []model.Temperature     // missing dir → nil, no error
  ```
- **Tests:**
  - `TestParseMountsFiltersTypes`, `TestParseMountsDedupesMountpoint`,
  - `TestUnescapeMount` — table: `/mnt/my\040disk` → `/mnt/my disk`; invalid escape left as-is.
  - `TestParseMountsKeepsInvalidUTF8` — a mountpoint with byte `\377` is returned unchanged (sanitising is the exporter's job).
  - `TestReadThermal` — millidegrees → °C; zone without `type` gets `""`; unreadable `temp` skipped.
  - `TestReadThermalMissingDir` — returns nil.
- **Acceptance:** `ACCEPT`.

### T3.3 statfs with timeout, stuck mounts, and the host `Collector`
- **Requirements:** FR-05, NFR-04 (L-01, L-13)
- **Files:** `internal/collector/host/statfs.go`, `internal/collector/host/statfs_linux.go`,
  `internal/collector/host/host.go`, `internal/collector/host/statfs_test.go`, `internal/collector/host/host_test.go`
- **API:**
  ```go
  type FSStats struct{ Size, Free, Avail uint64 }
  type StatfsFunc func(path string) (FSStats, error)
  func statfsFromRaw(st syscall.Statfs_t) FSStats // uses Frsize (fallback Bsize when Frsize==0)
  type stuckSet struct{ mu sync.Mutex; m map[string]struct{} }
  // statfsTimeout runs fn in a goroutine. If it does not return within timeout or ctx ends, the
  // mountpoint is added to stuck and ErrStuck is returned; the goroutine removes it when fn returns.
  func statfsTimeout(ctx context.Context, fn StatfsFunc, path string, timeout time.Duration, stuck *stuckSet) (FSStats, error)
  var ErrStuck = errors.New("statfs did not return in time")

  type Collector struct { /* cfg, statfs StatfsFunc, stuck *stuckSet, prev cpuSample, now func() time.Time */ }
  func New(cfg config.Host) *Collector
  func (c *Collector) Name() string // "host"
  func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error
  ```
- **Behaviour:** `Collect` reads files under `ProcPath`/`SysPath`; filesystem paths are prefixed with
  `RootfsPath` for statfs but reported without it. A mountpoint already in `stuck` is reported with
  `Stuck:true` and **statfs is not called**. Per-mount errors go on the `Filesystem` item; the collector
  fails only if `/proc/stat` or `/proc/meminfo` cannot be read. First call samples CPU twice 200 ms apart
  (honouring ctx); later calls diff against the previous sample. `Collect` checks `ctx.Err()` between steps.
- **Tests:**
  - `TestStatfsUsesFragmentSize` — `Statfs_t{Bsize:4096, Frsize:1024, Blocks:100, Bfree:50, Bavail:40}` →
    `Size=102400, Free=51200, Avail=40960` (L-13).
  - `TestFilesystemsStatfsHangReturnsWithinTimeout` — injected statfs blocks on a channel; timeout 100 ms;
    `Collect` returns within 600 ms; the filesystem has `Stuck:true` (L-01).
  - `TestFilesystemsSkipsMountStillStuck` — second `Collect` while blocked: statfs call counter stays 1.
  - `TestFilesystemsRecoverAfterUnstuck` — release the channel; next `Collect` calls statfs again and reports sizes.
  - `TestCollectFixture` — full `Collect` against `testdata` with a fake statfs; all host fields populated.
  - `TestCollectHonoursCancelledContext` — already-cancelled ctx → returns `context.Canceled` quickly.
  - `TestCollectRealProc` — skipped unless `/proc/stat` exists; sanity: `CPU.Count ≥ 1`, `Memory.TotalBytes > 0`.
  - `TestUsedPercentMatchesDf` — `used/(used+avail)` with size 100, free 30, avail 20 → 77.78.
- **Edge cases:** size 0 filesystems (skip, no division by zero); mountpoints with spaces; `RootfsPath` with
  trailing slash; at most one outstanding goroutine per stuck mount.
- **Acceptance:** `ACCEPT`; `go test -race -count=20 ./internal/collector/host/` stable.
- **Done when:** no direct `syscall.Statfs` call exists outside `statfs_linux.go`.

---

## Milestone M4 — Docker collector

### T4.1 Engine API client
- **Requirements:** FR-06, FR-07, NFR-02
- **Files:** `internal/collector/docker/client.go`, `internal/collector/docker/client_test.go`,
  `internal/collector/docker/fakedaemon_test.go` (test helper: `httptest` server on a unix socket in `t.TempDir()`)
- **API:**
  ```go
  type client struct{ http *http.Client; base string }
  func newClient(socket string, timeout time.Duration) *client // DialContext to unix socket, keep-alives on, timeout per request
  func (c *client) get(ctx context.Context, pathAndQuery string, out any) error // GET only; non-2xx → *apiError{Status, Message}
  ```
- **Tests:**
  - `TestClientGetDecodesJSON`.
  - `TestClientNon2xxReturnsAPIError` — 500 with `{"message":"boom"}` → error contains `500` and `boom`.
  - `TestClientOnlySendsGET` — the fake daemon records methods; after a full collect only `GET` seen.
  - `TestClientSocketMissing` — error wraps a dial error (`errors.As` `*net.OpError`).
  - `TestClientHonoursTimeout` — handler sleeps 2 s, timeout 100 ms → error within 500 ms.
- **Edge cases:** response bodies always closed (bodyclose lint); response size capped at 10 MiB
  (`io.LimitReader`).
- **Acceptance:** `ACCEPT`.

### T4.2 Docker `Collector`
- **Requirements:** FR-06, FR-07
- **Files:** `internal/collector/docker/docker.go`, `internal/collector/docker/docker_test.go`
- **API:** `func New(cfg config.Docker) *Collector`; `Name() == "docker"`; `Collect` sets `s.Docker`.
  Calls `GET /containers/json?all=1`, then per container (max 8 concurrent) `GET /containers/{id}/json`
  and, for running containers only, `GET /containers/{id}/stats?stream=false&one-shot=true`.
  ```go
  func cpuSecondsTotal(st statsResp) float64 // total_usage ns → s
  func cpuPercent(st statsResp) float64      // (cpu delta / system delta) * online CPUs * 100
  func workingSet(st statsResp) uint64       // usage - inactive_file (cgroup v2) or - total_inactive_file (v1), floor 0
  ```
- **Behaviour:** daemon unreachable → `s.Docker = &model.Docker{Available:false, Error: …}` and **nil** error
  (FR-07). A failed inspect/stats for one container → `Container.StatsError`, others unaffected. Name has
  the leading `/` trimmed; image as reported.
- **Tests:**
  - `TestCollectUnavailableDaemon` — no socket → `Available=false`, `Collect` returns nil.
  - `TestCollectContainers` — fake daemon with running, exited(code 3), restarting, unhealthy and OOM-killed
    containers → fields mapped correctly; stats fetched only for running ones.
  - `TestCollectStatsErrorIsPerContainer` — stats 500 for one container; others have stats.
  - `TestWorkingSetCgroupV1AndV2`, `TestWorkingSetFloorsAtZero`.
  - `TestCPUPercent` — table, including zero system delta → 0.
  - `TestCollectConcurrencyBounded` — 20 containers, fake daemon counts concurrent stats requests ≤ 8.
- **Edge cases:** container with no names; huge container lists; context cancelled mid-collect returns ctx error.
- **Acceptance:** `ACCEPT`.

---

## Milestone M5 — systemd collector

### T5.1 systemd `Collector`
- **Requirements:** FR-08
- **Files:** `internal/collector/systemd/systemd.go`, `internal/collector/systemd/systemd_test.go`
- **API:** `func New(cfg config.Systemd) *Collector`; `Name()=="systemd"`;
  `func parseFailed(out []byte) []string`. Runs
  `systemctl list-units --state=failed --plain --no-legend --no-pager` via `exec.CommandContext` with
  `cfg.Timeout`. A `runner func(ctx, name string, args ...string) ([]byte, error)` field is injectable for tests.
- **Behaviour:** command missing or non-zero exit → `Available:false`, `Error` set, nil returned.
- **Tests:**
  - `TestParseFailed` — two units → names in order; blank lines ignored; leading `●` marker stripped.
  - `TestParseFailedEmpty` — `[]string{}` (not nil) so JSON shows `[]`.
  - `TestCollectRunnerError` — runner returns error → `Available=false`.
  - `TestCollectTimeout` — runner blocks until ctx done → returns within timeout + 200 ms, `Available=false`.
- **Acceptance:** `ACCEPT`.

---

## Milestone M6 — Probes

### T6.1 HTTP and TCP probes with credentials from the environment
- **Requirements:** FR-09, FR-19, NFR-07 (L-02)
- **Files:** `internal/collector/probe/probe.go`, `internal/collector/probe/probe_test.go`
- **API:**
  ```go
  type Collector struct{ probes []config.Probe; getenv func(string) (string, bool) }
  func New(probes []config.Probe) *Collector // getenv = os.LookupEnv
  func (c *Collector) Name() string          // "probes"
  func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error // all probes concurrently
  func Run(ctx context.Context, p config.Probe, getenv func(string) (string, bool)) model.Probe
  ```
- **Behaviour:** each probe has its own timeout. `model.Probe.Target = p.DisplayTarget()`. HTTP: GET,
  no redirects followed beyond 5, keep-alives disabled, `User-Agent: hostpulse/<version>`; success =
  status in `expected_status` (default any 2xx). Basic auth / bearer token read from env at run time.
  Missing env var → `Success:false`, `Error: "environment variable NAME is not set"`. Error strings are
  passed through a redactor that removes any credential value and the URL query. TCP: dial and close.
  The collector itself returns nil even when probes fail (probe failure ≠ collector failure).
- **Tests:**
  - `TestHTTPProbeSuccess`, `TestHTTPProbeUnexpectedStatus`, `TestHTTPProbeExpectedStatusList`.
  - `TestHTTPProbeTimeout` — handler sleeps beyond timeout → `Success=false` within timeout + 200 ms.
  - `TestTCPProbeSuccess`, `TestTCPProbeRefused`.
  - `TestProbeBasicAuthFromEnv` — server checks `Authorization`; env provided via fake getenv.
  - `TestProbeBearerTokenFromEnv`.
  - `TestProbeMissingEnvFailsWithoutValue` — error names the variable, never a value.
  - `TestProbeResultNeverContainsSecret` — server returns 401 with the password echoed in the body; the
    password does not appear in `Target` or `Error`.
  - `TestProbeTargetIsDisplayTarget` — target with `?token=x` → result Target has no `token`.
  - `TestCollectRunsProbesConcurrently` — 5 probes each sleeping 200 ms finish in < 600 ms.
- **Acceptance:** `ACCEPT`.

### T6.2 TLS expiry: earliest in chain, reported even on handshake failure
- **Requirements:** FR-09, FR-20 (L-10)
- **Files:** `internal/collector/probe/tls.go`, `internal/collector/probe/tls_test.go`
- **API:**
  ```go
  func earliestExpiry(chains [][]*x509.Certificate, peers []*x509.Certificate) time.Time // min NotAfter; verified chains first, else peers
  // fetchCertsInsecure dials host:port with InsecureSkipVerify only to read the certificates.
  func fetchCertsInsecure(ctx context.Context, addr, serverName string) ([]*x509.Certificate, error)
  ```
- **Behaviour:** on a successful HTTPS request, `TLSNotAfter = earliestExpiry(VerifiedChains, PeerCertificates)`,
  `TLSVerified = !InsecureSkipVerify`. On a TLS verification error, call `fetchCertsInsecure` (same timeout
  budget) to fill `TLSNotAfter`, set `TLSVerified=false`, keep `Success=false`. The insecure fetch never
  changes `Success`.
- **Tests** (certificates generated in-test with `crypto/x509`, no files):
  - `TestTLSExpiryEarliestInChain` — leaf expires in 90 days, intermediate in 10 → reports 10 days.
  - `TestTLSExpiryReportedWhenCertExpired` — expired leaf → `Success=false`, `TLSNotAfter` in the past, non-zero.
  - `TestTLSExpiryReportedWhenUntrusted` — self-signed (not in pool) → expiry present, `TLSVerified=false`.
  - `TestTLSExpiryZeroForPlainHTTP`.
  - `TestInsecureSkipVerifyMarksUnverified` — `insecure_skip_verify: true` → `Success=true`, `TLSVerified=false`.
- **Acceptance:** `ACCEPT`.

---

## Milestone M7 — Gatherer

### T7.1 Gatherer with timeouts, merge and single-flight cache
- **Requirements:** NFR-04, NFR-05, FR-07 (L-01)
- **Files:** `internal/gather/gather.go`, `internal/gather/gather_test.go`
- **API:** ARCHITECTURE §4.2.
- **Behaviour:** see ARCHITECTURE §3 step 2. Implementation hints: an in-flight `*call` struct with a
  `done chan struct{}` and result; per-collector `running atomic.Bool` to skip collectors whose previous
  run has not returned; each collector gets a fresh `&model.Snapshot{}` and its section is merged with
  `model.MergeSections` only if it finished in time. Panics inside a collector are recovered and reported
  as `Success:false, Error:"panic: …"`.
- **Tests:**
  - `TestSnapshotMergesSections` — two fake collectors writing different sections → both present; `Collectors` has 2 entries in configured order.
  - `TestSnapshotCollectorErrorIsolated` — one returns an error → other still succeeds.
  - `TestSnapshotReturnsWhenCollectorBlocks` — collector ignores ctx; timeout 100 ms → returns within 400 ms; status `timed out`.
  - `TestSnapshotSkipsStillRunningCollector` — second gather while the first blocked collector is still running → that collector is not invoked again; status `previous run still in progress`.
  - `TestSnapshotHonoursCallerContext` — caller ctx 100 ms, collector timeout 5 s → returns `context.DeadlineExceeded` within 300 ms.
  - `TestSnapshotCached` — TTL 1 h with fake clock → collector invoked once for 3 calls; advancing the clock past TTL → invoked again.
  - `TestSnapshotTTLZeroDisablesCache`.
  - `TestSnapshotSingleFlight` — 10 concurrent callers → collector invoked once.
  - `TestSnapshotRecoversPanic`.
  - `TestSnapshotNoGoroutineLeak` — after 50 cancelled calls and the blocked collector released, `runtime.NumGoroutine` returns to baseline ±2.
- **Edge cases:** zero collectors → snapshot with empty `Collectors` slice (not nil); late writes from a
  timed-out collector never touch the returned snapshot (verified under `-race`).
- **Acceptance:** `ACCEPT`; `go test -race -count=50 ./internal/gather/` stable.

---

## Milestone M8 — Prometheus exporter

### T8.1 Metric descriptors, names and lint
- **Requirements:** FR-02, NFR-08 (L-06)
- **Files:** `internal/metrics/names.go`, `internal/metrics/names_test.go`
- **API:**
  ```go
  const Namespace = "hostpulse"
  var Names []string // every metric name in ARCHITECTURE §4.5, fully qualified, sorted
  ```
  plus unexported `*prometheus.Desc` values for each metric in §4.5.
- **Tests:**
  - `TestNamesMatchDescs` — every desc's fqName is in `Names` and vice versa.
  - `TestNoReservedSuffixOnGauges` — no gauge ends in `_count`, `_sum`, `_bucket`, `_total`; every counter ends in `_total`.
  - `TestNamesSorted`.
- **Acceptance:** `ACCEPT`.

### T8.2 Snapshot collector, label sanitising
- **Requirements:** FR-02, NFR-07, NFR-08 (L-02, L-05, L-06)
- **Files:** `internal/metrics/metrics.go`, `internal/metrics/sanitize.go`, `internal/metrics/metrics_test.go`, `internal/metrics/sanitize_test.go`
- **API:**
  ```go
  func SanitizeLabel(v string) string // strings.ToValidUTF8(v, "�")
  type SnapshotCollector struct{ S *model.Snapshot; Build buildinfo.Info; Log *slog.Logger }
  func (c SnapshotCollector) Describe(ch chan<- *prometheus.Desc) // DescribeByCollect
  func (c SnapshotCollector) Collect(ch chan<- prometheus.Metric)  // NewConstMetric; on error log + skip
  func NewRegistry(s *model.Snapshot, b buildinfo.Info, log *slog.Logger) *prometheus.Registry // + Go & process collectors
  ```
- **Behaviour:** nil `S` → only `build_info` and `snapshot_success 0`. Docker state as a state-set (one
  series per known state, value 1 for the current). Probe `target` label = `model.Probe.Target` (already
  the display target). Stuck filesystems export `filesystem_stuck 1` and no size series.
- **Tests:**
  - `TestMetricsLintClean` — `testutil.CollectAndLint` on a fully populated snapshot returns zero problems (L-06).
  - `TestEmitInvalidUTF8MountpointDoesNotPanic` — mountpoint `"/mnt/\xff"` → no panic; label is valid UTF-8 (L-05).
  - `TestSanitizeLabel` — table: ASCII unchanged, valid UTF-8 unchanged, `\xff` replaced.
  - `TestMetricsFullSnapshot` — `testutil.CollectAndCompare` against a golden exposition in `testdata/full.prom`.
  - `TestMetricsNilSnapshot` — only build info and `snapshot_success 0`.
  - `TestMetricsDockerUnavailable` — `docker_up 0`, no container series.
  - `TestMetricsContainerStateSet` — exactly one state series has value 1.
  - `TestMetricsProbeLabelUsesDisplayTarget` — no `p@` and no `token=` in any label (L-02).
  - `TestMetricsStuckFilesystem`.
  - `TestMetricsCounterTypes` — `cpu_seconds_total`, network `_total` and container CPU are counters.
- **Acceptance:** `ACCEPT`. **Done when:** no `MustNewConstMetric` in the package (`grep` in the test).

---

## Milestone M9 — HTTP server

### T9.1 Routes, timeouts and graceful shutdown
- **Requirements:** FR-01..FR-04, FR-14, NFR-02, NFR-05 (L-02, L-05, L-14)
- **Files:** `internal/server/server.go`, `internal/server/server_test.go`
- **API:**
  ```go
  type Snapshotter interface{ Snapshot(ctx context.Context) (*model.Snapshot, error) }
  func Handler(g Snapshotter, b buildinfo.Info, log *slog.Logger) http.Handler
  func NewHTTPServer(h http.Handler) *http.Server // timeouts per ARCHITECTURE §4.3
  func Serve(ctx context.Context, ln net.Listener, h http.Handler, grace time.Duration, log *slog.Logger) error
  func Run(ctx context.Context, addr string, h http.Handler, grace time.Duration, log *slog.Logger) error
  ```
- **Behaviour:** routes per ARCHITECTURE §4.3 using `http.ServeMux` method patterns (`GET /metrics`).
  `/metrics` → `g.Snapshot(r.Context())` → `metrics.NewRegistry` → `promhttp.HandlerFor(reg,
  promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError, ErrorLog: …})`. Logs `listening addr=…` once bound.
- **Tests:**
  - `TestHealthz` — 200 `ok\n`.
  - `TestMetricsEndpoint` — 200, contains `hostpulse_build_info` and `hostpulse_cpus`.
  - `TestMetricsEndpointSurvivesBadLabel` — snapshot with `\xff` mountpoint → 200 and `hostpulse_load1` present (L-05).
  - `TestMetricsHandlerUsesRequestContext` — cancelled request ctx reaches the fake Snapshotter (L-14).
  - `TestSnapshotEndpointJSON` — 200, `Content-Type: application/json`, decodes into `model.Snapshot`.
  - `TestSnapshotEndpointUnavailable` — Snapshotter error → 503 JSON `{"error":…}`.
  - `TestSnapshotJSONHasNoSecret` — probe with display target; body has no `token=` (L-02).
  - `TestMethodNotAllowed` — `POST /metrics` → 405 with `Allow` header.
  - `TestNotFound`.
  - `TestServerTimeoutsSet` — `NewHTTPServer` sets all four timeouts and `MaxHeaderBytes`.
  - `TestServeGracefulShutdown` — in-flight slow request completes after ctx cancel; `Serve` returns nil.
- **Acceptance:** `ACCEPT`.

---

## Milestone M10 — Check and CLI

### T10.1 `check` evaluation and reports
- **Requirements:** FR-10, FR-11, FR-20, NFR-07 (L-02, L-10)
- **Files:** `internal/check/check.go`, `internal/check/check_test.go`
- **API:**
  ```go
  type Status int // OK=0, Warning=1, Critical=2, Unknown=3; MarshalText → "OK","WARN","CRIT","UNKNOWN"
  type Result struct{ Name string; Status Status; Message string }
  type Report struct{ Status Status; Results []Result }
  func Evaluate(s *model.Snapshot, cfg config.Config, now time.Time) Report
  func (r Report) WriteText(w io.Writer) error
  func (r Report) WriteJSON(w io.Writer) error
  ```
- **Rules:** failed collector → WARN; memory/disk/load thresholds (higher is worse); stuck filesystem →
  CRIT; Docker unavailable → CRIT if `required` else OK; container restarting → CRIT, unhealthy → CRIT,
  OOM-killed and not running → WARN, exited non-zero → WARN, dead → WARN; systemd unavailable → WARN,
  failed units → CRIT; probe down → CRIT; TLS expiry days `(TLSNotAfter - now)/24h` against
  `tls_expiry_days` (lower is worse; already expired → CRIT). Messages use `p.Target` (display target).
- **Tests:**
  - `TestEvaluateAllOK`.
  - `TestThresholdLevels` — table for higher-is-worse incl. `0` disabling a level and boundary equality.
  - `TestCheckTLSExpiryThresholds` — table: 30 days OK, 10 WARN, 3 CRIT, expired CRIT, `0` (no TLS) no result.
  - `TestContainerRules` — one case per rule above.
  - `TestDockerRequired`.
  - `TestStuckFilesystemCritical`.
  - `TestOverallStatusIsWorst`.
  - `TestCheckProbeMessageHasNoSecret`.
  - `TestWriteTextFormat` — golden output lines `[OK  ] memory: …` and summary line.
  - `TestWriteJSON` — statuses rendered as strings; valid JSON.
- **Acceptance:** `ACCEPT`.

### T10.2 `cmd/hostpulse`
- **Requirements:** FR-01, FR-10..FR-14, FR-21 (L-01, L-12)
- **Files:** `cmd/hostpulse/main.go`, `cmd/hostpulse/main_test.go`
- **API:**
  ```go
  func main() // signal.NotifyContext(SIGINT, SIGTERM); os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, deps{}))
  func run(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) int
  type deps struct{ newGatherer func(config.Config, *slog.Logger) snapshotter } // test seam; zero value = real
  func usage(w io.Writer) // generated from each subcommand's FlagSet (name, args, flag list with defaults)
  ```
- **Behaviour:** subcommands per ARCHITECTURE §4.6; `-config` optional for serve/check, required for
  validate; `-listen` overrides config; `check -timeout` default 30 s: `Snapshot` is called with a
  context that has that deadline, and on `DeadlineExceeded` prints `UNKNOWN: timed out after 30s` and
  exits 3. Logger built from config (`slog` text/json, level), written to stderr.
- **Tests:**
  - `TestNoArgsPrintsUsageExit3`, `TestHelpExit0`, `TestUnknownCommandExit3`.
  - `TestUsageListsEveryFlag` — for each FlagSet, every flag name appears in `usage` output (L-12).
  - `TestVersion` — output contains version, commit and Go version.
  - `TestValidateRequiresConfig` — no `-config` → exit 3 with message.
  - `TestValidateGoodAndBadConfig` — exit 0 / exit 3 listing every problem.
  - `TestCheckExitCodes` — fake gatherer returning OK/WARN/CRIT snapshots → 0/1/2.
  - `TestCheckJSON` — `-json` output parses; `status` field present.
  - `TestCheckTimeoutExitsUnknown` — fake gatherer blocks; `-timeout 200ms` → exit 3 within 1 s (L-01).
  - `TestServeStopsOnContextCancel` — `serve -listen 127.0.0.1:0`; cancel ctx → returns 0 within 11 s.
- **Acceptance:** `ACCEPT`; `make build && ./bin/hostpulse version && ./bin/hostpulse check -config configs/hostpulse.example.yaml; test $? -le 3`.
- **Done when:** README "Usage" examples match the real flags.

---

## Milestone M11 — Packaging and deployment

### T11.1 Dockerfile
- **Requirements:** FR-15, NFR-01, NFR-02 (L-03)
- **Files:** `Dockerfile`, `.dockerignore`, `internal/repocheck/repocheck_test.go` (test-only package), CI job addition
- **Behaviour:** `golang:1.27` build stage (`CGO_ENABLED=0`, `-trimpath`, ldflags), final stage
  `gcr.io/distroless/static-debian12:nonroot`, `USER nonroot:nonroot`, `ENTRYPOINT ["/usr/local/bin/hostpulse"]`,
  `CMD ["serve"]` (loopback default). A comment explains `-listen 0.0.0.0:9877` together with
  `-p 127.0.0.1:9877:9877`. CI job `docker`: build, run `version`, run `serve` for 2 s and grep the log for
  `addr=127.0.0.1:9877`.
- **Tests:** `TestDockerfileDefaultIsLoopback` — parses `../../Dockerfile`; the `CMD` line does not contain `0.0.0.0`; `USER` is non-root.
- **Acceptance:** `ACCEPT`; `docker build -t hostpulse:dev . && docker run --rm hostpulse:dev version`.

### T11.2 Compose stack, Prometheus and Grafana
- **Requirements:** FR-16 (L-06, L-16)
- **Files:** `docker-compose.yml`, `deploy/hostpulse.compose.yaml`, `deploy/prometheus.yml`,
  `deploy/grafana/provisioning/datasources/prometheus.yml`,
  `deploy/grafana/provisioning/dashboards/hostpulse.yml`, `deploy/grafana/dashboards/hostpulse.json`,
  additions to `internal/repocheck/repocheck_test.go`
- **Behaviour:** all services on host network bound to `127.0.0.1`; hostpulse hardened (`read_only`,
  `cap_drop: [ALL]`, `no-new-privileges`, socket and `/:/host:ro,rslave` mounts, `group_add` docker GID);
  Grafana `GF_SECURITY_ADMIN_PASSWORD: ${GRAFANA_ADMIN_PASSWORD:?set GRAFANA_ADMIN_PASSWORD}`;
  pinned image tags (no `latest`). Dashboard panels: CPU, memory, load, filesystems (incl. stuck),
  network, temperatures, containers (state, restarts, CPU, memory), probes (success, latency, TLS days left).
- **Tests:**
  - `TestDashboardUsesKnownMetrics` — every `hostpulse_*` identifier in every `expr` of the dashboard is in `metrics.Names` (L-06).
  - `TestComposeRequiresGrafanaPassword` — compose file contains `GRAFANA_ADMIN_PASSWORD:?` and not `:-admin` (L-16).
  - `TestComposeNoLatestTags`.
- **Acceptance:** `ACCEPT`; `GRAFANA_ADMIN_PASSWORD=x docker compose config -q` succeeds and fails without it.

---

## Milestone M12 — Release and documentation

### T12.1 goreleaser config
- **Requirements:** FR-18, NFR-01, NFR-11 (L-08, L-09)
- **Files:** `.goreleaser.yaml`
- **Behaviour:** `version: 2`; build `./cmd/hostpulse`, `CGO_ENABLED=0`, linux amd64/arm64, `-trimpath`,
  ldflags set `buildinfo.Version`/`Commit`; `tar.gz` archives including `LICENSE`, `README.md`,
  `configs/hostpulse.example.yaml`; `checksums.txt`; changelog from commits. **No** `dockers`, `kos`,
  `brews`, `nfpms` publishing, `signs` optional. `before.hooks`: `go mod tidy -diff` (fail if untidy) — do
  not run tests here (CI does).
- **Tests:** none in Go.
- **Acceptance:** `goreleaser check` and `goreleaser release --snapshot --clean` succeed with
  `GOTOOLCHAIN=local` on Go 1.27.0.
- **Done when:** the CI workflow runs `goreleaser release --snapshot --clean` on pull requests that change
  `.goreleaser.yaml`, `go.mod` or `cmd/` (L-09).

### T12.2 Release workflow
- **Requirements:** FR-18
- **Files:** `.github/workflows/release.yml`
- **Behaviour:** `on: push: tags: ['v*']`; `permissions: contents: write`; checkout with `fetch-depth: 0`;
  setup-go from `go.mod`; run `go test -race ./...`; `goreleaser/goreleaser-action` (pinned major) with
  `args: release --clean`; `GITHUB_TOKEN` only. No registry login steps.
- **Acceptance:** `actionlint` clean. Verified by pushing tag `v0.1.0` (owner action, after T12.3).

### T12.3 README, CHANGELOG and docs checks
- **Requirements:** NFR-09, NFR-10 (L-04, L-07, L-11)
- **Files:** `README.md` (update), `CHANGELOG.md`, `internal/repocheck/repocheck_test.go` (additions)
- **Behaviour:** README status line becomes `Status: v0.1.0` only when every box below is ticked; features
  lose the "planned" marker only when implemented and tested; adds a metrics table generated from (and
  tested against) `metrics.Names`, a "Security" section (loopback, Docker socket is root-equivalent,
  credentials via env), a "Verification" section listing what was actually run. `cache_ttl: 0` documented
  correctly. CHANGELOG in Keep a Changelog format.
- **Tests:**
  - `TestDocsLinksResolve` — every relative Markdown link in `*.md` and `docs/**/*.md` points at an existing file.
  - `TestReadmeMetricsMatchNames` — set of `hostpulse_*` names in README equals `metrics.Names`.
  - `TestNoHomePathsInRepo` — walks tracked text files; none matches `/(home|Users)/[a-z]+/`.
- **Acceptance:** `ACCEPT`; `make build && ./bin/hostpulse help`.
- **Done when:** owner tags `v0.1.0`; the release job attaches two archives and `checksums.txt`.

---

## Progress checklist

Tick a box in the same commit that completes the task.

- [x] T1.1 Build tooling, lint config and build info
- [x] T1.2 Full CI workflow
- [x] T2.1 `config.Duration`
- [x] T2.2 Config structs, defaults, loading and validation
- [x] T2.3 Data model and collector interface
- [x] T3.1 `/proc` parsers
- [x] T3.2 Mounts and thermal zones
- [x] T3.3 statfs with timeout, stuck mounts, host collector
- [x] T4.1 Engine API client
- [ ] T4.2 Docker collector
- [ ] T5.1 systemd collector
- [ ] T6.1 HTTP and TCP probes with credentials from env
- [ ] T6.2 TLS expiry
- [ ] T7.1 Gatherer
- [ ] T8.1 Metric descriptors, names and lint
- [ ] T8.2 Snapshot collector, label sanitising
- [ ] T9.1 HTTP server
- [ ] T10.1 `check` evaluation and reports
- [ ] T10.2 `cmd/hostpulse`
- [ ] T11.1 Dockerfile
- [ ] T11.2 Compose stack, Prometheus and Grafana
- [ ] T12.1 goreleaser config
- [ ] T12.2 Release workflow
- [ ] T12.3 README, CHANGELOG and docs checks

## Requirement coverage

| Requirement | Tasks |
|---|---|
| FR-01..FR-04, FR-14 | T9.1, T10.2 |
| FR-05 | T3.1, T3.2, T3.3 |
| FR-06, FR-07 | T4.1, T4.2, T7.1 |
| FR-08 | T5.1 |
| FR-09 | T6.1, T6.2 |
| FR-10, FR-11 | T10.1, T10.2 |
| FR-12 | T2.1, T2.2 |
| FR-13 | T2.2, T10.2 |
| FR-15 | T11.1 |
| FR-16 | T11.2 |
| FR-17 | T1.1, T1.2 |
| FR-18 | T12.1, T12.2 |
| FR-19 | T2.2, T6.1 |
| FR-20 | T6.2, T10.1 |
| FR-21 | T1.1, T10.2 |
| NFR-01, NFR-11 | T1.1, T11.1, T12.1 |
| NFR-02 | T2.2, T4.1, T11.1 |
| NFR-03 | all tasks |
| NFR-04, NFR-05 | T3.3, T7.1, T9.1 |
| NFR-06 | all tasks (dependency rule) |
| NFR-07 | T2.2, T6.1, T8.2, T9.1, T10.1 |
| NFR-08 | T8.1, T8.2, T9.1 |
| NFR-09, NFR-10 | T1.2, T12.3 |

## Plan change requests

If a contract in this plan is wrong or cannot be implemented, add an entry here (task ID, problem,
proposed change) and wait for it to be accepted before deviating from the plan.

_None yet._
