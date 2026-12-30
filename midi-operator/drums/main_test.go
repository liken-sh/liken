package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// anImage has the files of the drums below a directory, with their list.
func anImage(t *testing.T) string {
	t.Helper()
	root, file := t.TempDir(), aFile()
	writeFile(t, filepath.Join(root, "patterns/rock/001-kick.mid"), file.Bytes())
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

func environment(clock, out, channel string) func(string) string {
	return func(name string) string {
		return map[string]string{"MIDI_DEVICE_CLOCK": clock, "MIDI_DEVICE_OUT": out, "MIDI_CHANNEL_OUT": channel}[name]
	}
}

func TestIndexWritesTheList(t *testing.T) {
	list, err := os.ReadFile(filepath.Join(anImage(t), "sequencer.yaml"))
	want := "patterns:\n  - { name: \"kick\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 90 }\n"
	if err != nil || string(list) != want {
		t.Errorf("the list is %q, %v\nwant %q", list, err, want)
	}
}

func TestTheDrumsPlayOnTheirDevices(t *testing.T) {
	root, clock, out := anImage(t), pipe(t), pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, root, nil, environment(clock, out, "3")) }()
	sender, err := os.OpenFile(clock, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	synthesizer, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer synthesizer.Close()

	if _, err := sender.Write([]byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8}); err != nil {
		t.Fatal(err)
	}
	stroke := make([]byte, 3)
	if _, err := io.ReadFull(synthesizer, stroke); err != nil || string(stroke) != "\x92\x24\x64" {
		t.Errorf("the synthesizer got % X, %v", stroke, err)
	}
	leave()
	if err := <-done; err != nil {
		t.Errorf("the drums ended with %v", err)
	}
	if rest, err := io.ReadAll(synthesizer); err != nil || string(rest) != "\x82\x24\x00" {
		t.Errorf("at the end, the synthesizer got % X, %v", rest, err)
	}
}

// fill writes to a pipe until no more fits, so that the next write waits.
func fill(t *testing.T, path string) (reader *os.File) {
	t.Helper()
	descriptor, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	for err == nil {
		_, err = syscall.Write(descriptor, make([]byte, 1))
	}
	if !errors.Is(err, syscall.EAGAIN) {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(descriptor), path)
}

// sendUntilRead returns after the program has read the message. The pipe has
// room for one page, and the message is at its end, so the byte after it fits
// only then.
func sendUntilRead(t *testing.T, sender *os.File, message []byte) {
	t.Helper()
	const page = 4096
	if _, err := unix.FcntlInt(sender.Fd(), unix.F_SETPIPE_SZ, page); err != nil {
		t.Fatal(err)
	}
	data := append(bytes.Repeat([]byte{0xFE}, page-len(message)), message...)
	if _, err := sender.Write(append(data, 0xFE)); err != nil {
		t.Fatal(err)
	}
}

func TestTheDrumsEndWhileTheirOutputIsFull(t *testing.T) {
	root, clock, out := anImage(t), pipe(t), pipe(t)
	synthesizer := fill(t, out)
	defer synthesizer.Close()
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, root, nil, environment(clock, out, "10")) }()
	sender, err := os.OpenFile(clock, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	sendUntilRead(t, sender, []byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8})
	leave()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the drums still wait for their output")
	}
}

func TestOneDeviceForBothDirections(t *testing.T) {
	path := pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	leave()
	// Only a program that opens the pipe once, to read and to write, doesn't
	// wait for another one here.
	if err := run(ctx, anImage(t), nil, environment(path, path, "10")); err != nil {
		t.Errorf("the drums ended with %v", err)
	}
}

func TestTheDrumsRefuseToStart(t *testing.T) {
	image, empty, device := anImage(t), t.TempDir(), pipe(t)
	missing := filepath.Join(empty, "missing")
	cases := []struct {
		name, root string
		args       []string
		env        func(string) string
		want       string
	}{
		{"an unknown argument", image, []string{"play"}, nil, `the arguments are ["play"], want none to play, or index`},
		{"no channel", image, nil, environment(device, device, ""), `MIDI_CHANNEL_OUT is "", want a MIDI channel from 1 to 16`},
		{"channel 17", image, nil, environment(device, device, "17"), `MIDI_CHANNEL_OUT is "17", want a MIDI channel from 1 to 16`},
		{"no clock", image, nil, environment(missing, device, "10"), "opening the clock in MIDI_DEVICE_CLOCK: open " + missing},
		{"no output", image, nil, environment("/dev/null", missing, "10"), "opening the output in MIDI_DEVICE_OUT: open " + missing},
		{"no files", empty, nil, environment(device, device, "10"), "no such file or directory"},
		{"no files to list", empty, []string{"index"}, nil, "no such file or directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := run(t.Context(), c.root, c.args, c.env)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}
