# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
go build -o top_cpu .              # build
go test ./...                      # all tests
go test ./... -run TestParsePS -v  # single test pattern
./top_cpu                          # TUI
```

## Architecture

macOS-only TUI app. It polls `ps -eo %cpu,pid,args` every 2s, tracks per-process CPU sample sums/counts, and displays session-average CPU sorted descending.

File responsibilities:

| File | Responsibility |
|------|---------------|
| `main.go` | Entry: load exclusions and start the TUI |
| `model.go` | Bubble Tea `Init`/`Update`/`View`, list handlers, average CPU projection |
| `poller.go` | `parsePS` (pure fn), `fetchProcesses`, `pollCmd`, types |
| `ports.go` | `parseLsof` (pure fn), `fetchListeningPorts`, `formatPorts` |
| `exclusions.go` | `loadExclusions`, `appendExclusion`; load normalizes old `name (pid)` entries to process names |

**Live data flow:** `pollCmd` → `tea.Tick` → `fetchProcesses()` (runs `ps` and `lsof -iTCP -sTCP:LISTEN` concurrently, joins on PID) → `tickMsg` → `Update` accumulates CPU into `model.cumulative`, increments `model.sampleCount`, and rebuilds `model.latestPorts`/`model.latestPID` (ports and PID always reflect newest tick) → `buildDisplayList` filters (name OR port substring) / applies exclusions / sorts by `cumulative[name] / sampleCount[name]`. Rendered as `idx  avg_cpu%  pid  ports  name (pid)`.

**Process identity:** tracked by PID, displayed as `name (pid)`. `processDisplayName` uses `filepath.Base(argv[0])` from `args` column (not `comm`) so `exec -a` aliases appear correctly. Bracketed kernel thread names like `[kworker]` are preserved with PID appended.

**Exclusions:** persisted to `./top_cpu_excluded.txt` (relative to CWD at launch). `appendExclusion` appends; `loadExclusions` deduplicates via map and normalizes legacy display entries like `node (101)` to `node`. `F1` excludes `processNameWithoutPID(selected)`, so excluding one `name (pid)` hides every current/future row with that same process name across PIDs. Excluded processes are filtered in `buildDisplayList`, not at ingestion.

**TUI state machine:** two orthogonal modes — filter (`/` activates, text edits live filter, ↑/↓ navigates filtered results, `Enter` selects current filtered row, `Esc` clears/exits), selection (`Enter` selects, `F1` excludes by process name, `F2` SIGKILLs selected PID and removes it from in-memory state, `Esc` deselects). `Update` dispatches to `updateList` or `updateFiltering` after handling global keys.

**Tests cover pure functions and focused list interactions:** `parsePS`, `buildDisplayList` (sorting/filtering/ports/process-name exclusions), `loadExclusions`/`appendExclusion` (including display-name normalization), `updateList` F1 exclusion behavior, `clamp`. No tests for full `Update`/`View` Bubble Tea integration.

## Development flow

* After each change build the app
