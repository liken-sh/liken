package main

// These tests run the tailer against real files in a tempdir, and do
// the things that init's rotation actually does to them: growing,
// being renamed aside, reappearing. The tailer follows the file through
// inotify events, and the tests watch its output arrive. The deadline for
// delivery is shorter than the backstop, so the watch must carry each
// change.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

// syncBuffer is a threadsafe output destination. The tailer writes
// from its own goroutine while the test reads.
type syncBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	written chan struct{}
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.buf.Write(p)
	select {
	case b.written <- struct{}{}:
	default:
	}
	return n, err
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// appendLine grows the file the way a live writer does: open for
// append, write, close. It writes the line verbatim, including the
// terminator, so a test can also leave a line unterminated.
func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("opening the log file: %v", err)
	}
	if _, err := f.WriteString(line); err != nil {
		t.Fatalf("appending to the log file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing the log file: %v", err)
	}
}

// followedFile runs the tailer against path in the background. The
// returned stop function cancels the tailer and waits for a clean
// exit.
func followedFile(t *testing.T, path, curDir string) (*syncBuffer, func()) {
	t.Helper()
	out := &syncBuffer{written: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	now := func() time.Time { return observed }
	go func() {
		done <- tailFile(ctx, path, newEnvelopeWriter(out), curDir, now)
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("the tailer returned %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the tailer did not stop after cancellation")
		}
	})
	t.Cleanup(stop)
	return out, stop
}

func awaitEnvelopes(t *testing.T, out *syncBuffer, n int) []envelope {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		es := parseEnvelopes(t, out.String())
		if len(es) >= n {
			return es
		}
		select {
		case <-out.written:
		case <-deadline:
			t.Fatalf("timed out waiting for %d envelopes, have:\n%s", n, out.String())
		}
	}
}

