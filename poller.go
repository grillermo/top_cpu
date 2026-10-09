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

var psProcessArgs = []string{"-axo", "pid,ppid,%cpu,ucomm,args"}

type rawEntry struct {
	cpu           float64
	name          string
	command       string
	pid           string
	ppid          string
	ports         []int
	service       string
	serviceRoot   string
	serviceReason string
	role          string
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
		cpuText, pid, ppid, comm, args, ok := parsePSLine(line, columns)
		if !ok {
			continue
		}
		cpu, err := strconv.ParseFloat(cpuText, 64)
		if err != nil {
			continue
		}
		name := processDisplayName(comm, args, pid)
		entries = append(entries, rawEntry{cpu: cpu, name: name, command: args, pid: pid, ppid: ppid})
	}
	return entries
}

type psColumns struct {
	starts     map[string]int
	order      []string
	legacyArgs bool
}

func psColumnLayout(header string) psColumns {
	starts := make(map[string]int)
	var order []string
	for i := 0; i < len(header); {
		for i < len(header) && header[i] == ' ' {
			i++
		}
		start := i
		for i < len(header) && header[i] != ' ' {
			i++
		}
		if start == i {
			continue
		}
		name := normalizePSColumn(header[start:i])
		starts[name] = start
		order = append(order, name)
	}
	if _, ok := starts["cpu"]; ok {
		if _, ok := starts["pid"]; ok {
			if _, ok := starts["args"]; ok {
				return psColumns{starts: starts, order: order}
			}
		}
	}
	return psColumns{legacyArgs: true}
}

func normalizePSColumn(name string) string {
	switch strings.ToUpper(name) {
	case "%CPU", "CPU":
		return "cpu"
	case "PID":
		return "pid"
	case "PPID":
		return "ppid"
	case "UCOMM", "COMM":
		return "ucomm"
	case "ARGS", "COMMAND":
		return "args"
	default:
		return strings.ToLower(name)
	}
}

func parsePSLine(line string, columns psColumns) (cpuText, pid, ppid, comm, args string, ok bool) {
	if !columns.legacyArgs {
		if _, hasPPID := columns.starts["ppid"]; hasPPID {
			return parsePSLineWithPPID(line, columns)
		}
		line = alignLeadingColumn(line, columns)
		cpuText = psColumnValue(line, columns, "cpu")
		pid = psColumnValue(line, columns, "pid")
		ppid = psColumnValue(line, columns, "ppid")
		comm = psColumnValue(line, columns, "ucomm")
		args = psColumnValue(line, columns, "args")
		if cpuText == "" || pid == "" {
			return "", "", "", "", "", false
		}
		return cpuText, pid, ppid, comm, args, true
	}

	fields := strings.Fields(line)
	if len(fields) < 3 {
		return "", "", "", "", "", false
	}
	argsStart := strings.Index(line, fields[2])
	if argsStart == -1 {
		return "", "", "", "", "", false
	}
	return fields[0], fields[1], "", "", strings.TrimSpace(line[argsStart:]), true
}

func parsePSLineWithPPID(line string, columns psColumns) (cpuText, pid, ppid, comm, args string, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return "", "", "", "", "", false
	}
	pid = fields[0]
	ppid = fields[1]
	cpuText = fields[2]
	rest, ok := remainderAfterFields(line, 3)
	if !ok {
		return "", "", "", "", "", false
	}
	rest = strings.TrimLeft(rest, " ")
	ucommWidth := columns.starts["args"] - columns.starts["ucomm"]
	if ucommWidth <= 0 || len(rest) <= ucommWidth {
		comm = fields[3]
		if len(fields) > 4 {
			argsStart := strings.Index(line, fields[4])
			if argsStart != -1 {
				args = strings.TrimSpace(line[argsStart:])
			}
		}
		return cpuText, pid, ppid, comm, args, true
	}
	comm = strings.TrimSpace(sliceColumns(rest, 0, ucommWidth))
	args = strings.TrimSpace(sliceColumns(rest, ucommWidth, len(rest)))
	return cpuText, pid, ppid, comm, args, true
}

