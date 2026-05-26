package main

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestCommandIDStable(t *testing.T) {
	a := commandID("node server.js")
	b := commandID("node server.js")
	c := commandID("node worker.js")
	if a == "" || a != b {
		t.Fatalf("expected stable non-empty command ID")
	}
	if a == c {
		t.Fatalf("different commands should not share IDs")
	}
}

func TestStoreRanksByProcessName(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(1000, 0)
	if err := store.Insert([]rawEntry{
		{cpu: 5, pid: "1", name: "node (1)", command: "node app.js --port 3000", service: "web", serviceReason: serviceDescendantReason},
		{cpu: 20, pid: "2", name: "ruby (2)", command: "ruby worker.rb", service: "jobs", serviceReason: serviceDescendantReason},
	}, now); err != nil {
		t.Fatalf("Insert first: %v", err)
	}
	if err := store.Insert([]rawEntry{
		{cpu: 7, pid: "3", name: "node (3)", command: "node app.js --port 3000", service: "web", serviceReason: serviceDescendantReason},
	}, now.Add(10*time.Second)); err != nil {
		t.Fatalf("Insert second: %v", err)
	}

	ranks, err := store.QueryProcesses(now.Add(-time.Minute), now.Add(time.Minute), "", "", 10, nil)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 2 {
		t.Fatalf("expected two process ranks, got %d", len(ranks))
	}
	if ranks[0].ProcessName != "ruby" {
		t.Fatalf("expected ruby first by total CPU, got %q", ranks[0].ProcessName)
	}
	if ranks[1].ProcessName != "node" {
		t.Fatalf("expected node second, got %q", ranks[1].ProcessName)
	}
}

func TestStoreQueryProcessesZeroLimitReturnsAll(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(1200, 0)
	entries := make([]rawEntry, 0, 125)
	for i := 0; i < 125; i++ {
		name := "proc-" + strconv.Itoa(i)
		entries = append(entries, rawEntry{
			cpu:           float64(i + 1),
			pid:           strconv.Itoa(i + 1),
			name:          name + " (" + strconv.Itoa(i+1) + ")",
			command:       name,
			service:       "web",
			serviceReason: serviceDescendantReason,
		})
	}
	if err := store.Insert(entries, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	ranks, err := store.QueryProcesses(now.Add(-time.Second), now.Add(time.Minute), "", "", 0, nil)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != len(entries) {
		t.Fatalf("expected all process ranks, got %d want %d", len(ranks), len(entries))
	}
}

func TestStoreTimelineFillsMissingBuckets(t *testing.T) {
	store := openTestStore(t)
	start := time.Unix(1000, 0)
	processName := "ruby"
	id := commandID(processName)
	if err := store.Insert([]rawEntry{{cpu: 12, pid: "7", name: "ruby (7)", command: "ruby worker.rb", service: "jobs", serviceReason: serviceDescendantReason}}, start); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	series, err := store.QueryTimeline(start, start.Add(40*time.Second), []string{id}, "jobs", 10, 4, nil)
	if err != nil {
		t.Fatalf("QueryTimeline: %v", err)
	}
	if len(series) != 1 || len(series[0].Points) != 4 {
		t.Fatalf("expected one 4-point series, got %#v", series)
	}
	if series[0].Points[0].AvgCPU != 12 {
		t.Fatalf("expected first bucket avg 12, got %v", series[0].Points[0].AvgCPU)
	}
	for i := 1; i < 4; i++ {
		if series[0].Points[i].AvgCPU != 0 {
			t.Fatalf("expected missing bucket %d to be zero, got %v", i, series[0].Points[i].AvgCPU)
		}
	}
}

func TestStoreAggregatesSameProcessNameAcrossPIDs(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(3000, 0)
	if err := store.Insert([]rawEntry{
		{cpu: 10, pid: "10", name: "node (10)", command: "node cluster.js --worker 1", service: "web", serviceReason: serviceDescendantReason},
		{cpu: 15, pid: "11", name: "node (11)", command: "node cluster.js --worker 2", service: "web", serviceReason: serviceDescendantReason},
	}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	ranks, err := store.QueryProcesses(now.Add(-time.Second), now.Add(time.Minute), "", "", 10, nil)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 1 {
		t.Fatalf("expected one process rank, got %d", len(ranks))
	}
	if ranks[0].AvgCPU != 25 || ranks[0].PeakCPU != 25 {
		t.Fatalf("expected aggregated CPU 25, got avg=%v peak=%v", ranks[0].AvgCPU, ranks[0].PeakCPU)
	}
}

func TestStoreRanksAndChartsServices(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(3500, 0)
	if err := store.Insert([]rawEntry{
		{cpu: 10, pid: "10", name: "node (10)", command: "node app.js", service: "web", serviceReason: serviceDescendantReason},
		{cpu: 30, pid: "11", name: "ruby (11)", command: "ruby jobs.rb", service: "jobs", serviceReason: serviceDescendantReason},
	}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	services, err := store.QueryServices(now.Add(-time.Second), now.Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("QueryServices: %v", err)
	}
	if len(services) != 2 || services[0].Service != "jobs" {
		t.Fatalf("expected jobs service first, got %#v", services)
	}

	series, err := store.QueryServiceTimeline(now.Add(-time.Second), now.Add(time.Minute), 10, 4)
	if err != nil {
		t.Fatalf("QueryServiceTimeline: %v", err)
	}
	if len(series) != 2 || series[0].Service != "jobs" {
		t.Fatalf("expected jobs service timeline first, got %#v", series)
	}
}

func TestOpenStoreMigratesLegacyProcessNameSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE cpu_samples (
			process_name TEXT NOT NULL,
			cpu_pct REAL NOT NULL,
			recorded_at INTEGER NOT NULL
		);
		INSERT INTO cpu_samples (process_name, cpu_pct, recorded_at)
		VALUES ('node (123)', 9.5, 1000);
	`); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore should migrate legacy schema: %v", err)
	}
	defer store.Close()

	ranks, err := store.QueryProcesses(time.Unix(900, 0), time.Unix(1100, 0), "", "", 10, nil)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 0 {
		t.Fatalf("expected migrated legacy row to remain hidden from service-first default, got %#v", ranks)
	}
}

func TestStoreExcludesProcessNamesFromWebQueries(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(4000, 0)
	if err := store.Insert([]rawEntry{
		{cpu: 50, pid: "1", name: "node (1)", command: "node server.js", service: "web", serviceReason: serviceDescendantReason},
		{cpu: 20, pid: "2", name: "ruby (2)", command: "ruby worker.rb", service: "jobs", serviceReason: serviceDescendantReason},
	}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	excluded := map[string]struct{}{"node": {}}

	ranks, err := store.QueryProcesses(now.Add(-time.Second), now.Add(time.Minute), "", "", 10, excluded)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 1 || ranks[0].ProcessName != "ruby" {
		t.Fatalf("expected node excluded from process ranks, got %#v", ranks)
	}

	series, err := store.QueryTimeline(now.Add(-time.Second), now.Add(time.Minute), []string{commandID("node"), commandID("ruby")}, "", 10, 4, excluded)
	if err != nil {
		t.Fatalf("QueryTimeline: %v", err)
	}
	if len(series) != 1 || series[0].ProcessName != "ruby" {
		t.Fatalf("expected node excluded from timeline, got %#v", series)
	}
}
