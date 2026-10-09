package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	serviceDescendantReason = "service-descendant"
	serviceTmuxReason       = "tmux-session"
)

// tmuxPaneFormat lists every pane on the server as "<pane_pid> <session_name>".
// pane_pid comes first because session names may contain spaces.
const tmuxPaneFormat = "#{pane_pid} #{session_name}"

type serviceDescriptor struct {
	Service     string
	Root        string
	TmuxSession string
	WrapperPID  string
	// WrapperAlive reports whether WrapperPID still exists. Wrappers that exec
	// a deploy script (rather than the long-lived server) exit as soon as the
	// deploy finishes, and top-cpu-service-wrapper's EXIT trap never fires
	// because it execs, so dead PIDs linger in the registry indefinitely. Once
	// the OS recycles such a PID, matching against it would misattribute an
	// unrelated process, so ancestry matching ignores dead wrappers.
	WrapperAlive bool
	StartedAt    time.Time
}

// tmuxPane maps a tmux pane's root process to the session that owns it.
type tmuxPane struct {
	PID     string
	Session string
}

func defaultServiceRegistryDir() string {
	if dir := os.Getenv("TOP_CPU_SERVICE_REGISTRY"); dir != "" {
		return dir
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "top_cpu", "services")
}

func readServiceRegistry(dir string) ([]serviceDescriptor, error) {
	return readServiceRegistryWith(dir, processAlive)
}

func readServiceRegistryWith(dir string, alive func(pid int) bool) ([]serviceDescriptor, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	services := make([]serviceDescriptor, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".env" {
			continue
		}
		service, err := parseServiceRegistryFile(filepath.Join(dir, entry.Name()))
		if err != nil || !service.valid() {
			continue
		}
		pid, _ := strconv.Atoi(service.WrapperPID)
		service.WrapperAlive = alive(pid)
		services = append(services, service)
	}
	return services, nil
}

// processAlive reports whether pid names a live process. Signal 0 performs the
// existence check without delivering anything; EPERM means the process exists
// but belongs to somebody else.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func parseServiceRegistryFile(path string) (serviceDescriptor, error) {
	f, err := os.Open(path)
	if err != nil {
		return serviceDescriptor{}, err
	}
	defer f.Close()

	values := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		values[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if err := scanner.Err(); err != nil {
		return serviceDescriptor{}, err
	}

	startedAt, _ := time.Parse(time.RFC3339, values["started_at"])
	return serviceDescriptor{
		Service:     values["service"],
		Root:        values["root"],
		TmuxSession: values["tmux_session"],
		WrapperPID:  values["wrapper_pid"],
		StartedAt:   startedAt,
	}, nil
}

func (s serviceDescriptor) valid() bool {
	if strings.TrimSpace(s.Service) == "" || strings.TrimSpace(s.Root) == "" || strings.TrimSpace(s.WrapperPID) == "" {
		return false
	}
	_, err := strconv.Atoi(s.WrapperPID)
	return err == nil
}

// session is the tmux session a service's processes live in: the registry's
// tmux_session when the wrapper recorded one, otherwise the service name.
func (s serviceDescriptor) session() string {
	if name := strings.TrimSpace(s.TmuxSession); name != "" {
		return name
	}
	return strings.TrimSpace(s.Service)
}

func fetchTmuxPanes() []tmuxPane {
	out, err := exec.Command("tmux", "list-panes", "-a", "-F", tmuxPaneFormat).Output()
	if err != nil {
		// No tmux server, or tmux not installed: ancestry matching still works.
		return nil
	}
	return parseTmuxPanes(string(out))
}

func parseTmuxPanes(output string) []tmuxPane {
	var panes []tmuxPane
	for _, line := range strings.Split(output, "\n") {
		pid, session, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		session = strings.TrimSpace(session)
		if session == "" {
			continue
		}
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		panes = append(panes, tmuxPane{PID: pid, Session: session})
	}
	return panes
}

func classifyServiceEntries(entries []rawEntry, services []serviceDescriptor, panes []tmuxPane, excluded map[string]struct{}) {
	if len(entries) == 0 || len(services) == 0 {
		return
	}
	byPID := make(map[string]rawEntry, len(entries))
	for _, e := range entries {
		if e.pid != "" {
			byPID[e.pid] = e
		}
	}
	paneSession := make(map[string]string, len(panes))
	for _, pane := range panes {
		paneSession[pane.PID] = pane.Session
	}
	// Only sessions belonging to a registered service can claim processes, so
	// unrelated sessions (editors, agent runs) never match.
	serviceBySession := make(map[string]serviceDescriptor, len(services))
	for _, service := range services {
		if name := service.session(); name != "" {
			if _, taken := serviceBySession[name]; !taken {
				serviceBySession[name] = service
			}
		}
	}

	index := serviceIndex{
		byPID:            byPID,
		services:         services,
		paneSession:      paneSession,
		serviceBySession: serviceBySession,
		excluded:         excluded,
	}
	for i := range entries {
		service, reason, ok := index.lookup(entries[i].pid)
		if !ok {
			continue
		}
		entries[i].service = service.Service
		entries[i].serviceRoot = service.Root
		entries[i].serviceReason = reason
		entries[i].role = roleFromProcessName(service.Service, entries[i].name)
	}
}

type serviceIndex struct {
	byPID            map[string]rawEntry
	services         []serviceDescriptor
	paneSession      map[string]string
	serviceBySession map[string]serviceDescriptor
	excluded         map[string]struct{}
}

// lookup walks the PPID chain upward looking for something that identifies a
// service: first a live wrapper PID, then a tmux pane owned by a service's
// session. An excluded process prunes its whole subtree, so agent or editor
// panes sharing a service's session do not get booked against it.
func (idx serviceIndex) lookup(pid string) (serviceDescriptor, string, bool) {
	seen := make(map[string]struct{})
	for pid != "" {
		if _, ok := seen[pid]; ok {
			return serviceDescriptor{}, "", false
		}
		seen[pid] = struct{}{}

		entry, hasEntry := idx.byPID[pid]
		if hasEntry && nameExcluded(entry.name, idx.excluded) {
			return serviceDescriptor{}, "", false
		}
		for _, service := range idx.services {
			if service.WrapperAlive && pid == service.WrapperPID {
				return service, serviceDescendantReason, true
			}
		}
		if session, ok := idx.paneSession[pid]; ok {
			if service, ok := idx.serviceBySession[session]; ok {
				return service, serviceTmuxReason, true
			}
		}
		if !hasEntry || entry.ppid == "" || entry.ppid == pid {
			return serviceDescriptor{}, "", false
		}
		pid = entry.ppid
	}
	return serviceDescriptor{}, "", false
}

func roleFromProcessName(service, displayName string) string {
	name := processNameWithoutPID(displayName)
	name = strings.TrimPrefix(strings.TrimSuffix(name, "]"), "[")
	if strings.HasPrefix(name, service+"-") {
		return strings.TrimPrefix(name, service+"-")
	}
	if name == service {
		return ""
	}
	return name
}
