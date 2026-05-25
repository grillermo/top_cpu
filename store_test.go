package main

import (
	"database/sql"
	"path/filepath"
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
		{cpu: 5, pid: "1", name: "node (1)", command: "node app.js --port 3000"},
		{cpu: 20, pid: "2", name: "ruby (2)", command: "ruby worker.rb"},
	}, now); err != nil {
		t.Fatalf("Insert first: %v", err)
	}
	if err := store.Insert([]rawEntry{
		{cpu: 7, pid: "3", name: "node (3)", command: "node app.js --port 3000"},
	}, now.Add(10*time.Second)); err != nil {
		t.Fatalf("Insert second: %v", err)
	}

	ranks, err := store.QueryProcesses(now.Add(-time.Minute), now.Add(time.Minute), "", 10, nil)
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

func TestStoreTimelineFillsMissingBuckets(t *testing.T) {
	store := openTestStore(t)
	start := time.Unix(1000, 0)
	processName := "ruby"
	id := commandID(processName)
	if err := store.Insert([]rawEntry{{cpu: 12, pid: "7", name: "ruby (7)", command: "ruby worker.rb"}}, start); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	series, err := store.QueryTimeline(start, start.Add(40*time.Second), []string{id}, 10, 4, nil)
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
		{cpu: 10, pid: "10", name: "node (10)", command: "node cluster.js --worker 1"},
		{cpu: 15, pid: "11", name: "node (11)", command: "node cluster.js --worker 2"},
	}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	ranks, err := store.QueryProcesses(now.Add(-time.Second), now.Add(time.Minute), "", 10, nil)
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

	ranks, err := store.QueryProcesses(time.Unix(900, 0), time.Unix(1100, 0), "", 10, nil)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 1 || ranks[0].ProcessName != "node" {
		t.Fatalf("expected migrated legacy process name, got %#v", ranks)
	}
}

func TestStoreExcludesProcessNamesFromWebQueries(t *testing.T) {
	store := openTestStore(t)
	now := time.Unix(4000, 0)
	if err := store.Insert([]rawEntry{
		{cpu: 50, pid: "1", name: "node (1)", command: "node server.js"},
		{cpu: 20, pid: "2", name: "ruby (2)", command: "ruby worker.rb"},
	}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	excluded := map[string]struct{}{"node": {}}

	ranks, err := store.QueryProcesses(now.Add(-time.Second), now.Add(time.Minute), "", 10, excluded)
	if err != nil {
		t.Fatalf("QueryProcesses: %v", err)
	}
	if len(ranks) != 1 || ranks[0].ProcessName != "ruby" {
		t.Fatalf("expected node excluded from process ranks, got %#v", ranks)
	}

	series, err := store.QueryTimeline(now.Add(-time.Second), now.Add(time.Minute), []string{commandID("node"), commandID("ruby")}, 10, 4, excluded)
	if err != nil {
		t.Fatalf("QueryTimeline: %v", err)
	}
	if len(series) != 1 || series[0].ProcessName != "ruby" {
		t.Fatalf("expected node excluded from timeline, got %#v", series)
	}
}
