# AGENTS.md

@/Users/grillermo/.codex/RTK.md

This file provides guidance to coding agents when working in this repository.

## Commands

Run commands through `rtk` as required by the shared instructions.

```bash
rtk go build -o top_cpu .              # build
rtk go test ./...                      # all tests
rtk go test ./... -run TestParsePS -v  # single test pattern
rtk ./top_cpu                          # TUI
```

## Architecture

This is a macOS-only TUI app. It polls `ps -eo %cpu,pid,args` every 2s, tracks per-process CPU sample sums/counts, and displays session-average CPU sorted descending.

File responsibilities:

| File | Responsibility |
|------|----------------|
| `main.go` | Entry point: load exclusions and start the TUI |
| `model.go` | Bubble Tea `Init`/`Update`/`View`, list handlers, average CPU projection |
| `poller.go` | `parsePS` pure function, `fetchProcesses`, `pollCmd`, process types |
| `ports.go` | `parseLsof` pure function, `fetchListeningPorts`, `formatPorts` |
| `exclusions.go` | `loadExclusions`, `appendExclusion`; load normalizes old `name (pid)` entries to process names |

## Data Flow

`pollCmd` -> `tea.Tick` -> `fetchProcesses()` runs `ps` and `lsof -iTCP -sTCP:LISTEN` concurrently and joins on PID -> `tickMsg` -> `Update` accumulates CPU into `model.cumulative`, increments `model.sampleCount`, and rebuilds `model.latestPorts`/`model.latestPID`. Ports and PID always reflect the newest tick. `buildDisplayList` filters by process name or port substring, applies exclusions, and sorts by `cumulative[name] / sampleCount[name]`. Rows render as `idx avg_cpu% pid ports name (pid)`.

## Process Identity

Processes are tracked by PID and displayed as `name (pid)`. `processDisplayName` uses `filepath.Base(argv[0])` from the `args` column, not `comm`, so `exec -a` aliases appear correctly. Bracketed kernel thread names such as `[kworker]` are preserved with PID appended.

## Exclusions

Exclusions persist to `./top_cpu_excluded.txt` relative to the launch CWD. `appendExclusion` appends entries. `loadExclusions` deduplicates via map and normalizes legacy display entries like `node (101)` to `node`.

`F1` excludes `processNameWithoutPID(selected)`, so excluding one `name (pid)` hides every current and future row with the same process name across PIDs. Excluded processes are filtered in `buildDisplayList`, not at ingestion.

## TUI Behavior

The TUI has two orthogonal state dimensions:

- Filter: `/` activates filtering, text edits live filter, up/down navigates filtered results, `Enter` selects the current filtered row, and `Esc` clears/exits filtering.
- Selection: `Enter` selects, `F1` excludes by process name, `F2` sends SIGKILL to the selected PID and removes it from in-memory state, and `Esc` deselects.

`Update` dispatches to `updateList` or `updateFiltering` after handling global keys.

## Test Coverage

Tests cover pure functions and focused List interactions:

- `parsePS`
- `buildDisplayList` sorting, filtering, ports, and process-name exclusions
- `loadExclusions`/`appendExclusion`, including display-name normalization
- `updateList` F1 exclusion behavior
- `clamp`

There are no tests for full `Update`/`View` Bubble Tea integration.

## Development Flow

After each code change, build the app with:

```bash
rtk go build -o top_cpu .
```
