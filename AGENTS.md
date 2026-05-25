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
rtk ./top_cpu --daemon                 # background recorder (writes SQLite)
```

## Architecture

This is a macOS-only TUI app with two modes:

- TUI mode (default): polls `ps -eo %cpu,pid,args` every 2s, tracks per-process CPU sample sums/counts, and displays session-average CPU sorted descending. It has two tabs: List for live averages and Timeline for historical charts from SQLite.
- Daemon mode (`--daemon`): background recorder. It polls `ps` every 30s, inserts samples into SQLite, and purges rows older than 30 days hourly. It has no TUI.

File responsibilities:

| File | Responsibility |
|------|----------------|
| `main.go` | Entry point: parse `--daemon`, branch to daemon or TUI |
| `model.go` | Bubble Tea `Init`/`Update`/`View`, tab bar, list-tab handlers, average CPU projection |
| `poller.go` | `parsePS` pure function, `fetchProcesses`, `pollCmd`, process types |
| `ports.go` | `parseLsof` pure function, `fetchListeningPorts`, `formatPorts` |
| `exclusions.go` | `loadExclusions`, `appendExclusion`; load normalizes old `name (pid)` entries to process names |
| `daemon.go` | `runDaemon` loop: poll, insert, purge; signal-aware |
| `store.go` | SQLite via `modernc.org/sqlite`: schema, insert, `QueryTopN`, purge |
| `timeline.go` | Timeline tab state, asciigraph rendering, log transform, legend |

## Data Flow

List tab:

`pollCmd` -> `tea.Tick` -> `fetchProcesses()` runs `ps` and `lsof -iTCP -sTCP:LISTEN` concurrently and joins on PID -> `tickMsg` -> `Update` accumulates CPU into `model.cumulative`, increments `model.sampleCount`, and rebuilds `model.latestPorts`/`model.latestPID`. Ports and PID always reflect the newest tick. `buildDisplayList` filters by process name or port substring, applies exclusions, and sorts by `cumulative[name] / sampleCount[name]`. Rows render as `idx avg_cpu% pid ports name (pid)`.

Timeline tab:

The daemon writes `cpu_samples(process_name, cpu_pct, recorded_at)` to `~/.local/share/top_cpu/top_cpu.db`. The TUI calls `store.QueryTopN(start, end, n=10, buckets=chartWidth)`, which returns the top 10 processes by `MAX(cpu_pct)` in the selected window, pre-bucketed by SQLite `GROUP BY (recorded_at - start) / bucketWidth`. Values are log-transformed with `log10(cpu+1)` before `asciigraph.PlotMany`.

## Process Identity

Processes are tracked by PID and displayed as `name (pid)`. `processDisplayName` uses `filepath.Base(argv[0])` from the `args` column, not `comm`, so `exec -a` aliases appear correctly. Bracketed kernel thread names such as `[kworker]` are preserved with PID appended. The daemon reuses `parsePS` so process names match across tabs.

## Exclusions

Exclusions persist to `./top_cpu_excluded.txt` relative to the launch CWD. `appendExclusion` appends entries. `loadExclusions` deduplicates via map and normalizes legacy display entries like `node (101)` to `node`.

`F1` excludes `processNameWithoutPID(selected)`, so excluding one `name (pid)` hides every current and future List row with the same process name across PIDs. Excluded processes are filtered in `buildDisplayList`, not at ingestion. Exclusions apply only to the List tab; the Timeline tab queries SQLite directly.

## TUI Behavior

The TUI has three orthogonal state dimensions:

- Tab: `activeTab` int, left/right switch tabs.
- Filter: `/` activates filtering, text edits live filter, up/down navigates filtered results, `Enter` selects the current filtered row, and `Esc` clears/exits filtering.
- Selection: `Enter` selects, `F1` excludes by process name, `F2` sends SIGKILL to the selected PID and removes it from in-memory List state, and `Esc` deselects.

`Update` dispatches to `updateList`, `updateFiltering`, or `updateTimeline` after handling tab switching and global keys. Tab switching is gated by `!filtering`.

## Timeline Behavior

The Timeline tab supports time ranges `Today`, `This Week`, and `All Time`; cycle with `t`. It supports manual refresh with `r` and auto-refreshes every 60s via `timelineRefreshTickMsg` while active. If the DB is missing, the empty state prompts `top_cpu --daemon`.

## Test Coverage

Tests cover pure functions, store behavior, and focused List interactions:

- `parsePS`
- `buildDisplayList` sorting, filtering, ports, and process-name exclusions
- `loadExclusions`/`appendExclusion`, including display-name normalization
- `updateList` F1 exclusion behavior
- `clamp`
- `Store.Insert`, `QueryTopN`, and `Purge`

There are no tests for full `Update`/`View`/`renderTimeline` behavior, including Bubble Tea integration and asciigraph rendering.

## Development Flow

After each code change, build the app with:

```bash
rtk go build -o top_cpu .
```
