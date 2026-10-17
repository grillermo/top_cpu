> **Deprecated (2026-10-16).** Per-process CPU tracking moved into [my-machines-monitor](../my-machines-monitor): monitord records it for every machine and the iOS app shows it. This repo and its database are kept for reference only.

# top_cpu

Real-time TUI plus a local web dashboard for historical CPU usage. The TUI aggregates `ps` output every 2 seconds for the current session, while the recorder stores a SQLite snapshot every 10 seconds and the web UI charts CPU history by process name.

<img width="892" height="626" alt="CleanShot 2026-05-05 at 22 51 15@2x" src="https://github.com/user-attachments/assets/4fd24954-5378-4d3c-baf7-d726cedaf2f3" />


## Requirements

- macOS (uses `ps -eo %cpu,comm`)
- Go 1.21+

Install Go via Homebrew if needed:

```bash
brew install go
```

Verify:

```bash
go version
```

## Setup

```bash
git clone <repo-url>
cd top_cpu
go mod download
```

## Build

```bash
go build -o top_cpu .
```

## Run

```bash
./top_cpu
```

Starting `top_cpu` launches all runtime pieces in one process:

- Bubble Tea TUI in the current terminal
- SQLite recorder writing every 10 seconds
- Echo web server bound to `0.0.0.0:8080`

Flags and environment:

```bash
./top_cpu -p 9090
./top_cpu -h 127.0.0.1 -p 9090
./top_cpu --db ~/.local/share/top_cpu/top_cpu.db
```

The default database path is `$XDG_DATA_HOME/top_cpu/top_cpu.db`, or `~/.local/share/top_cpu/top_cpu.db` when `XDG_DATA_HOME` is unset.

## Web Dashboard

The dashboard defaults to the top CPU series over the last week. Use the date/time inputs to change the range, and use the process selector to choose or clear specific processes from the graph. API endpoints are available under `/api/processes` and `/api/timeline`.

## Controls

| Key | Action |
|-----|--------|
| `↑` / `↓` | Move cursor |
| Type anything | Filter list live (case-insensitive) |
| `Backspace` | Remove last filter character |
| `Esc` | Clear filter |
| `F1` | Exclude process at cursor |
| `q` or `Ctrl+C` | Quit |

## Process Exclusion

Excluded processes are saved to `./top_cpu_excluded.txt` (one name per line, in the directory where you run the binary). They persist across restarts.

To un-exclude a process, edit the file and remove its line, then restart `top_cpu`.

## Development

Run tests:

```bash
go test ./...
```

Run with verbose test output:

```bash
go test ./... -v
```
