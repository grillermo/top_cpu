package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadServiceRegistrySkipsMalformedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "readitsoon.env"), []byte("service=readitsoon\nroot=/Users/grillermo/c/readitsoon\ntmux_session=readitsoon\nwrapper_pid=100\nstarted_at=2026-05-26T14:30:00-06:00\n"), 0o644); err != nil {
		t.Fatalf("write valid registry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.env"), []byte("service=bad\nroot=/tmp/bad\nwrapper_pid=not-a-pid\n"), 0o644); err != nil {
		t.Fatalf("write invalid registry: %v", err)
	}

	services, err := readServiceRegistry(dir)
	if err != nil {
		t.Fatalf("readServiceRegistry: %v", err)
	}
	if len(services) != 1 {
		t.Fatalf("expected one valid service, got %#v", services)
	}
	if services[0].Service != "readitsoon" || services[0].WrapperPID != "100" {
		t.Fatalf("unexpected service descriptor: %#v", services[0])
	}
}

func TestClassifyServiceEntriesByWrapperAncestry(t *testing.T) {
	entries := []rawEntry{
		{pid: "100", ppid: "1", name: "readitsoon (100)"},
		{pid: "101", ppid: "100", name: "[readitsoon-puma] (101)"},
		{pid: "102", ppid: "101", name: "ruby (102)"},
		{pid: "200", ppid: "1", name: "node (200)"},
	}
	services := []serviceDescriptor{{Service: "readitsoon", Root: "/Users/grillermo/c/readitsoon", WrapperPID: "100"}}

	classifyServiceEntries(entries, services)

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

func TestRoleFromProcessName(t *testing.T) {
	if got := roleFromProcessName("readitsoon", "readitsoon-puma (101)"); got != "puma" {
		t.Fatalf("expected puma role, got %q", got)
	}
	if got := roleFromProcessName("readitsoon", "ruby (102)"); got != "ruby" {
		t.Fatalf("expected ruby fallback role, got %q", got)
	}
}
