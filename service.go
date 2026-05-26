package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const serviceDescendantReason = "service-descendant"

type serviceDescriptor struct {
	Service     string
	Root        string
	TmuxSession string
	WrapperPID  string
	StartedAt   time.Time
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
		services = append(services, service)
	}
	return services, nil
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

func classifyServiceEntries(entries []rawEntry, services []serviceDescriptor) {
	if len(entries) == 0 || len(services) == 0 {
		return
	}
	byPID := make(map[string]rawEntry, len(entries))
	for _, e := range entries {
		if e.pid != "" {
			byPID[e.pid] = e
		}
	}
	for i := range entries {
		service, ok := serviceForPID(entries[i].pid, byPID, services)
		if !ok {
			continue
		}
		entries[i].service = service.Service
		entries[i].serviceRoot = service.Root
		entries[i].serviceReason = serviceDescendantReason
		entries[i].role = roleFromProcessName(service.Service, entries[i].name)
	}
}

func serviceForPID(pid string, byPID map[string]rawEntry, services []serviceDescriptor) (serviceDescriptor, bool) {
	seen := make(map[string]struct{})
	for pid != "" {
		if _, ok := seen[pid]; ok {
			return serviceDescriptor{}, false
		}
		seen[pid] = struct{}{}
		for _, service := range services {
			if pid == service.WrapperPID {
				return service, true
			}
		}
		entry, ok := byPID[pid]
		if !ok || entry.ppid == "" || entry.ppid == pid {
			return serviceDescriptor{}, false
		}
		pid = entry.ppid
	}
	return serviceDescriptor{}, false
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
