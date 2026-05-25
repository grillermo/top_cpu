package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

var psProcessArgs = []string{"-eo", "%cpu,pid,ucomm,args"}

type rawEntry struct {
	cpu     float64
	name    string
	command string
	pid     string
	ports   []int
}

type tickMsg struct {
	entries []rawEntry
}

func parsePS(output string) []rawEntry {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) < 2 {
		return nil
	}
	columns := psColumnLayout(lines[0])
	var entries []rawEntry
	for _, line := range lines[1:] {
		cpuText, pid, comm, args, ok := parsePSLine(line, columns)
		if !ok {
			continue
		}
		cpu, err := strconv.ParseFloat(cpuText, 64)
		if err != nil {
			continue
		}
		name := processDisplayName(comm, args, pid)
		entries = append(entries, rawEntry{cpu: cpu, name: name, command: args, pid: pid})
	}
	return entries
}

type psColumns struct {
	pidStart   int
	commStart  int
	argsStart  int
	legacyArgs bool
}

func psColumnLayout(header string) psColumns {
	pidStart := strings.Index(header, "PID")
	argsStart := strings.Index(header, "ARGS")
	commStart := strings.Index(header, "UCOMM")
	if pidStart != -1 && commStart != -1 && argsStart != -1 && pidStart < commStart && commStart < argsStart {
		return psColumns{pidStart: pidStart, commStart: commStart, argsStart: argsStart}
	}
	return psColumns{legacyArgs: true}
}

func parsePSLine(line string, columns psColumns) (cpuText, pid, comm, args string, ok bool) {
	if !columns.legacyArgs {
		if len(line) <= columns.pidStart {
			return "", "", "", "", false
		}
		cpuText = strings.TrimSpace(sliceColumns(line, 0, columns.pidStart))
		pid = strings.TrimSpace(sliceColumns(line, columns.pidStart, columns.commStart))
		comm = strings.TrimSpace(sliceColumns(line, columns.commStart, columns.argsStart))
		args = strings.TrimSpace(sliceColumns(line, columns.argsStart, len(line)))
		if cpuText == "" || pid == "" {
			return "", "", "", "", false
		}
		return cpuText, pid, comm, args, true
	}

	fields := strings.Fields(line)
	if len(fields) < 3 {
		return "", "", "", "", false
	}
	argsStart := strings.Index(line, fields[2])
	if argsStart == -1 {
		return "", "", "", "", false
	}
	return fields[0], fields[1], "", strings.TrimSpace(line[argsStart:]), true
}

func sliceColumns(s string, start, end int) string {
	if start >= len(s) {
		return ""
	}
	if end > len(s) {
		end = len(s)
	}
	return s[start:end]
}

func processDisplayName(comm, args, pid string) string {
	if name := strings.TrimSpace(comm); name != "" {
		return fmt.Sprintf("%s (%s)", name, pid)
	}
	if strings.HasSuffix(args, "]") {
		if i := strings.LastIndex(args, "["); i != -1 {
			title := strings.TrimSpace(args[i:])
			if len(title) >= 3 {
				return fmt.Sprintf("%s (%s)", title, pid)
			}
		}
	}

	argv := strings.Fields(args)
	if len(argv) == 0 {
		return fmt.Sprintf("unknown (%s)", pid)
	}
	return fmt.Sprintf("%s (%s)", filepath.Base(argv[0]), pid)
}

func fetchProcesses() tickMsg {
	var (
		wg       sync.WaitGroup
		psOut    string
		psErr    error
		portsMap map[string][]int
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		out, err := exec.Command("ps", psProcessArgs...).Output()
		psOut, psErr = string(out), err
	}()
	go func() {
		defer wg.Done()
		portsMap = fetchListeningPorts()
	}()
	wg.Wait()

	if psErr != nil {
		fmt.Fprintf(os.Stderr, "top_cpu: ps error: %v\n", psErr)
		return tickMsg{}
	}
	entries := parsePS(psOut)
	for i := range entries {
		entries[i].ports = portsMap[entries[i].pid]
	}
	return tickMsg{entries: entries}
}

func pollCmd(interval time.Duration) tea.Cmd {
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return fetchProcesses()
	})
}
