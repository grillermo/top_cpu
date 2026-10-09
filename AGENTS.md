# AGENTS.md

This file provides guidance to coding agents when working in this repository.

## Commands

```bash
go build -o top_cpu .                       # build (embeds the committed web/dist)
go test ./...                               # all tests
go test ./... -run TestParsePS -v           # single test pattern
./top_cpu                                   # TUI + web dashboard on :8080
./top_cpu -p 9000 -h 127.0.0.1 -db /tmp/x.db

npm --prefix web install                    # only when touching web/src
npm --prefix web run build                  # regenerate web/dist, then rebuild Go
```

`web/dist` is committed and embedded via `//go:embed`, so a plain `go build` works without Node installed. Rebuild it only after editing `web/src`.

## Architecture

This is a macOS-only app. Three things share one process:

1. a Bubble Tea TUI polling every 2s,
2. a recorder goroutine writing samples to SQLite every 10s,
3. an echo web server serving a React dashboard plus a JSON API.

Only processes attributable to a registered *service* are tracked at all. `trackedEntries` drops everything else before it reaches the TUI or the database.

File responsibilities:

| File | Responsibility |
|------|----------------|
| `main.go` | Entry point: open store, publish exclusions, start recorder and web server, run the TUI |
| `model.go` | Bubble Tea `Init`/`Update`/`View`, list handlers, average CPU projection |
| `poller.go` | `parsePS` pure function, `pollProcessEntries`, `pollCmd`, the `rawEntry` type |
| `ports.go` | `parseLsof` pure function, `fetchListeningPorts`, `formatPorts` |
| `service.go` | Service registry, tmux pane map, `classifyServiceEntries` attribution |
| `exclusions.go` | `loadExclusions`/`appendExclusion`, `nameExcluded`, the shared `activeExclusions` set |
| `recorder.go` | 10s sample loop, hourly purge past the 30-day retention window |
| `store.go` | SQLite schema/migrations and every query the web API uses |
| `webserver.go` | Echo routes, `//go:embed web/dist`, SPA handler, time-range parsing |
| `web/src/main.tsx` | React 19 + MUI + `@mui/x-charts` dashboard, single file |

## Data Flow

`pollProcessEntries()` runs three commands concurrently: `ps -axo pid,ppid,%cpu,ucomm,args`, `lsof -iTCP -sTCP:LISTEN`, and `tmux list-panes -a`. `classifyServiceEntries` then stamps service and role onto each entry, ports are joined on PID, and `trackedEntries` keeps only service-attributed rows.

The TUI reaches this via `pollCmd` -> `tea.Tick` -> `tickMsg` -> `Update`, which accumulates CPU into `model.cumulative`, increments `model.sampleCount`, and rebuilds `model.latestPorts`/`latestPID`/`latestService`/`latestRole`. All the "latest" maps reflect the newest tick only. `buildDisplayList` filters by process name or port substring, applies exclusions, and sorts by `cumulative[name] / sampleCount[name]`.

The recorder calls the same `pollProcessEntries()` on its own 10s ticker.

## Service Attribution

`service.go` is where a raw process becomes "CPU belonging to service X". Everything downstream depends on it.

`/Users/grillermo/c/server/top-cpu-service-wrapper` writes one `<service>.env` per service into `$TOP_CPU_SERVICE_REGISTRY` (default `~/.local/share/top_cpu/services`), recording `service`, `root`, `tmux_session`, and `wrapper_pid`. It then `exec`s the real command, which means its `trap cleanup EXIT` never fires, so stale `.env` files accumulate forever.

Two matchers are tried in order while `serviceIndex.lookup` walks a process's PPID chain upward:

1. Live wrapper ancestry: the PID equals some service's `wrapper_pid`. This works when `./serve` *is* the long-lived server, since the wrapper execs into it and the PID survives. Reason string: `service-descendant`.
2. tmux session: the PID is a `pane_pid` whose `session_name` matches a service's `tmux_session`, falling back to the service name. Reason string: `tmux-session`.

The tmux fallback exists because some `./serve` scripts are deploy scripts, not servers. They start the real workload with `tmux new-session`/`respawn-pane` and then exit, so those processes are children of the tmux server and no PPID walk ever reaches the wrapper, which is dead anyway. `comunidad-antesis` is the canonical case: blue/green Puma, two Vite SSR renderers, Solid Queue, and a Caddy log tail.

`WrapperAlive` guards matcher 1. `readServiceRegistry` probes each `wrapper_pid` with `syscall.Kill(pid, 0)`. Dead ones are kept as descriptors, because matcher 2 still needs them, but they can no longer claim processes, so a recycled PID is never misattributed. Tests inject a fake prober via `readServiceRegistryWith`.

