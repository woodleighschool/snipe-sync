# snipe-sync

[![Release](https://img.shields.io/github/v/release/woodleighschool/snipe-sync?display_name=tag&sort=semver)](https://github.com/woodleighschool/snipe-sync/releases/latest)
[![CI](https://github.com/woodleighschool/snipe-sync/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/woodleighschool/snipe-sync/actions/workflows/ci.yaml)
[![Go](https://img.shields.io/github/go-mod/go-version/woodleighschool/snipe-sync?logo=go)](https://github.com/woodleighschool/snipe-sync/blob/main/go.mod)
[![Container](https://img.shields.io/badge/container-ghcr.io-2496ED?logo=github&logoColor=white)](https://github.com/orgs/woodleighschool/packages/container/package/snipe-sync)
[![License](https://img.shields.io/github/license/woodleighschool/snipe-sync)](https://github.com/woodleighschool/snipe-sync/blob/main/LICENSE)

Sync users from Microsoft Entra and devices from Intune and Jamf Pro into Snipe-IT using a YAML policy.

## 🚀 Usage

Download the [CLI](https://github.com/woodleighschool/snipe-sync/releases/latest) for macOS, Linux or Windows. Save the [example policy](https://github.com/woodleighschool/snipe-sync/blob/main/config.example.yaml) as `config.yaml` and export the variables it references.

| Command               | Behaviour                                    |
| --------------------- | -------------------------------------------- |
| `snipe-sync validate` | Validate configuration and exit              |
| `snipe-sync plan`     | Print a read-only reconciliation plan        |
| `snipe-sync apply`    | Apply one reconciliation cycle and exit      |
| `snipe-sync run`      | Apply immediately, then continue on interval |

Use `--config` to select another file. Repeat it to apply overlays in order.

### Previewing Changes

For the container, put the variables in `.env` and mount the policy read-only.

```bash
docker run --rm \
  --env-file .env \
  --volume "$PWD/config.yaml:/config.yaml:ro" \
  ghcr.io/woodleighschool/snipe-sync:rolling plan
```

Review department moves, check-ins and checkouts. Replace `plan` with `apply` to sync once using fresh inventory. Omitting the command starts `run` and writes immediately.

### Reports

Finite commands write their report to stdout. Long-running operations show progress
on stderr, with counts in a terminal and occasional plain lines in pipes or CI.
`--no-progress` disables progress and `NO_COLOR` disables colour.

`plan` and `apply` list changes and items that need attention, then summarize
every user and asset in scope. Archived assets, excluded manufacturers, blocked
statuses and changes suppressed by field rules count as policy skips. Use
`-v` or `--verbose` to see those decisions, unchanged items and each write.
The default report shows the resulting assignment, flags missing inventory
or assignment data and breaks down each write on failure.

`plan`, `apply`, and `validate` accept `--json` for a single document without
progress. A reconciliation report includes every planned item, skipped field,
warning and write outcome. An apply failure retains the partial results and an
`error`. Failures before a result is available leave stdout empty.

`run` writes JSON logs to stderr. Cycles with changes or warnings log a summary at `info`. Missing data and partial writes identify the affected asset.
Routine policy decisions and unchanged cycles are available at debug level.
`--log-level debug|info|warn|error` overrides the configured level. `run` continues after a failed cycle. A failed `apply` exits nonzero.

## ⚙️ Configuration

Configuration is strict and versioned. Unknown fields, missing references, ambiguous Snipe metadata, unset environment placeholders, and invalid CEL expressions fail before reconciliation. Mappings merge recursively; lists and scalar values replace earlier values. Environment placeholders must occupy the whole value, such as `${SNIPEIT_API_KEY}`.

Runtime settings resolve from `SNIPE_SYNC_*` environment variables, then the corresponding YAML value, then the default. `run --log-level` overrides the configured log level. These log settings apply to `run`; finite commands always retain warnings.

| Environment variable                 | YAML fallback             | Default |
| ------------------------------------ | ------------------------- | ------- |
| `SNIPE_SYNC_LOG_LEVEL`               | `log_level`               | `info`  |
| `SNIPE_SYNC_RECONCILE_POLL_INTERVAL` | `reconcile.poll_interval` | `1m`    |

| Section       | Purpose                                                  |
| ------------- | -------------------------------------------------------- |
| `connections` | Microsoft Graph, Jamf, and Snipe-IT API credentials      |
| `identity`    | Internal domains and Entra group aliases                 |
| `devices`     | Intune and Jamf sources, precedence, and managed-by text |
| `target`      | Snipe-IT connection and checkout timezone                |
| `reconcile`   | Interval between completed reconciliation cycles         |
| `users`       | Selection, location, and absent-user department policy   |
| `assets`      | Eligibility, status, assignment, and absence policy      |

User selection, first-match location rules, and asset field skip rules use typed CEL expressions. Each `assets.skip` rule has a `when` condition and one or more `fields`: `name`, `managed_by`, or `assignment`. Matching rules preserve the selected fields. An assignment rule also suppresses warnings about the data needed for checkout. Human-readable Snipe departments, locations, manufacturers, statuses, and the managed-by custom-field label are resolved from each complete target snapshot. Numeric IDs and generated custom-field column names do not belong in configuration.

[`snipe-sync.schema.json`](snipe-sync.schema.json) provides the structural YAML contract for editors.

## 🔄 Reconciliation

The process bootstraps a complete Entra user snapshot with a delta query, then advances an in-memory snapshot and cursor on later cycles. Configured group aliases use transitive group-member snapshots, avoiding a membership request for every user. User state and its cursor advance together only after the full delta round and all group snapshots complete; an expired cursor triggers a fresh bootstrap. Restarting the process also performs a fresh bootstrap.

Intune, Jamf, and Snipe-IT remain complete bulk snapshots each cycle. Cycles run serially, and the poll interval starts after a cycle finishes. If a source fails or returns an incomplete inventory, the cycle skips all writes. A missing record can otherwise move a user or change an asset assignment.

Users are created first, followed by updates and department moves for absent users. Only users missing from Entra move to the absent department. Excluded users and incomplete profiles keep their department. A department move preserves the account’s activation status. IDs returned for new users are then available to asset assignment. All asset patches complete before check-ins begin, and all check-ins complete before checkouts begin. An item failure stops later actions for that asset while independent items continue.

Reports show individual user field changes and asset patch, check-in, and checkout
operations. Apply outcomes distinguish `applied`, `failed`, `blocked`, and `not_attempted`.
`applied` means the API call succeeded; the command does not read back the result.
A blocked operation has a failed prerequisite; `not_attempted` operations did not
start before the run stopped. Successful partial writes remain visible when
a later assignment fails or the run is interrupted.

## 🧑‍💻 Development

`mise run test` uses local servers and synthetic identities. Run `mise run generate` after changing the policy types.
