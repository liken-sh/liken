package main

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// anImage has the files of the bass below a directory, with their list.
func anImage(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "patterns/rock/001-halves.txt"), halves)
	if err := run(t.Context(), root, []string{"index"}, nil); err != nil {
		t.Fatal(err)
	}
	return root
}

func pipe(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "midi")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func open(t *testing.T, path string, mode int) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, mode, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func TestIndexWritesTheList(t *testing.T) {
	list, err := os.ReadFile(filepath.Join(anImage(t), "sequencer.yaml"))
	want := "patterns:\n  - { name: \"halves\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n"
	if err != nil || string(list) != want {
		t.Errorf("the list is %q, %v\nwant %q", list, err, want)
	}
}

func TestTheBassPlaysOnItsDevices(t *testing.T) {
	root, clock, chords, out := anImage(t), pipe(t), pipe(t), pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	variables := map[string]string{"MIDI_DEVICE_CLOCK": clock, "MIDI_DEVICE_CHORDS": chords, "MIDI_DEVICE_OUT": out, "MIDI_CHANNEL_OUT": "2", "MIDI_CHANNEL_CHORDS": "1"}
	go func() { done <- run(ctx, root, nil, func(name string) string { return variables[name] }) }()
	sender := open(t, clock, os.O_WRONLY)
	synthesizer := open(t, out, os.O_RDONLY)
	keyboard := open(t, chords, os.O_WRONLY)
	if _, err := keyboard.Write(messages(0x90, 100, aMinor)); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.Write([]byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8}); err != nil {
		t.Fatal(err)
	}
	// Whichever pipe the program reads first, the note comes.
	note := make([]byte, 3)
	if _, err := io.ReadFull(synthesizer, note); err != nil || string(note) != "\x91\x21\x70" {
		t.Errorf("the synthesizer got % X, %v", note, err)
	}
	leave()
	if err := <-done; err != nil {
		t.Errorf("the bass ended with %v", err)
	}
	if rest, err := io.ReadAll(synthesizer); err != nil || string(rest) != "\x81\x21\x00\xB1\x7B\x00" {
		t.Errorf("at the end, the synthesizer got % X, %v", rest, err)
	}
}

// Without an entry chords, the bass has no keyboard, and plays a chord loop.
func TestTheBassStartsWithoutAKeyboard(t *testing.T) {
	root, from, out := anImage(t), pipe(t), pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	variables := map[string]string{"MIDI_DEVICE_CLOCK": from, "MIDI_DEVICE_OUT": out, "MIDI_CHANNEL_OUT": "2"}
	go func() { done <- run(ctx, root, nil, func(name string) string { return variables[name] }) }()
	// Opened to read and write, a pipe waits for nobody, also when the bass ended.
	sender, synthesizer := open(t, from, os.O_RDWR), open(t, out, os.O_RDWR)
	if err := synthesizer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	bar := describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1}, "Am", 4)
	if _, err := sender.Write(append(bar.Message(), 0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8)); err != nil {
		t.Fatal(err)
	}
	note := make([]byte, 3)
	if _, err := io.ReadFull(synthesizer, note); err != nil || string(note) != "\x91\x21\x70" {
		t.Errorf("the synthesizer got % X, %v", note, err)
	}
	leave()
	if err := <-done; err != nil {
		t.Errorf("the bass ended with %v", err)
	}
}

func TestTheBassRefusesToStart(t *testing.T) {
	image, empty := anImage(t), t.TempDir()
	missing := filepath.Join(empty, "missing")
	cases := []struct {
		name, root string
		args       []string
		change     map[string]string
		want       string
	}{
		{"an unknown argument", image, []string{"play"}, nil, `the arguments are ["play"], want none to play, or index`},
		{"no keyboard", image, nil, map[string]string{"MIDI_DEVICE_CHORDS": missing}, "opening the keyboard in MIDI_DEVICE_CHORDS: open " + missing},
		{"channel 17", image, nil, map[string]string{"MIDI_CHANNEL_CHORDS": "17"}, `MIDI_CHANNEL_CHORDS is "17", want a MIDI channel from 1 to 16, or nothing`},
		{"no output channel", image, nil, map[string]string{"MIDI_CHANNEL_OUT": ""}, `MIDI_CHANNEL_OUT is ""`},
		{"no files", empty, nil, nil, "no such file or directory"},
		{"no files to list", empty, []string{"index"}, nil, "no such file or directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			variables := map[string]string{"MIDI_DEVICE_CLOCK": "/dev/null", "MIDI_DEVICE_CHORDS": "/dev/null", "MIDI_DEVICE_OUT": "/dev/null", "MIDI_CHANNEL_OUT": "2"}
			maps.Copy(variables, c.change)
			err := run(t.Context(), c.root, c.args, func(name string) string { return variables[name] })
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}