func remainderAfterFields(line string, count int) (string, bool) {
	i := 0
	for field := 0; field < count; field++ {
		for i < len(line) && line[i] == ' ' {
			i++
		}
		if i >= len(line) {
			return "", false
		}
		for i < len(line) && line[i] != ' ' {
			i++
		}
	}
	return line[i:], true
}

func alignLeadingColumn(line string, columns psColumns) string {
	if len(columns.order) == 0 {
		return line
	}
	firstStart := columns.starts[columns.order[0]]
	if firstStart <= 0 {
		return line
	}
	leadingSpaces := 0
	for leadingSpaces < len(line) && line[leadingSpaces] == ' ' {
		leadingSpaces++
	}
	if leadingSpaces >= firstStart {
		return line
	}
	return strings.Repeat(" ", firstStart-leadingSpaces) + line
}

func psColumnValue(line string, columns psColumns, name string) string {
	start, ok := columns.starts[name]
	if !ok || start >= len(line) {
		return ""
	}
	end := len(line)
	for _, col := range columns.order {
		next := columns.starts[col]
		if next > start && next < end {
			end = next
		}
	}
	return strings.TrimSpace(sliceColumns(line, start, end))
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
	comm = strings.TrimSpace(comm)
	argName := processTitleFromArgs(args)
	if argName != "" && (comm == "" || isGenericProcessName(comm)) {
		return fmt.Sprintf("%s (%s)", argName, pid)
	}
	if comm != "" {
		return fmt.Sprintf("%s (%s)", comm, pid)
	}
	if argName != "" {
		return fmt.Sprintf("%s (%s)", argName, pid)
	}
	if argv := strings.Fields(args); len(argv) > 0 {
		return fmt.Sprintf("%s (%s)", filepath.Base(argv[0]), pid)
	}
	return fmt.Sprintf("unknown (%s)", pid)
}

func processTitleFromArgs(args string) string {
	if strings.HasSuffix(args, "]") {
		if i := strings.LastIndex(args, "["); i != -1 {
			title := strings.TrimSpace(args[i:])
			if len(title) >= 3 {
				return title
			}
		}
	}

	argv := strings.Fields(args)
	if len(argv) == 0 {
		return ""
	}
	name := filepath.Base(argv[0])
	if isGenericProcessName(name) {
		return ""
	}
	return name
}

func isGenericProcessName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	switch name {
	case "", "bash", "bun", "bun.exe", "env", "node", "php", "puma", "python", "python3", "rackup", "rails", "ruby", "sh", "uvicorn", "zsh":
		return true
	default:
		return false
	}
}

func fetchProcesses() tickMsg {
	entries := pollProcessEntries()
	return tickMsg{entries: trackedEntries(entries)}
}

func pollProcessEntries() []rawEntry {
	var (
		wg       sync.WaitGroup
		psOut    string
		psErr    error
		portsMap map[string][]int
		panes    []tmuxPane
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		out, err := exec.Command("ps", psProcessArgs...).Output()
		psOut, psErr = string(out), err
	}()
	go func() {
		defer wg.Done()
		portsMap = fetchListeningPorts()
	}()
	go func() {
		defer wg.Done()
		panes = fetchTmuxPanes()
	}()
	wg.Wait()

	if psErr != nil {
		fmt.Fprintf(os.Stderr, "top_cpu: ps error: %v\n", psErr)
		return nil
	}
	entries := parsePS(psOut)
	services, err := readServiceRegistry(defaultServiceRegistryDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "top_cpu: service registry error: %v\n", err)
	}
	classifyServiceEntries(entries, services, panes, currentExclusions())
	for i := range entries {
		entries[i].ports = portsMap[entries[i].pid]
	}
	return entries
}

func trackedEntries(entries []rawEntry) []rawEntry {
	out := entries[:0]
	for _, e := range entries {
		if e.service != "" {
			out = append(out, e)
		}
	}
	return out
}

func pollCmd(interval time.Duration) tea.Cmd {
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return fetchProcesses()
	})
}