func TestTailerFollowsAGrowingFile(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	if err := os.WriteFile(path, []byte("first line\nsecond line\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	es := awaitEnvelopes(t, out, 2)
	if es[0].Message != "first line" || es[0].Seq != 0 {
		t.Errorf("the first envelope is %+v, want the message \"first line\" with seq 0", es[0])
	}
	if es[1].Message != "second line" || es[1].Seq != uint64(len("first line\n")) {
		t.Errorf("the second envelope is %+v, want the message \"second line\" with its byte offset as seq", es[1])
	}

	appendLine(t, path, "third line\n")
	es = awaitEnvelopes(t, out, 3)
	if es[2].Message != "third line" {
		t.Errorf("the third envelope is %+v, want the message \"third line\"", es[2])
	}
}

func TestTailerLiftsHeadersItRecognizes(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	line := `time="2026-07-07T13:51:16Z" level=error msg="tunnel disconnected"`
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	es := awaitEnvelopes(t, out, 1)
	if es[0].Severity != "err" || es[0].Time != "2026-07-07T13:51:16Z" {
		t.Errorf("the envelope is %+v, want the time and severity of the log line", es[0])
	}
	if es[0].Message != line {
		t.Errorf("the message is %q, want the log line unchanged", es[0].Message)
	}
}

// Wait for the first failed open. Creating the log before that
// attempt would let the test pass even if the watch missed creation.
func followMissingFile(t *testing.T, path string) *syncBuffer {
	t.Helper()
	missing := make(chan struct{})
	mark := sync.OnceFunc(func() { close(missing) })
	open := openLog
	t.Cleanup(func() { openLog = open })
	openLog = func(name string) (*os.File, error) {
		f, err := open(name)
		if errors.Is(err, os.ErrNotExist) {
			mark()
		}
		return f, err
	}
	out, _ := followedFile(t, path, t.TempDir())
	select {
	case <-missing:
	case <-time.After(5 * time.Second):
		t.Fatalf("the tailer did not try to open %s", path)
	}
	return out
}

func TestTailerWaitsForTheFileToExist(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "containerd.log")

	out := followMissingFile(t, path)
	if err := os.WriteFile(path, []byte("containerd successfully booted\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	es := awaitEnvelopes(t, out, 1)
	if es[0].Message != "containerd successfully booted" {
		t.Errorf("the envelope is %+v, want the line from the new file", es[0])
	}
}

// Watch before reading so a checkpoint during the first read also
// wakes the test.
func awaitCheckpoint(t *testing.T, curDir string, offset int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wake, err := machine.WatchName(ctx, curDir, cursorFile)
	if err != nil {
		t.Fatalf("watching for the cursor: %v", err)
	}
	for {
		var cur tailCursor
		if loadCursor(curDir, &cur) && cur.Offset == offset {
			return
		}
		select {
		case _, ok := <-wake:
			if !ok {
				t.Fatal("the watch on the cursor directory stopped")
			}
		case <-ctx.Done():
			t.Fatalf("waiting for a checkpoint at offset %d: %v", offset, ctx.Err())
		}
	}
}

func TestTailerResumesFromItsCursor(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	curDir := t.TempDir()
	if err := os.WriteFile(path, []byte("old one\nold two\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, curDir)
	awaitEnvelopes(t, out, 2)
	awaitCheckpoint(t, curDir, int64(len("old one\nold two\n")))
	stop()

	appendLine(t, path, "new after restart\n")

	out2, stop2 := followedFile(t, path, curDir)
	defer stop2()
	es := awaitEnvelopes(t, out2, 2)
	if es[0].Message != "liken-logs: resuming "+path+" at offset 16" {
		t.Errorf("the first envelope is %+v, want the resume notice", es[0])
	}
	if es[1].Message != "new after restart" || es[1].Seq != 16 {
		t.Errorf("the second envelope is %+v, want only the new line, at seq 16", es[1])
	}
}

func TestTailerFollowsARotation(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	// The old generation ends with an unterminated line, as if a
	// writer stopped mid-write. It ships as it is, once the tailer
	// notices the rotation.
	if err := os.WriteFile(path, []byte("finished line\ncut off mid-wr"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	awaitEnvelopes(t, out, 1)

	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatalf("rotating the log file: %v", err)
	}
	es := awaitEnvelopes(t, out, 2)
	if es[1].Message != "cut off mid-wr" {
		t.Errorf("the trailing fragment should ship on rotation: %+v", es[1])
	}

	if err := os.WriteFile(path, []byte("fresh generation\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	es = awaitEnvelopes(t, out, 3)
	if es[2].Message != "fresh generation" || es[2].Seq != 0 {
		t.Errorf("the new file starts the offsets over: %+v", es[2])
	}
}

func TestTailerReplaysWhenTheFileShrinks(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	curDir := t.TempDir()
	if err := os.WriteFile(path, []byte("a long line that moves the cursor well along\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, curDir)
	awaitEnvelopes(t, out, 1)
	awaitCheckpoint(t, curDir, int64(len("a long line that moves the cursor well along\n")))
	stop()

	// Truncate in place: same inode, smaller than the cursor.
	if err := os.WriteFile(path, []byte("tiny\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	out2, stop2 := followedFile(t, path, curDir)
	defer stop2()
	es := awaitEnvelopes(t, out2, 2)
	if es[0].Severity != "warning" {
		t.Errorf("the first envelope is %+v, want a warning that the file shrank", es[0])
	}
	if es[1].Message != "tiny" || es[1].Seq != 0 {
		t.Errorf("the second envelope is %+v, want the file replayed from its start", es[1])
	}
}

// Everything written between the tailer's last catch-up and the
// rename is reachable only through the held file. Because of this,
// the tailer must drain the renamed generation to its final EOF
// before moving on.
func TestTailerDrainsARotatedGenerationToItsEnd(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	if err := os.WriteFile(path, []byte("first\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	awaitEnvelopes(t, out, 1)

	appendLine(t, path, "last full line\ncut off mid-wr")
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatalf("rotating the log file: %v", err)
	}
	es := awaitEnvelopes(t, out, 3)
	if es[1].Message != "last full line" {
		t.Errorf("the drained line should ship: %+v", es[1])
	}
	if es[2].Message != "cut off mid-wr" {
		t.Errorf("the trailing fragment should ship on rotation: %+v", es[2])
	}

	if err := os.WriteFile(path, []byte("fresh generation\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	es = awaitEnvelopes(t, out, 4)
	if es[3].Message != "fresh generation" || es[3].Seq != 0 {
		t.Errorf("the new file starts the offsets over: %+v", es[3])
	}
}

func TestTailerStopsCleanlyWhileAwaitingAFile(t *testing.T) {
	immediateCheckpoints(t)
	path := filepath.Join(t.TempDir(), "never-created.log")
	_, stop := followedFile(t, path, t.TempDir())
	// stop verifies that the tailer exits with context.Canceled, even
	// though the file it was waiting for never appeared.
	stop()
}

// A tailer that cannot send lines must exit with the write error, so
// the kubelet restarts it, instead of reading on and dropping lines.
func TestTailerStopsWhenItsOutputFails(t *testing.T) {
	immediateCheckpoints(t)
	path := filepath.Join(t.TempDir(), "k3s.log")
	if err := os.WriteFile(path, []byte("doomed\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	err := tailFile(context.Background(), path, newEnvelopeWriter(brokenWriter{}), t.TempDir(), time.Now)
	if !errors.Is(err, errStdoutGone) {
		t.Errorf("tailFile returned %v, want the error from writing the envelope", err)
	}
}

// A cursor directory that refuses writes must stop the tailer, the
// same way a failed send does. The checkpoint is what makes the
// tailer durable.
func TestTailerStopsWhenItCannotCheckpoint(t *testing.T) {
	immediateCheckpoints(t)
	path := filepath.Join(t.TempDir(), "k3s.log")
	if err := os.WriteFile(path, []byte("a line\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	curDir := t.TempDir()
	if err := os.Chmod(curDir, 0o500); err != nil {
		t.Fatalf("making the cursor directory read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(curDir, 0o700) })
	out := newEnvelopeWriter(&syncBuffer{})
	err := tailFile(context.Background(), path, out, curDir, time.Now)
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("tailFile returned %v, want the error from saving the cursor", err)
	}
}

// TestTailerShipsGrowthOnAnEvent proves the tailer follows a growing
// file through inotify, not a timer. The backstop is 30 seconds away, so
// the appended line can only arrive on an IN_MODIFY event. It arrives
// fast, which is the proof.
func TestTailerShipsGrowthOnAnEvent(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	if err := os.WriteFile(path, []byte("first\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	awaitEnvelopes(t, out, 1)

	appendLine(t, path, "second\n")
	es := awaitEnvelopes(t, out, 2)
	if es[1].Message != "second" {
		t.Errorf("growth should ship on the event: %+v", es[1])
	}
}

// TestTailerFollowsARotationOnAnEvent proves the tailer notices a
// rotation through inotify. The rename raises IN_MOVED_FROM, which wakes
// the tailer to drain the renamed generation. With the backstop 30 seconds
// away, only that event can deliver the trailing fragment in time.
func TestTailerFollowsARotationOnAnEvent(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	if err := os.WriteFile(path, []byte("before\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}

	out, stop := followedFile(t, path, t.TempDir())
	defer stop()
	awaitEnvelopes(t, out, 1)

	appendLine(t, path, "trailing fragment")
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatalf("rotating the log file: %v", err)
	}
	es := awaitEnvelopes(t, out, 2)
	if es[1].Message != "trailing fragment" {
		t.Errorf("rotation should ship the drained fragment on the event: %+v", es[1])
	}
}

// TestTailerAwaitsCreationOnAnEvent proves awaitFile wakes on the
// creation event, not the backstop. containerd.log does not exist when
// the tailer starts, so the tailer parks in awaitFile. With the backstop
// 30 seconds away, only the IN_CREATE event can wake it to open the new
// file.
func TestTailerAwaitsCreationOnAnEvent(t *testing.T) {
	immediateCheckpoints(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "containerd.log")

	out := followMissingFile(t, path)
	if err := os.WriteFile(path, []byte("containerd up\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	es := awaitEnvelopes(t, out, 1)
	if es[0].Message != "containerd up" {
		t.Errorf("creation should wake awaitFile on the event: %+v", es[0])
	}
}

// A watch that cannot start is a real fault. The tailer returns the
// error, so the relay exits nonzero and the kubelet restarts it, rather
// than falling back to a poll that would hide the fault. A parent
// directory that does not exist makes the watch fail.
func TestTailerStopsWhenTheWatchCannotStart(t *testing.T) {
	immediateCheckpoints(t)
	path := filepath.Join(t.TempDir(), "gone", "k3s.log")
	err := tailFile(context.Background(), path, newEnvelopeWriter(&syncBuffer{}), t.TempDir(), time.Now)
	if err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("tailFile returned %v, want the error from starting the watch", err)
	}
}

// A directory watch that fails closes its channel. The tailer exits
// with errWatchStopped, so the relay exits and the kubelet starts it
// again with a new watch, both while it waits for the file and while it
// follows one.
func TestTailerStopsWhenItsWatchStops(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "k3s.log")
	stopped := make(chan struct{})
	close(stopped)

	_, awaitErr := awaitFile(context.Background(), path, stopped)

	if err := os.WriteFile(path, []byte("one line\n"), 0o600); err != nil {
		t.Fatalf("writing the log file: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening the log file: %v", err)
	}
	followErr := followGeneration(context.Background(), f, path, 0, 0, 0, newEnvelopeWriter(io.Discard), t.TempDir(), time.Now, stopped)

	if !errors.Is(awaitErr, errWatchStopped) || !errors.Is(followErr, errWatchStopped) {
		t.Errorf("awaitFile returned %v and followGeneration returned %v, want errWatchStopped from both", awaitErr, followErr)
	}
}
