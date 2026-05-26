package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestHandleTimelineDefaultsToTopCommands(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	now := time.Unix(2000, 0).UTC()
	if err := store.Insert([]rawEntry{{cpu: 33, pid: "1", command: "python job.py", service: "jobs", serviceReason: serviceDescendantReason}}, now); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/timeline?start="+now.Add(-time.Second).Format(time.RFC3339)+"&end="+now.Add(time.Minute).Format(time.RFC3339), nil)
	rec := httptest.NewRecorder()
	if err := handleTimeline(store)(e.NewContext(req, rec)); err != nil {
		t.Fatalf("handleTimeline: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !contains(body, "python job.py") {
		t.Fatalf("expected command in response, got %s", body)
	}
}

func TestHandleProcessesDefaultsToAllProcesses(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	now := time.Unix(3000, 0).UTC()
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

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/processes?start="+now.Add(-time.Second).Format(time.RFC3339)+"&end="+now.Add(time.Minute).Format(time.RFC3339), nil)
	rec := httptest.NewRecorder()
	if err := handleProcesses(store)(e.NewContext(req, rec)); err != nil {
		t.Fatalf("handleProcesses: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !contains(body, `"proc-0"`) || !contains(body, `"proc-124"`) {
		t.Fatalf("expected first and last processes in response, got %s", body)
	}
}
