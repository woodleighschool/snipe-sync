# AGENTS.md

snipe-sync reconciles Microsoft Entra users and Intune and Jamf Pro devices into Snipe-IT from one YAML policy. `validate` checks the policy, `plan` prints the changes, `apply` writes them once, and `run` repeats `apply` on an interval. It ships as CLI archives and a container image.

## Layout

- `cmd/snipe-sync`: Cobra commands, the `run` loop, terminal progress, reports, signals and exit status. No reconciliation logic.
- `internal/config`: the only loader. Merges config files in order, fills whole-value `${VAR}` placeholders, applies environment overrides, then validates and compiles the CEL conditions. Also emits the JSON Schema.
- `internal/app`: builds the providers and runs one cycle: fetch every snapshot concurrently, plan, apply.
- `internal/planner`: pure. Snapshots and policy in, plan out, no I/O.
- `internal/provider/microsoft` and `jamf`: read-only clients for Graph (Entra, Intune) and Jamf Pro.
- `internal/provider/snipe`: reads the target snapshot and performs every write.
- `internal/domain`: provider-neutral users, devices, assets and patches.
- `internal/expression`: typed CEL environments for user and asset conditions.

## Contracts

- A source returns a complete snapshot or an error. If any source fails or pages incompletely, the cycle writes nothing, because the planner acts on absence.
- Plans are deterministic, and `apply` writes exactly what `plan` reports.
- Writes run in a fixed order: users, then asset patches, check-ins, checkouts. A failure blocks only that item's later steps.
- The Entra snapshot and its delta cursor advance together, only after a complete round.
- The policy is the user's interface: strict, versioned, and mirrored by `snipe-sync.schema.json`, `config.example.yaml` and the README. Change them with the Go types; `mise run generate` rewrites the schema and CI fails if it is stale.

## Baseline

- Write modern, idiomatic code for the versions this repository pins.
- When this repository has no precedent for something, look at how other `woodleighschool` repositories do it and follow them, so the repos stay consistent.
- Three similar call sites are fine. Add an abstraction when real callers need the variance it provides.
- Operations are idempotent: running one again on the same input changes nothing.
- Check a dependency's API against its pinned version, not from memory.
- Fixtures, examples and docs use invented people, devices, tenants and hosts.

## Go

- golangci-lint is strict: `%w` with `errors.Is`/`As`, no global logger, `Context` log methods where a context is in scope, `context.Context` first, exhaustive enum switches, `t.TempDir` and `t.Context` in tests. A `//nolint` names its linter and gives a reason.
- Settings resolve environment over file over defaults, parsed with `caarlos0/env` into one struct and validated before anything starts.
- Flags carry per-invocation input (`pflag`, Cobra once there are subcommands). Settings belong in configuration.
- Log with `log/slog` through a logger built once and passed down. Logs never share a stream with a command's report.
- Error prefixes name the failed operation: `read config: %w`. Add a sentinel only where a caller branches on it. Map errors to exit status or responses once, at the boundary.
- Concurrent work that can fail uses `errgroup`. Everything stops through the root context on SIGINT or SIGTERM.
- Interfaces belong to the package that consumes them.
- Tests use the standard library and reach external systems through `httptest` servers or small fakes at the client boundary.

## Tooling

- Mise pins the toolchain and linters and defines the tasks. Run Go tools through it: `mise run <task>`, or `mise exec -- go test -race ./internal/... -run Name` for a one-off.
- `format`, `lint-fix` and `test` are the loop. `test` is `go vet` plus race-enabled tests and needs no network or credentials.
- `tidy` after changing imports, `vulncheck` after changing dependencies.
- CI verifies the same things read-only (`fmt-check`, `tidy-check`, `lint`), then tests and builds, so the fixing tasks are enough locally.
- Lefthook runs on commit: it formats staged Go, JSON, YAML and Markdown and lints workflows.
- Release Please owns `CHANGELOG.md` and `.release-please-manifest.json`; Mise owns its lockfiles. Don't edit them by hand.

## Commits and releases

- Commits follow Conventional Commits. A scope names the area: `fix(config): ...`.
- Release Please reads the types. `feat`, `fix`, `perf`, `revert` and any breaking `!` enter the changelog and cut a release. `chore`, `docs`, `style`, `refactor`, `test`, `build` and `ci` do not.
- Merging the release PR tags the version and publishes the release, which triggers the release build.
- The build stamps the version into `main.version` through `-ldflags`. Pushes to `main` publish the `main` image.
