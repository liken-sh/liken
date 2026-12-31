// The file player plays MIDI files on a MIDI clock. Program Change selects the
// file. The README beside this file says what it plays of a file with several parts.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/liken-sh/liken/midi-operator/changes"
	"github.com/liken-sh/liken/midi-operator/clock"
)

// The image has a few tunes in the directory for the files, and their list at the
// path where the operator reads one from any sequencer. For a Sequencer with
// spec.files, the operator mounts the files over the tunes, and a directory for
// their list.
const (
	filesDirectory = "files"
	listDirectory  = "list"
	listFile       = "sequencer.yaml"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := run(ctx, "/", os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "file-player:", err)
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

// index writes the list for an image that has the files in it. The build of the image
// runs it, so a file that can't play fails the build.
func index(root string) error {
	directory := filepath.Join(root, filesDirectory)
	l := readLibrary(directory, 1, nil, new([mostSongs + 1]bool), func(string) {})
	var failed []string
	for _, each := range l.refused {
		failed = append(failed, each.file+": "+each.why)
	}
	switch {
	case len(failed) > 0:
		return fmt.Errorf("these files in %s can't play:\n%s", directory, strings.Join(failed, "\n"))
	case len(l.entries) == 0:
		return errors.New(directory + " has no MIDI files, want some such as classical/ode-to-joy.mid")
	}
	if err := os.WriteFile(filepath.Join(root, listFile), []byte(describe(l)), 0o644); err != nil {
		return fmt.Errorf("writing the list of the files: %w", err)
	}
	return nil
}

// follow opens what the claim gave this container, and plays until ctx ends. A file
// or a directory that can't be read ends nothing: it's in the log and in the list.
func follow(ctx context.Context, root string, env func(string) string) error {
	devices, err := clock.Open(env)
	if err != nil {
		return err
	}
	defer devices.Close()

	list := filepath.Join(root, listDirectory)
	if _, err := os.Stat(list); err != nil {
		list = "" // The files are in the image, and so is their list.
	}
	files := newShelf(filepath.Join(root, filesDirectory), list, devices.Channel)
	var changed <-chan struct{}
	watch := func(string) {}
	if w, err := changes.Start(); err != nil {
		slog.Warn("Files that change are read only when the program starts again", "error", err)
	} else {
		defer w.Close()
		changed = w.Changed()
		watch = func(directory string) {
			if err := w.Add(directory); err != nil {
				slog.Warn("Files that change in a directory are read only when the program starts again", "error", err)
			}
		}
	}
	reading, enough := context.WithCancel(ctx)
	var shelves sync.WaitGroup
	shelves.Go(func() { files.tend(reading, changed, watch) })
	defer shelves.Wait()
	defer enough()
	return newPlayer(devices.Out, devices.Channel, files).Play(ctx, devices.Clock)
}
