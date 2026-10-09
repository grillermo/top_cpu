package main

import (
	"bufio"
	"errors"
	"os"
	"strings"
	"sync"
)

// activeExclusions is the exclusion set the background recorder samples with.
// The TUI owns the authoritative copy in model.excluded and republishes here on
// every F1, so recorded service CPU and the on-screen list agree.
var activeExclusions struct {
	mu  sync.RWMutex
	set map[string]struct{}
}

func setActiveExclusions(excluded map[string]struct{}) {
	activeExclusions.mu.Lock()
	defer activeExclusions.mu.Unlock()
	activeExclusions.set = excluded
}

func currentExclusions() map[string]struct{} {
	activeExclusions.mu.RLock()
	defer activeExclusions.mu.RUnlock()
	return activeExclusions.set
}

// nameExcluded matches either the full "name (pid)" display form or the bare
// process name, mirroring how loadExclusions normalizes what it reads.
func nameExcluded(displayName string, excluded map[string]struct{}) bool {
	if len(excluded) == 0 {
		return false
	}
	if _, ok := excluded[displayName]; ok {
		return true
	}
	_, ok := excluded[processNameWithoutPID(displayName)]
	return ok
}

func loadExclusions(path string) (map[string]struct{}, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]struct{}), nil
		}
		return nil, err
	}
	defer f.Close()

	excluded := make(map[string]struct{})
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		name := strings.TrimSpace(scanner.Text())
		if name != "" {
			excluded[processNameWithoutPID(name)] = struct{}{}
		}
	}
	return excluded, scanner.Err()
}

func appendExclusion(path string, name string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(name + "\n")
	return err
}
