// The drums play the MIDI files of their image on a MIDI clock. Program Change
// selects the file. The README beside this file says how to add one.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// The image has the MIDI files in one directory for each style, and the list
// for the operator at the path where it reads one from any sequencer.
const (
	patternsDirectory = "patterns"
	listFile          = "sequencer.yaml"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx, "/", os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "drums:", err)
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
	return fmt.Errorf("the arguments are %q, want none to play, or index to check the MIDI files and list them", args)
}

// index writes the list for the operator. The build of the image runs it, so
// a file that the drums can't play fails the build.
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
	devices, err := clock.Open(env)
	if err != nil {
		return err
	}
	defer devices.Close()

	patterns, err := loadPatterns(filepath.Join(root, patternsDirectory))
	if err != nil {
		return err
	}
	list := filepath.Join(root, listFile)
	if written, err := os.ReadFile(list); err != nil || string(written) != describe(patterns) {
		slog.Warn("The list of patterns doesn't match the MIDI files, so a Sequencer can't select all of them by name. "+
			`Add RUN ["/drums", "index"] to the Dockerfile after the last COPY`, "list", list)
	}
	return newPlayer(devices.Out, devices.Channel, patterns).play(ctx, devices.Clock)
}
