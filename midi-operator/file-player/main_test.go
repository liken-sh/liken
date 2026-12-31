package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/midi-operator/changes"
)

const patience = 10 * time.Second

func pipe(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "midi")
	must(t, syscall.Mkfifo(path, 0o600))
	return path
}

func environment(clock, out, channel string) func(string) string {
	return func(name string) string {
		return map[string]string{"MIDI_DEVICE_CLOCK": clock, "MIDI_DEVICE_OUT": out, "MIDI_CHANNEL_OUT": channel}[name]
	}
}

// The operator mounts the files, and a directory for their list, and somebody adds a
// file while the program runs. It comes into the list and plays.
func TestAFileThatIsAddedWhileTheProgramRuns(t *testing.T) {
	root, clock, out := t.TempDir(), pipe(t), pipe(t)
	put(t, root, "files/broken.mid", []byte("an MP3"))
	list := filepath.Join(root, "list")
	must(t, os.Mkdir(list, 0o755))
	lists, err := changes.Start()
	must(t, err)
	defer lists.Close()
	must(t, lists.Add(list))
	waitFor := func(words string) {
		t.Helper()
		over := time.After(patience)
		for {
			if written, _ := os.ReadFile(filepath.Join(list, "sequencer.yaml")); strings.Contains(string(written), words) {
				return
			}
			select {
			case <-lists.Changed():
			case <-over:
				t.Fatalf("the list never had %q", words)
			}
		}
	}

	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, root, nil, environment(clock, out, "3")) }()
	sender, err := os.OpenFile(clock, os.O_WRONLY, 0)
	must(t, err)
	defer sender.Close()
	synthesizer, err := os.Open(out)
	must(t, err)
	defer synthesizer.Close()
	waitFor("broken.mid")
	put(t, root, "files/riff.mid", quarters(0, 60))
	waitFor("riff")

	// The song is ready for one of the next bars.
	first := make(chan []byte, 1)
	go func() {
		stroke := make([]byte, 3)
		_, _ = io.ReadFull(synthesizer, stroke)
		first <- stroke
	}()
	bar := []byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8}
	over := time.After(patience)
	for stroke := []byte(nil); stroke == nil; {
		if _, err := sender.Write(bar); err != nil {
			t.Fatal(err)
		}
		select {
		case stroke = <-first:
			if string(stroke) != "\x92\x3C\x50" {
				t.Errorf("the synthesizer got % X", stroke)
			}
		case <-over:
			t.Fatal("the new file never played")
		default:
		}
	}
	leave()
	if err := <-done; err != nil {
		t.Errorf("the program ended with %v", err)
	}
}

func TestTheProgramNeedsItsDevices(t *testing.T) {
	if err := run(t.Context(), t.TempDir(), nil, environment("", "", "17")); err == nil || !strings.Contains(err.Error(), "MIDI_CHANNEL_OUT") {
		t.Errorf("the error is %v", err)
	}
}
