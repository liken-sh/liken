package main

import (
	"io"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type delayedLog struct {
	io.WriteCloser
	writing chan struct{}
	resume  chan struct{}
}

func (l *delayedLog) Write(p []byte) (int, error) {
	close(l.writing)
	<-l.resume
	return l.WriteCloser.Write(p)
}

func TestReleasingK3sSavesTheLastLogLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "k3s.log")
		logf, err := openCappedLog(path, 256)
		if err != nil {
			t.Fatal(err)
		}
		log := &delayedLog{logf, make(chan struct{}), make(chan struct{})}
		r, w := io.Pipe()
		out := teeOutput(r, log, io.Discard)
		if _, err := io.WriteString(w, "last line\n"); err != nil {
			t.Fatal(err)
		}
		w.Close()
		<-log.writing
		done := make(chan struct{})
		go func() { out.drain(); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Error("drain returned during the final write")
		default:
		}
		close(log.resume)
		<-done
		if got := readLog(t, path); got != "last line\n" {
			t.Errorf("log contains %q, want the last line", got)
		}
	})
}

func TestAnInheritedK3sPipeCannotDelayShutdownPastTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logf, err := openCappedLog(filepath.Join(t.TempDir(), "k3s.log"), 256)
		if err != nil {
			t.Fatal(err)
		}
		r, descendant := io.Pipe()
		defer descendant.Close()
		out := teeOutput(r, logf, io.Discard)
		start := time.Now()
		out.drain()
		<-out.done
		if elapsed := time.Since(start); elapsed != k3sDrainDeadline {
			t.Errorf("draining took %s, want %s", elapsed, k3sDrainDeadline)
		}
	})
}
