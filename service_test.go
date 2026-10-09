package main

import (
	"os"
	"path/filepath"
	"testing"
)

func alwaysAlive(int) bool { return true }
func neverAlive(int) bool  { return false }

func TestReadServiceRegistrySkipsMalformedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "readitsoon.env"), []byte("service=readitsoon\nroot=/Users/grillermo/c/readitsoon\ntmux_session=readitsoon\nwrapper_pid=100\nstarted_at=2026-05-26T14:30:00-06:00\n"), 0o644); err != nil {
		t.Fatalf("write valid registry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.env"), []byte("service=bad\nroot=/tmp/bad\nwrapper_pid=not-a-pid\n"), 0o644); err != nil {
		t.Fatalf("write invalid registry: %v", err)
	}

	services, err := readServiceRegistryWith(dir, alwaysAlive)
	if err != nil {
		t.Fatalf("readServiceRegistry: %v", err)
	}
	if len(services) != 1 {
		t.Fatalf("expected one valid service, got %#v", services)
	}
	if services[0].Service != "readitsoon" || services[0].WrapperPID != "100" {
		t.Fatalf("unexpected service descriptor: %#v", services[0])
	}
	if !services[0].WrapperAlive {
		t.Fatalf("expected live wrapper to be marked alive: %#v", services[0])
	}
}

func TestReadServiceRegistryMarksDeadWrappers(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "comunidad-antesis.env"), []byte("service=comunidad-antesis\nroot=/Users/grillermo/c/comunidad-antesis\ntmux_session=comunidad-antesis\nwrapper_pid=1977\n"), 0o644); err != nil {
		t.Fatalf("write registry: %v", err)
	}

	services, err := readServiceRegistryWith(dir, neverAlive)
	if err != nil {
		t.Fatalf("readServiceRegistry: %v", err)
	}
	// The descriptor is kept so the tmux fallback can still claim the service's
	// processes; only the stale PID is disarmed.
	if len(services) != 1 {
		t.Fatalf("expected the descriptor to survive, got %#v", services)
	}
	if services[0].WrapperAlive {
		t.Fatalf("expected dead wrapper to be marked dead: %#v", services[0])
	}
}

func TestClassifyServiceEntriesByWrapperAncestry(t *testing.T) {
	entries := []rawEntry{
		{pid: "100", ppid: "1", name: "readitsoon (100)"},
		{pid: "101", ppid: "100", name: "[readitsoon-puma] (101)"},
		{pid: "102", ppid: "101", name: "ruby (102)"},
		{pid: "200", ppid: "1", name: "node (200)"},
	}
	services := []serviceDescriptor{{Service: "readitsoon", Root: "/Users/grillermo/c/readitsoon", WrapperPID: "100", WrapperAlive: true}}

	classifyServiceEntries(entries, services, nil, nil)

	if entries[1].service != "readitsoon" || entries[1].serviceReason != serviceDescendantReason || entries[1].role != "puma" {
		t.Fatalf("expected child to be classified with role, got %#v", entries[1])
	}
	if entries[2].service != "readitsoon" {
		t.Fatalf("expected grandchild to be classified, got %#v", entries[2])
	}
	if entries[3].service != "" {
		t.Fatalf("unrelated process should not be classified: %#v", entries[3])
	}
}

func TestClassifyServiceEntriesIgnoresDeadWrapperPID(t *testing.T) {
	// PID 100 was recycled by an unrelated process after the wrapper exited.
	entries := []rawEntry{
		{pid: "100", ppid: "1", name: "Spotify (100)"},
		{pid: "101", ppid: "100", name: "Spotify Helper (101)"},
	}
	services := []serviceDescriptor{{Service: "readitsoon", Root: "/Users/grillermo/c/readitsoon", WrapperPID: "100", WrapperAlive: false}}

	classifyServiceEntries(entries, services, nil, nil)

	for _, e := range entries {
		if e.service != "" {
			t.Fatalf("dead wrapper PID must not claim processes: %#v", e)
		}
	}
}

func TestClassifyServiceEntriesByTmuxSession(t *testing.T) {
	// comunidad-antesis: the wrapper exec'd a deploy script that started the
	// real workload in its own tmux session and exited, so nothing descends
	// from wrapper_pid and the panes hang off the tmux server instead.
	entries := []rawEntry{
		{pid: "1135", ppid: "1", name: "tmux (1135)"},
		{pid: "20133", ppid: "1135", name: "puma (20133)"},
		{pid: "20168", ppid: "20133", name: "comunidad-antesis-worker (20168)"},
		{pid: "20053", ppid: "1135", name: "node (20053)"},
		{pid: "30000", ppid: "1135", name: "irrelevant (30000)"},
	}
	services := []serviceDescriptor{{
		Service:     "comunidad-antesis",
		Root:        "/Users/grillermo/c/comunidad-antesis",
		TmuxSession: "comunidad-antesis",
		WrapperPID:  "1977",
	}}
	panes := []tmuxPane{
		{PID: "20133", Session: "comunidad-antesis"},
		{PID: "20053", Session: "comunidad-antesis"},
		{PID: "30000", Session: "claude-retry-19254-1786853766747"},
	}

	classifyServiceEntries(entries, services, panes, nil)

	if entries[1].service != "comunidad-antesis" || entries[1].serviceReason != serviceTmuxReason {
		t.Fatalf("expected pane process to be classified via tmux, got %#v", entries[1])
	}
	if entries[2].service != "comunidad-antesis" || entries[2].role != "worker" {
		t.Fatalf("expected pane descendant to be classified with role, got %#v", entries[2])
	}
	if entries[3].service != "comunidad-antesis" {
		t.Fatalf("expected ssr pane to be classified, got %#v", entries[3])
	}
	if entries[4].service != "" {
		t.Fatalf("unregistered session must not be classified: %#v", entries[4])
	}
	if entries[0].service != "" {
		t.Fatalf("tmux server itself must not be classified: %#v", entries[0])
	}
}

