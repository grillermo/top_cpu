# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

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

`web/dist` is committed and embedded via `//go:embed`, so a plain `go build` works without Node. Rebuild it only after editing `web/src`.

## Architecture

macOS-only. Three things share one process:

1. a Bubble Tea **TUI** polling every 2s,
2. a **recorder** goroutine writing samples to SQLite every 10s,
3. an **echo web server** serving a React dashboard plus a JSON API.

Only processes attributable to a registered *service* are tracked at all — `trackedEntries` drops everything else before it reaches the TUI or the database.

| File | Responsibility |
|------|---------------|
| `main.go` | Entry: open store, publish exclusions, start recorder + web server, run TUI |
| `model.go` | Bubble Tea `Init`/`Update`/`View`, list handlers, average CPU projection |
| `poller.go` | `parsePS` (pure fn), `pollProcessEntries`, `pollCmd`, `rawEntry` |
| `ports.go` | `parseLsof` (pure fn), `fetchListeningPorts`, `formatPorts` |
| `service.go` | Service registry, tmux pane map, `classifyServiceEntries` attribution |
| `exclusions.go` | `loadExclusions`/`appendExclusion`, `nameExcluded`, the shared `activeExclusions` set |
| `recorder.go` | 10s sample loop, hourly purge past the 30-day retention window |
| `store.go` | SQLite schema/migrations and every query the web API uses |
| `webserver.go` | Echo routes, `//go:embed web/dist`, SPA handler, time-range parsing |
| `web/src/main.tsx` | React 19 + MUI + `@mui/x-charts` dashboard (single file) |

**Live data flow:** `pollProcessEntries()` runs three commands concurrently — `ps -axo pid,ppid,%cpu,ucomm,args`, `lsof -iTCP -sTCP:LISTEN`, and `tmux list-panes -a` — then `classifyServiceEntries` stamps service/role onto each entry, ports are joined on PID, and `trackedEntries` keeps only service-attributed rows. The TUI reaches this via `pollCmd` → `tea.Tick` → `tickMsg` → `Update`, which accumulates CPU into `model.cumulative`, increments `model.sampleCount`, and rebuilds `model.latestPorts`/`latestPID`/`latestService`/`latestRole` (all "latest" maps reflect the newest tick only). `buildDisplayList` filters (name OR port substring), applies exclusions, and sorts by `cumulative[name] / sampleCount[name]`. The recorder calls the same `pollProcessEntries()` on its own 10s ticker.

## Service attribution

`service.go` is where a raw process becomes "CPU belonging to service X". Everything downstream depends on it.

**Registry:** `/Users/grillermo/c/server/top-cpu-service-wrapper` writes one `<service>.env` per service into `$TOP_CPU_SERVICE_REGISTRY` (default `~/.local/share/top_cpu/services`), recording `service`, `root`, `tmux_session`, and `wrapper_pid`. It then `exec`s the real command, which means **its `trap cleanup EXIT` never fires** — stale `.env` files accumulate forever.

**Two matchers**, tried in order while `serviceIndex.lookup` walks a process's PPID chain upward:

1. **Live wrapper ancestry** — the PID equals some service's `wrapper_pid`. Works when `./serve` *is* the long-lived server (the wrapper execs into it, so the PID survives). Reason: `service-descendant`.
2. **tmux session** — the PID is a `pane_pid` whose `session_name` matches a service's `tmux_session` (falling back to the service name). Reason: `tmux-session`.

The tmux fallback exists because some `./serve` scripts are **deploy scripts, not servers**: they start the real workload with `tmux new-session`/`respawn-pane` and exit. Those processes are children of the tmux server, so no PPID walk ever reaches the wrapper — and the wrapper is dead anyway. `comunidad-antesis` is the canonical case (blue/green Puma, two Vite SSR renderers, Solid Queue, a Caddy log tail).

