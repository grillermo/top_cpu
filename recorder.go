package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

const (
	recorderInterval = sampleIntervalSeconds * time.Second
	purgeInterval    = time.Hour
	retentionWindow  = 30 * 24 * time.Hour
)

func startRecorder(ctx context.Context, store *Store) {
	go func() {
		if err := recordOnce(store); err != nil {
			fmt.Fprintf(os.Stderr, "top_cpu recorder: %v\n", err)
		}

		pollTick := time.NewTicker(recorderInterval)
		defer pollTick.Stop()
		purgeTick := time.NewTicker(purgeInterval)
		defer purgeTick.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-pollTick.C:
				if err := recordOnce(store); err != nil {
					fmt.Fprintf(os.Stderr, "top_cpu recorder: %v\n", err)
				}
			case <-purgeTick.C:
				if err := store.Purge(time.Now().Add(-retentionWindow)); err != nil {
					fmt.Fprintf(os.Stderr, "top_cpu recorder purge: %v\n", err)
				}
			}
		}
	}()
}

func recordOnce(store *Store) error {
	out, err := exec.Command("ps", "-eo", "%cpu,pid,args").Output()
	if err != nil {
		return fmt.Errorf("ps: %w", err)
	}
	return store.Insert(parsePS(string(out)), time.Now())
}