func TestClassifyServiceEntriesFallsBackToServiceNameSession(t *testing.T) {
	entries := []rawEntry{{pid: "20133", ppid: "1", name: "puma (20133)"}}
	services := []serviceDescriptor{{Service: "torlink", Root: "/Users/grillermo/c/torlink", WrapperPID: "2039"}}
	panes := []tmuxPane{{PID: "20133", Session: "torlink"}}

	classifyServiceEntries(entries, services, panes, nil)

	if entries[0].service != "torlink" {
		t.Fatalf("expected session name to fall back to service name, got %#v", entries[0])
	}
}

func TestClassifyServiceEntriesPrunesExcludedSubtree(t *testing.T) {
	// An agent session shares the service's tmux session; neither it nor its
	// children may be booked against the service.
	entries := []rawEntry{
		{pid: "19612", ppid: "1135", name: "claude (19612)"},
		{pid: "19700", ppid: "19612", name: "node (19700)"},
		{pid: "20133", ppid: "1135", name: "puma (20133)"},
	}
	services := []serviceDescriptor{{
		Service:     "comunidad-antesis",
		Root:        "/Users/grillermo/c/comunidad-antesis",
		TmuxSession: "comunidad-antesis",
		WrapperPID:  "1977",
	}}
	panes := []tmuxPane{
		{PID: "19612", Session: "comunidad-antesis"},
		{PID: "20133", Session: "comunidad-antesis"},
	}
	excluded := map[string]struct{}{"claude": {}}

	classifyServiceEntries(entries, services, panes, excluded)

	if entries[0].service != "" {
		t.Fatalf("excluded process must not be classified: %#v", entries[0])
	}
	if entries[1].service != "" {
		t.Fatalf("child of excluded process must not be classified: %#v", entries[1])
	}
	if entries[2].service != "comunidad-antesis" {
		t.Fatalf("real service process should still be classified: %#v", entries[2])
	}
}

func TestClassifyServiceEntriesPrunesExcludedUnderWrapper(t *testing.T) {
	entries := []rawEntry{
		{pid: "100", ppid: "1", name: "readitsoon (100)"},
		{pid: "101", ppid: "100", name: "claude (101)"},
		{pid: "102", ppid: "101", name: "node (102)"},
	}
	services := []serviceDescriptor{{Service: "readitsoon", Root: "/Users/grillermo/c/readitsoon", WrapperPID: "100", WrapperAlive: true}}

	classifyServiceEntries(entries, services, nil, map[string]struct{}{"claude": {}})

	if entries[1].service != "" || entries[2].service != "" {
		t.Fatalf("excluded subtree must be pruned under a wrapper too: %#v", entries[1:])
	}
	if entries[0].service != "readitsoon" {
		t.Fatalf("wrapper process itself should still classify: %#v", entries[0])
	}
}

func TestParseTmuxPanes(t *testing.T) {
	output := "1185 auto-email-classifier\n20133 comunidad-antesis\n36802 claude-retry-36785\n\nnot-a-pid session\n1911 top_cpu\n"

	panes := parseTmuxPanes(output)

	if len(panes) != 4 {
		t.Fatalf("expected 4 panes, got %#v", panes)
	}
	if panes[1] != (tmuxPane{PID: "20133", Session: "comunidad-antesis"}) {
		t.Fatalf("unexpected pane: %#v", panes[1])
	}
}

func TestParseTmuxPanesKeepsSessionNamesWithSpaces(t *testing.T) {
	panes := parseTmuxPanes("4242 my service session\n")

	if len(panes) != 1 || panes[0].Session != "my service session" {
		t.Fatalf("expected session name with spaces preserved, got %#v", panes)
	}
}

func TestRoleFromProcessName(t *testing.T) {
	if got := roleFromProcessName("readitsoon", "readitsoon-puma (101)"); got != "puma" {
		t.Fatalf("expected puma role, got %q", got)
	}
	if got := roleFromProcessName("readitsoon", "ruby (102)"); got != "ruby" {
		t.Fatalf("expected ruby fallback role, got %q", got)
	}
}
