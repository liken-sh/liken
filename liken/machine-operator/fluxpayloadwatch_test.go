package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/kubernetes/watch"
)

func TestFluxPayloadWatchForgetsProofOnAnInactiveSlotEdit(t *testing.T) {
	installFluxSlots(t, fluxRelease("0.1.0"), fluxRelease("0.2.0"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wakes := make(chan struct{}, 1)
	f := &fetcher{wake: watch.Signal(wakes)}
	f.watchFluxSlots(ctx)
	f.trackFluxPayload(true)
	f.mu.Lock()
	f.fluxPayload.key = "verified"
	f.mu.Unlock()
	if err := os.Remove(filepath.Join(systemSlotDir("B"), "release.yaml")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wakes:
	case <-time.After(3 * time.Second):
		t.Fatal("the operator did not wake when the fallback release changed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fluxPayload.key != "" || f.fluxPayload.watchProblem != "" {
		t.Fatalf("slot watch did not discard the old verification, %+v", f.fluxPayload)
	}
}

func TestFluxPayloadWatchReportsALostSlotMount(t *testing.T) {
	installFluxSlots(t, fluxRelease("0.1.0"), fluxRelease("0.2.0"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wakes := make(chan struct{}, 1)
	f := &fetcher{wake: watch.Signal(wakes)}
	f.watchFluxSlots(ctx)
	f.trackFluxPayload(true)
	b := systemSlotDir("B")
	if err := os.Rename(b, b+".gone"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wakes:
	case <-time.After(3 * time.Second):
		t.Fatal("the operator did not wake when the fallback directory left its path")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.fluxPayload.watchProblem, "slot B") {
		t.Fatalf("missing slot B did not block verification, %+v", f.fluxPayload)
	}
}

func TestFluxPayloadWatchUnavailableOnAnOlderTemplate(t *testing.T) {
	root := t.TempDir()
	saved := systemSlotDir
	systemSlotDir = func(slot string) string { return filepath.Join(root, slot) }
	t.Cleanup(func() { systemSlotDir = saved })
	f := &fetcher{}
	f.watchFluxSlots(t.Context())
	if f.fluxPayload.watchProblem == "" {
		t.Fatal("missing slot mounts left the transfer eligible")
	}
}
