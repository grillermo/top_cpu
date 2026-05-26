# Service Process Tracking From `after-reboot.sh`

## Goal

Make `top_cpu` able to group and filter CPU usage for processes started by the
`~/c/server/after-reboot.sh` launcher, without editing each project's `serve`
script.

The launcher is the right control point because it already knows:

- the service name, from the `SERVICES` array
- the service root, from `BASE_DIR/$service`
- the tmux session, which currently matches the service name
- the exact moment `./serve` is started

`top_cpu` should not try to infer this only from executable names. These
services mostly run as generic binaries such as `ruby`, `php`, `Python`,
`node`, `bun`, `perl`, or `/bin/sh`.

## Current Launcher Behavior

`~/c/server/after-reboot.sh` starts each service in its own tmux session:

```bash
tmux new-session -d -s "$session_name"
tmux send-keys -t "$session_name" "cd $full_path" C-m
tmux send-keys -t "$session_name" "exec -a \"$session_name\" ./serve" C-m
tmux split-window -h -t "$session_name"
tmux send-keys -t "$session_name" "cd $full_path" C-m
```

That gives readable process aliases in some cases, but it is not enough for
reliable grouping:

- child processes often become `ruby`, `puma`, `Python`, `node`, or `bun`
- some commands use relative argv values like `bin/jobs`, `server.cjs`, or `./app.py`
- cwd-based matching catches unrelated shells, editors, `git`, `less`, and agents
- process ancestry can be lost when a child daemonizes or is reparented

## Recommended Contract

Modify only the central launcher so every service starts through a wrapper that
records service metadata and exports service identity to descendants.

Registry directory:

```text
~/.local/share/top_cpu/services/
```

One file per service:

```text
~/.local/share/top_cpu/services/readitsoon.env
```

File format:

```bash
service=readitsoon
root=/Users/grillermo/c/readitsoon
tmux_session=readitsoon
wrapper_pid=77310
started_at=2026-05-26T14:30:00-06:00
```

Environment exported before running `./serve`:

```bash
TOP_CPU_SERVICE="$service"
TOP_CPU_SERVICE_ROOT="$root"
TOP_CPU_SERVICE_TMUX="$tmux_session"
```

## Launcher Implementation

Add a launcher helper script, for example:

```bash
#!/usr/bin/env bash
set -euo pipefail

service="$1"
root="$2"
shift 2

registry_dir="${TOP_CPU_SERVICE_REGISTRY:-$HOME/.local/share/top_cpu/services}"
registry_file="$registry_dir/$service.env"

mkdir -p "$registry_dir"

export TOP_CPU_SERVICE="$service"
export TOP_CPU_SERVICE_ROOT="$root"
export TOP_CPU_SERVICE_TMUX="$service"

cat > "$registry_file" <<EOF
service=$service
root=$root
tmux_session=$service
wrapper_pid=$$
started_at=$(date -Iseconds)
EOF

cleanup() {
  rm -f "$registry_file"
}
trap cleanup EXIT INT TERM

cd "$root"
"$@"
```

Suggested path:

```text
~/c/server/top-cpu-service-wrapper
```

Then change the tmux command in `after-reboot.sh` from:

```bash
tmux send-keys -t "$session_name" "exec -a \"$session_name\" ./serve" C-m
```

to:

```bash
tmux send-keys -t "$session_name" \
  "exec -a \"$session_name\" /Users/grillermo/c/server/top-cpu-service-wrapper \"$session_name\" \"$full_path\" ./serve" C-m
```

This still leaves the tmux pane owned by the service process, but descendants now
inherit `TOP_CPU_SERVICE` metadata and there is a registry entry for `top_cpu` to
read.

## `top_cpu` Consumption Strategy

Extend `top_cpu` process polling so each `rawEntry` can carry optional service
metadata:

```go
type rawEntry struct {
    cpu     float64
    name    string
    command string
    pid     string
    ports   []int
    service string
    root    string
    reason  string
}
```

Use a staged classifier:

1. Read registry files from `~/.local/share/top_cpu/services`.
2. Build a `pid -> ppid` map from `ps`.
3. Mark descendants of each `wrapper_pid` as `reason=service-descendant`.
4. For candidates under `/Users/grillermo/c`, read environment where practical and
   mark `TOP_CPU_SERVICE` matches as `reason=service-env`.
5. For remaining listening processes, match cwd under a registered root as
   `reason=service-cwd-listener`.
6. Treat cwd-only non-listeners as `possible`, not definitive, because shells and
   editors commonly sit inside project directories.

Recommended confidence order:

```text
service-descendant     high confidence
service-env            high confidence
service-cwd-listener   medium confidence
service-cwd            low confidence / possible
```

For live TUI display, add a service column or prefix the process name:

```text
readitsoon  ruby   77317  4002  readitsoon-puma
```

For filtering, `matchesFilter` should match:

- process display name
- command
- ports
- service name

## Historical Storage Changes

`top_cpu` currently records history by normalized process name in `commands` and
`cpu_samples`. To make the web dashboard useful for these launcher-managed
services, persist service metadata too.

Add nullable service columns:

```sql
ALTER TABLE cpu_samples ADD COLUMN service TEXT;
ALTER TABLE cpu_samples ADD COLUMN service_reason TEXT;
```

This keeps migration low-risk because old rows remain valid.

Update `Store.Insert` so new samples store `e.service` and `e.reason`.

Add service-aware web queries:

- `/api/processes?service=readitsoon`
- `/api/timeline?service=readitsoon`
- optionally `/api/services` to list known service names from recent samples

Avoid changing `commandID` to include service name unless there is a strong reason
to break historical command identity. Service should be a query dimension, not
part of the command identity.

## macOS Data Sources

Use these sources in this order:

- `ps -axo pid,ppid,%cpu,ucomm,args` for PID, PPID, CPU, name, command
- `lsof -iTCP -sTCP:LISTEN -nP -P -F pn` for listening ports, as the app already does
- `lsof -a -p <pid> -d cwd -Fn` for cwd fallback
- `ps eww -p <pid>` or a small macOS-specific helper for process environment, only
  for candidate PIDs to avoid making each poll expensive

Do not run cwd/env inspection for every system process on every poll. First narrow
to candidates by ancestry, listener status, command text, or `/Users/grillermo/c`
paths.

## Tests To Add

Add pure-function tests before wiring shell commands:

- parse registry files into service descriptors
- ignore missing, stale, or malformed registry files
- classify descendants from a synthetic `pid -> ppid` map
- prefer `service-descendant` over cwd fallback
- match service names in `matchesFilter`
- insert/query samples with nullable service metadata
- preserve old database rows that have no service columns

Avoid tests that depend on live `ps`, `lsof`, tmux, or actual service processes.

## Rollout Plan

1. Add `~/c/server/top-cpu-service-wrapper`.
2. Change `~/c/server/after-reboot.sh` to call the wrapper.
3. Restart one low-risk tmux service and inspect its registry file.
4. Add service registry parsing and process classification to `top_cpu`.
5. Add the nullable SQLite columns.
6. Update TUI filtering/display and web API query support.
7. Restart all services through `after-reboot.sh`.

## Verification Commands

Run from `~/c/top_cpu`:

```bash
rtk go test ./...
rtk go build -o top_cpu .
```

Inspect registry state:

```bash
rtk proxy ls -la ~/.local/share/top_cpu/services
rtk proxy cat ~/.local/share/top_cpu/services/readitsoon.env
```

Check inherited environment for a known descendant:

```bash
rtk proxy ps eww -p <pid> | tr ' ' '\n' | grep '^TOP_CPU_SERVICE='
```

