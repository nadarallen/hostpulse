# AGENTS.md — instructions for coding agents and contributors

hostpulse is a Go project: a single static binary that monitors a Linux host and its Docker
containers, exposes Prometheus metrics and provides a `check` CLI. Module path:
`github.com/nadarallen/hostpulse`.

## Before you write code

1. Read, in this order:
   - `docs/plans/IMPLEMENTATION_PLAN.md` — the ordered milestones and tasks. **This is your work list.**
   - `docs/plans/LESSONS_FROM_PROTOTYPE.md` — mistakes that must not be repeated and the tests that
     prove they are not.
   - `docs/ARCHITECTURE.md` — modules, interfaces, contracts, error handling, security model.
   - `docs/REQUIREMENTS.md` and `docs/decisions/` — what must be built and why.
2. Find the first unticked task in the plan's progress checklist. Work on that task only.

## How to work

- **Milestone by milestone, task by task, in order.** Do not start a task before the previous one is
  done. Do not skip ahead to "nicer" tasks.
- **Follow the contracts.** Use the file names, package names, signatures and test names given in the
  task. If a contract is wrong or impossible, stop and write the problem and a proposed change at the
  end of `docs/plans/IMPLEMENTATION_PLAN.md` under "Plan change requests" instead of improvising.
- **Write unit tests with every change.** Every test named in the task must exist with exactly that
  name. Add more tests for edge cases you find. Tests must not need root, Docker, systemd, a real NFS
  mount or internet access.
- **Run the acceptance command before marking a task done:**
  ```sh
  test -z "$(gofmt -l .)" && go vet ./... && golangci-lint run && go test -race ./...
  ```
  (`make ci` once task T1.1 is done.) Fix every failure and every lint finding. Do not disable a lint
  rule or skip a test to make it pass.
- **Update the checklist.** Tick the task's box in the "Progress checklist" of
  `docs/plans/IMPLEMENTATION_PLAN.md` in the same commit that completes the task.
- **Commit once per task** with a conventional message that names the task, for example
  `feat(config): duration type (T2.1)` or `test(host): statfs timeout (T3.3)`.
- **Keep the README honest.** When a feature is implemented and tested, remove its "planned" marker.
  Never document behaviour that does not exist.

## Code rules

- Go version: `go 1.27.0` in `go.mod`. Do not raise it without a reason in the commit message.
- Direct dependencies allowed: `github.com/prometheus/client_golang`, `gopkg.in/yaml.v3`, the standard
  library. Adding any other module requires a new ADR in `docs/decisions/` first.
- No cgo. Linux only.
- Every blocking operation takes a `context.Context` and honours it, or runs in a goroutine behind a
  timeout.
- Wrap errors with context using `%w`. No `panic` on data-dependent input. No
  `prometheus.MustNewConstMetric`.
- Exported identifiers have doc comments. Code is `gofmt`/`goimports` formatted.

## Security and privacy rules

- **Never commit secrets** (tokens, passwords, private keys, `.env` files). Credentials come from
  environment variables at run time.
- **Never add personal paths** (absolute home-directory paths), personal e-mail addresses, machine names
  or editor/tool-specific configuration files. Use relative paths in code, tests and docs. CI fails if
  a home-directory path appears in the tree.
- Secrets and URL credentials must never reach metric labels, JSON output, `check` output or logs.
- The default listen address is `127.0.0.1:9877` everywhere, including the container image.
- The Docker client sends GET requests only.

## Repository map

```
docs/plans/        implementation plan (work list) and lessons
docs/              architecture, requirements, decisions (ADRs)
cmd/hostpulse/     CLI entry point            (to be built)
internal/          packages per ARCHITECTURE  (to be built)
configs/, deploy/  example config, compose stack, Grafana dashboard (to be built)
.github/workflows/ CI and release workflows
```