Only registered sessions match, so unrelated tmux sessions such as agent runs or editors are never claimed. Within a service's own session, an excluded process prunes its entire subtree during the walk. That is the lever for interactive panes sharing a service's session.

`role` comes from `roleFromProcessName`: it strips brackets, then maps `service-<role>` to `<role>`, a bare service name to `""`, and anything else to the process name verbatim.

## Process Identity

Processes are tracked by PID and displayed as `name (pid)`. `processDisplayName` prefers `ucomm`, but falls back to `filepath.Base(argv[0])` (or a trailing `[setproctitle]` bracket) whenever `ucomm` is a generic runtime name such as `bash`, `node`, `ruby`, `python`, `puma`, or `sh`, per `isGenericProcessName`. That is what makes `exec -a` aliases and `setproctitle` names show up correctly. Bracketed kernel-thread names such as `[kworker]` are preserved with the PID appended.

Known wart: a process whose `ucomm` is a non-generic string unrelated to its binary displays under that string. Claude Code sets `ucomm` to its version (`2.1.235`), so it does not match a `claude` exclusion.

## Exclusions

Exclusions persist to `./top_cpu_excluded.txt` relative to the launch CWD. `appendExclusion` appends entries. `loadExclusions` deduplicates via map and normalizes legacy display entries like `node (101)` to `node`. `nameExcluded` matches either the full `name (pid)` form or the bare process name.

`F1` excludes `processNameWithoutPID(selected)`, so excluding one `name (pid)` hides every current and future row with the same process name across PIDs.

Exclusions apply in three places:

- `buildDisplayList` hides rows in the TUI.
- `classifyServiceEntries` refuses to attribute an excluded process, or any of its descendants, to a service, so excluded CPU never reaches the database.
- `webExclusions()` is re-read per request in `handleProcesses` and `handleTimeline`. Note that `handleServices` and `handleServiceTimeline` do not filter, relying on attribution-time pruning instead.

`main.go` loads exclusions *before* `startRecorder` and publishes them to the mutex-guarded `activeExclusions`. The TUI owns the authoritative copy in `model.excluded` and republishes on every `F1`. Keep that ordering, because the recorder samples immediately on start.

## Storage and Web API

SQLite via `modernc.org/sqlite` in WAL mode, at `$XDG_DATA_HOME/top_cpu/top_cpu.db`, defaulting to `~/.local/share/top_cpu/top_cpu.db`.

Two tables: `commands` (process name deduped by `commandID`, the sha256 of the name) and `cpu_samples` (`recorded_at`, `command_id`, `pid`, `cpu_pct`, `service`, `service_reason`, `role`). `ensureSampleMetadataColumns` adds the three metadata columns to older databases, and `migrateLegacyStore` rebuilds the pre-`process_name` schema. Samples older than 30 days are purged hourly.

Aggregation is by process name, not PID, so restarts do not fragment a series. Service rankings sum per `(service, recorded_at)` snapshot first, then average across snapshots.

Routes are `GET /api/services`, `/api/service-timeline`, `/api/processes`, `/api/timeline`, plus `/*` serving the embedded SPA. All accept RFC3339 `start` and `end`, defaulting to the last 7 days, and `limit`/`buckets` where relevant.

## TUI Behavior

The TUI has two orthogonal state dimensions:

- Filter: `/` activates filtering, text edits live filter, up/down navigates filtered results, `Enter` selects the current filtered row, and `Esc` clears/exits filtering.
- Selection: `Enter` selects, `F1` excludes by process name, `F2` sends SIGKILL to the selected PID and removes it from in-memory state, and `Esc` deselects.

`Update` dispatches to `updateList` or `updateFiltering` after handling global keys.

## Test Coverage

Tests cover pure functions and focused interactions:

- `parsePS`: column layouts, PPID parsing, setproctitle handling
- `parseLsof` and `formatPorts`
- `parseTmuxPanes`
- `classifyServiceEntries`: wrapper ancestry, dead-wrapper PID reuse, tmux session, session-name fallback, excluded-subtree pruning
- `readServiceRegistryWith` and `roleFromProcessName`
- `loadExclusions`/`appendExclusion`, including display-name normalization
- `buildDisplayList` sorting, filtering, ports, and process-name exclusions
- `updateList` F1 exclusion behavior, and `clamp`
- Store queries and migrations, plus two `webserver` handlers

There are no tests for full `Update`/`View` Bubble Tea integration, and none for the `exec`-shelling functions `fetchProcesses`, `fetchTmuxPanes`, and `fetchListeningPorts`.

## Development Flow

After each code change, build the app with:

```bash
go build -o top_cpu .
```
