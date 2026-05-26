package main

import (
	"fmt"
	"testing"
)

const psHeader = " %CPU   PID UCOMM            ARGS"

func psOutput(lines ...string) string {
	output := psHeader
	for _, line := range lines {
		output += "\n" + line
	}
	return output
}

func psLine(cpu float64, pid, ucomm, args string) string {
	return fmt.Sprintf("%5.1f %5s %-16s %s", cpu, pid, ucomm, args)
}

func TestParsePSNormalOutput(t *testing.T) {
	input := psOutput(
		psLine(1.5, "101", "firefox", "firefox"),
		psLine(23.4, "202", "node", "node server.js"),
		psLine(0.0, "303", "ps", "/usr/bin/ps -eo %cpu,pid,ucomm,args"),
	)

	entries := parsePS(input)

	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if entries[0].cpu != 1.5 || entries[0].name != "firefox (101)" || entries[0].pid != "101" {
		t.Errorf("entry 0: got cpu=%v name=%q pid=%q, want cpu=1.5 name=\"firefox (101)\" pid=\"101\"", entries[0].cpu, entries[0].name, entries[0].pid)
	}
	if entries[1].cpu != 23.4 || entries[1].name != "node (202)" || entries[1].pid != "202" {
		t.Errorf("entry 1: got cpu=%v name=%q pid=%q, want cpu=23.4 name=\"node (202)\" pid=\"202\"", entries[1].cpu, entries[1].name, entries[1].pid)
	}
	if entries[1].command != "node server.js" {
		t.Errorf("entry 1: expected command %q, got %q", "node server.js", entries[1].command)
	}
	if entries[2].cpu != 0.0 || entries[2].name != "ps (303)" || entries[2].pid != "303" {
		t.Errorf("entry 2: got cpu=%v name=%q pid=%q, want cpu=0.0 name=\"ps (303)\" pid=\"303\"", entries[2].cpu, entries[2].name, entries[2].pid)
	}
}

func TestParsePSUsesCustomArgTitleBeforeGenericUcomm(t *testing.T) {
	input := psOutput(psLine(10.0, "42", "python3", "my_worker script.py --flag"))

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "my_worker (42)" {
		t.Errorf("expected \"my_worker (42)\", got %q", entries[0].name)
	}
}

func TestParsePSParsesUcommWithSpaces(t *testing.T) {
	command := "/Applications/BlockBlock Helper.app/Contents/MacOS/BlockBlock Helper"
	input := psOutput(psLine(15.0, "99", "BlockBlock Helpe", command))

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "BlockBlock Helpe (99)" {
		t.Errorf("expected \"BlockBlock Helpe (99)\", got %q", entries[0].name)
	}
	if entries[0].command != command {
		t.Errorf("expected command %q, got %q", command, entries[0].command)
	}
}

func TestParsePSFallsBackToArgv0BasenameWithoutUcomm(t *testing.T) {
	input := `%CPU   PID ARGS
 15.0   99 /usr/local/bin/python3 script.py`

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "python3 (99)" {
		t.Errorf("expected \"python3 (99)\", got %q", entries[0].name)
	}
}

func TestParsePSHeaderOnly(t *testing.T) {
	entries := parsePS(psHeader + "\n")
	if len(entries) != 0 {
		t.Errorf("expected 0 entries for header-only output, got %d", len(entries))
	}
}

func TestParsePSEmpty(t *testing.T) {
	entries := parsePS("")
	if len(entries) != 0 {
		t.Errorf("expected 0 entries for empty output, got %d", len(entries))
	}
}

func TestParsePSSkipsMalformedLines(t *testing.T) {
	input := psOutput(
		fmt.Sprintf("%5s %5s %-16s %s", "bad", "101", "firefox", "firefox"),
		psLine(10.0, "202", "node", "node server.js"),
	)

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 valid entry, got %d", len(entries))
	}
	if entries[0].name != "node (202)" {
		t.Errorf("expected \"node (202)\", got %q", entries[0].name)
	}
}

func TestParsePSUsesSetProcTitleOverGenericUcomm(t *testing.T) {
	input := psOutput(psLine(0.0, "555", "ruby", "puma 7.2.0 (tcp://0.0.0.0:3001) [auto-email-classifier]"))

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "[auto-email-classifier] (555)" {
		t.Errorf("expected \"[auto-email-classifier] (555)\", got %q", entries[0].name)
	}
}

func TestParsePSParsesPPIDFromAxOutput(t *testing.T) {
	input := "  PID  PPID  %CPU UCOMM            ARGS\n" +
		"  202   101   2.5 ruby             puma 7.2.0 [readitsoon-puma]"

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].pid != "202" || entries[0].ppid != "101" || entries[0].cpu != 2.5 {
		t.Fatalf("unexpected parsed entry: %#v", entries[0])
	}
	if entries[0].name != "[readitsoon-puma] (202)" {
		t.Fatalf("expected setproctitle display name, got %q", entries[0].name)
	}
}

func TestParsePSParsesFullWidthPIDFromAxOutput(t *testing.T) {
	input := "  PID  PPID  %CPU UCOMM            ARGS\n" +
		"67658 67657   0.0 php              kimai-web -S localhost:8001 -t public/"

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].pid != "67658" || entries[0].ppid != "67657" || entries[0].cpu != 0 {
		t.Fatalf("unexpected parsed entry: %#v", entries[0])
	}
	if entries[0].name != "kimai-web (67658)" {
		t.Fatalf("expected exec alias display name, got %q", entries[0].name)
	}
}

func TestParsePSFallsBackToSetProcTitleWhenNoUcomm(t *testing.T) {
	input := `%CPU   PID ARGS
  0.0  555 puma 7.2.0 (tcp://0.0.0.0:3001) [auto-email-classifier]`

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "[auto-email-classifier] (555)" {
		t.Errorf("expected \"[auto-email-classifier] (555)\", got %q", entries[0].name)
	}
}

func TestParsePSFallsBackToSetProcTitleWithSpacesWhenNoUcomm(t *testing.T) {
	input := `%CPU   PID ARGS
  0.0  777 ruby worker.rb [stress test]`

	entries := parsePS(input)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].name != "[stress test] (777)" {
		t.Errorf("expected \"[stress test] (777)\", got %q", entries[0].name)
	}
}
