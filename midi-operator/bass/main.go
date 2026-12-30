// The bass plays on a MIDI clock, and follows the chords that somebody holds on
// a keyboard. Program Change selects its pattern. The README beside this file
// says how to write one.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// The image has the patterns in one directory for each style, and the list for
// the operator at the path where it reads one from any sequencer.
const (
	patternsDirectory = "patterns"
	listFile          = "sequencer.yaml"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx, "/", os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "bass:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, root string, args []string, env func(string) string) error {
	switch {
	case len(args) == 0:
		return follow(ctx, root, env)
	case len(args) == 1 && args[0] == "index":
		return index(root)
	}
	return fmt.Errorf("the arguments are %q, want none to play, or index to check the patterns and list them", args)
}

// index writes the list for the operator. The build of the image runs it, so
// a pattern with a mistake fails the build.
func index(root string) error {
	patterns, err := loadPatterns(filepath.Join(root, patternsDirectory))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, listFile), []byte(describe(patterns)), 0o644); err != nil {
		return fmt.Errorf("writing the list of patterns: %w", err)
	}
	return nil
}

// follow opens what the claim gave this container, and plays until ctx ends.
func follow(ctx context.Context, root string, env func(string) string) error {
	path := env("MIDI_DEVICE_CHORDS")
	if path == "" {
		return errors.New("MIDI_DEVICE_CHORDS is empty, because the Sequencer has no entry named chords in spec.hears. " +
			"Add one that selects the keyboard whose chords the bass follows")
	}
	channel := 0
	if text := env("MIDI_CHANNEL_CHORDS"); text != "" {
		var err error
		if channel, err = strconv.Atoi(text); err != nil || channel < 1 || channel > 16 {
			return fmt.Errorf("MIDI_CHANNEL_CHORDS is %q, want a MIDI channel from 1 to 16, or nothing for all of them but 10", text)
		}
	}
	devices, err := clock.Open(env)
	if err != nil {
		return err
	}
	defer devices.Close()
	keyboard, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening the keyboard in MIDI_DEVICE_CHORDS: %w", err)
	}
	defer keyboard.Close()

	patterns, err := loadPatterns(filepath.Join(root, patternsDirectory))
	if err != nil {
		return err
	}
	list := filepath.Join(root, listFile)
	if written, err := os.ReadFile(list); err != nil || string(written) != describe(patterns) {
		slog.Warn("The list of patterns doesn't match the files, so a Sequencer can't select all of them by name. "+
			`Add RUN ["/bass", "index"] to the Dockerfile after the last COPY`, "list", list)
	}
	return newPlayer(devices.Out, devices.Channel, patterns, keyboard, channel).play(ctx, devices.Clock)
}
