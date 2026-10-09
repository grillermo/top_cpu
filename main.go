package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const excludedFilePath = "./top_cpu_excluded.txt"

func main() {
	dbFlag := flag.String("db", "", "path to SQLite database")
	webPort := flag.Int("p", 8080, "web dashboard port")
	webHost := flag.String("h", "0.0.0.0", "web dashboard binding address")
	flag.Parse()

	dbPath := *dbFlag
	if dbPath == "" {
		var err error
		dbPath, err = defaultDBPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: resolve db path: %v\n", err)
			os.Exit(1)
		}
	}

	store, err := OpenStore(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: open database: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	// Exclusions must be published before the recorder starts: it samples
	// immediately, and excluded processes must not be booked against a service.
	excluded, err := loadExclusions(excludedFilePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not load exclusions: %v\n", err)
		excluded = make(map[string]struct{})
	}
	setActiveExclusions(excluded)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startRecorder(ctx, store)

	server, err := startWebServer(store, *webHost, *webPort)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: start web server on %s:%d: %v\n", *webHost, *webPort, err)
		os.Exit(1)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	m := newModel(excluded, excludedFilePath)
	m.webURL = server.URL()
	m.dbPath = dbPath
	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	stop()
}