**`WrapperAlive`** guards matcher 1. `readServiceRegistry` probes each `wrapper_pid` with `syscall.Kill(pid, 0)`; dead ones are kept as descriptors (matcher 2 still needs them) but can no longer claim processes, so a recycled PID is never misattributed. Inject a fake prober via `readServiceRegistryWith` in tests.

**Only registered sessions match**, so unrelated tmux sessions (agent runs, editors) are never claimed. Within a service's own session, an **excluded process prunes its entire subtree** during the walk — that is the lever for interactive panes sharing a service's session.

**`role`** comes from `roleFromProcessName`: strips brackets, then `service-<role>` → `<role>`, a bare service name → `""`, anything else → the process name verbatim.

## Process identity

Tracked by PID, displayed as `name (pid)`. `processDisplayName` prefers `ucomm`, but falls back to `filepath.Base(argv[0])` (or a trailing `[setproctitle]` bracket) whenever `ucomm` is a generic runtime name — `bash`, `node`, `ruby`, `python`, `puma`, `sh`, … per `isGenericProcessName`. That is what makes `exec -a` aliases and `setproctitle` names show up correctly. Bracketed kernel-thread names like `[kworker]` are preserved with the PID appended.

Known wart: a process whose `ucomm` is a non-generic string unrelated to its binary displays under that string. Claude Code sets `ucomm` to its version (`2.1.235`), so it does not match a `claude` exclusion.

## Exclusions

Persisted to `./top_cpu_excluded.txt` (relative to CWD at launch). `appendExclusion` appends; `loadExclusions` deduplicates via map and normalizes legacy display entries like `node (101)` to `node`. `nameExcluded` matches either the full `name (pid)` form or the bare process name.

Exclusions apply in **three** places:

- `buildDisplayList` — hides rows in the TUI.
- `classifyServiceEntries` — refuses to attribute an excluded process (or any of its descendants) to a service, so excluded CPU never reaches the database.
- `webExclusions()` — re-read per request in `handleProcesses`/`handleTimeline`. Note `handleServices`/`handleServiceTimeline` do **not** filter, relying on attribution-time pruning instead.

`main.go` loads exclusions *before* `startRecorder` and publishes them to the mutex-guarded `activeExclusions`; the TUI owns the authoritative copy in `model.excluded` and republishes on every `F1`. Keep that ordering — the recorder samples immediately on start.

## Storage and web API

SQLite (`modernc.org/sqlite`, WAL) at `$XDG_DATA_HOME/top_cpu/top_cpu.db`, default `~/.local/share/top_cpu/top_cpu.db`. Two tables: `commands` (process name deduped by `commandID` = sha256 of the name) and `cpu_samples` (`recorded_at`, `command_id`, `pid`, `cpu_pct`, `service`, `service_reason`, `role`). `ensureSampleMetadataColumns` adds the three metadata columns to older DBs; `migrateLegacyStore` rebuilds the pre-`process_name` schema. Samples older than 30 days are purged hourly.

Aggregation is by **process name**, not PID, so restarts do not fragment a series. Service rankings sum per `(service, recorded_at)` snapshot first, then average across snapshots.

Routes: `GET /api/services`, `/api/service-timeline`, `/api/processes`, `/api/timeline`, plus `/*` → embedded SPA. All accept RFC3339 `start`/`end` (**default: last 7 days**), and `limit`/`buckets` where relevant.

## Test coverage

Pure functions and focused interactions: `parsePS` (column layouts, PPID, setproctitle), `parseLsof`/`formatPorts`, `parseTmuxPanes`, `classifyServiceEntries` (wrapper ancestry, dead-wrapper PID reuse, tmux session, session-name fallback, excluded-subtree pruning), `readServiceRegistryWith`, `roleFromProcessName`, `loadExclusions`/`appendExclusion`, `buildDisplayList`, `updateList` F1 behavior, `clamp`, store queries/migrations, and two `webserver` handlers. No tests for full `Update`/`View` Bubble Tea integration, and none for the `exec`-shelling functions (`fetchProcesses`, `fetchTmuxPanes`, `fetchListeningPorts`).

## Development flow

* After each change build the app.
