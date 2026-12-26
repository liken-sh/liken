package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// countingReader is an endless source of samples that counts the bytes
// it has returned, so a test can see whether the pump kept reading. The
// pump reads it from its own goroutine, so the count is atomic.
type countingReader struct{ given atomic.Int64 }

func (c *countingReader) Read(into []byte) (int, error) {
	start := c.given.Add(int64(len(into))) - int64(len(into))
	for index := range into {
		into[index] = byte(start + int64(index))
	}
	return len(into), nil
}

func (c *countingReader) Close() error { return nil }

func discarding(t *testing.T, until time.Time, release <-chan struct{}) (*discardPump, *io.PipeWriter, io.Reader) {
	samples, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	pump := &discardPump{from: samples, until: until, now: time.Now, release: release, limit: 1, frameBytes: 4}
	return pump, writer, pump.start()
}

func writeSamples(t *testing.T, writer *io.PipeWriter, size int) {
	t.Helper()
	if _, err := writer.Write(make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func finishDiscard(t *testing.T, writer *io.PipeWriter, first <-chan error) {
	t.Helper()
	// The pump checks the clock between reads, so the read that was
	// already in progress can still discard a block.
	writeSamples(t, writer, discardBlock+1)
	if err := <-first; err != nil {
		t.Fatalf("reading the first sample: %v", err)
	}
}

func TestTheDiscardDrainsWhileTheLinkIsConfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		pump, writer, body := discarding(t, time.Now(), release)
		writeSamples(t, writer, discardBlock)
		if got := pump.discarded(); got == 0 {
			t.Fatal("the pump discarded nothing during link confirmation")
		}
		close(release)
		finishDiscard(t, writer, readByte(body))
	})
}

func TestTheDiscardIsAClockAndNotAByteCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		close(release)
		pump, writer, body := discarding(t, time.Now().Add(5*time.Second), release)
		first := readByte(body)
		writeSamples(t, writer, 1<<20)
		if got := pump.discarded(); got <= 5*48000*2*2 {
			t.Fatalf("discarded %d bytes, want more than five seconds of samples", got)
		}
		select {
		case <-first:
			t.Fatal("the body delivered a byte before begin")
		default:
		}
		time.Sleep(5 * time.Second)
		finishDiscard(t, writer, first)
	})
}

// A body that starts inside a frame moves every channel of the recording
// to another number.
func TestTheBodyStartsOnTheFirstChannel(t *testing.T) {
	for _, channels := range []int{1, 2, 6, 8, 18} {
		t.Run(fmt.Sprintf("%d channels", channels), func(t *testing.T) {
			at := time.Unix(1789000000, 0)
			release := make(chan struct{})
			close(release)
			early := 1
			pump := &discardPump{
				from:  &countingReader{},
				until: at,
				now: func() time.Time {
					early--
					return at.Add(-time.Duration(max(early+1, 0)))
				},
				release:    release,
				limit:      1,
				frameBytes: int64(channels * sampleBytes),
			}
			first, err := io.ReadAll(pump.start())
			if err != nil {
				t.Fatalf("reading the body: %v", err)
			}
			dropped := pump.discarded()
			if dropped == 0 || dropped%pump.frameBytes != 0 {
				t.Errorf("the pump dropped %d bytes, want whole frames of %d bytes", dropped, pump.frameBytes)
			}
			if first[0] != byte(dropped) {
				t.Errorf("the body starts with byte %d of the samples, want byte %d", first[0], byte(dropped))
			}
		})
	}
}

func TestASpanWithAnEndBoundsTheBody(t *testing.T) {
	samples := &countingReader{}
	at := time.Unix(1789000000, 0)
	release := make(chan struct{})
	close(release)
	pump := &discardPump{
		from:    samples,
		until:   at,
		now:     func() time.Time { return at },
		release: release,
		limit:   48000,

		frameBytes: 4,
	}
	delivered, err := io.ReadAll(pump.start())
	if err != nil {
		t.Fatalf("reading the bounded body: %v", err)
	}
	if len(delivered) != 48000 {
		t.Errorf("the body is %d bytes, want the span's 48000", len(delivered))
	}
}

func TestAnOpenSpanDeliversUntilTheClientCloses(t *testing.T) {
	samples := &countingReader{}
	at := time.Unix(1789000000, 0)
	release := make(chan struct{})
	close(release)
	pump := &discardPump{
		from:    samples,
		until:   at,
		now:     func() time.Time { return at },
		release: release,

		frameBytes: 4,
	}
	body := pump.start()
	buffer := make([]byte, 1<<20)
	if _, err := io.ReadFull(body, buffer); err != nil {
		t.Fatalf("reading 1 MiB of an open span: %v, want the span still open", err)
	}
}

func readByte(from io.Reader) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := from.Read(make([]byte, 1))
		done <- err
	}()
	return done
}

// Wait for the encoder to exit without reaping it. Calling Cmd.Wait
// here would close the stdout pipe that the response still needs.
type afterExit struct {
	io.ReadCloser
	pid *os.File
}

func (r *afterExit) Read(p []byte) (int, error) {
	if r.pid != nil {
		var pid int
		if _, err := fmt.Fscanln(r.pid, &pid); err != nil {
			return 0, err
		}
		r.pid = nil
		fd, err := unix.PidfdOpen(pid, 0)
		if err != nil {
			return 0, err
		}
		defer unix.Close(fd)
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		deadline := time.Now().Add(testTimeout)
		for {
			n, err := unix.Poll(fds, max(0, int(time.Until(deadline).Milliseconds())))
			if err == unix.EINTR && time.Now().Before(deadline) {
				continue
			}
			if err != nil || n != 1 || fds[0].Revents&unix.POLLIN == 0 {
				return 0, fmt.Errorf("waiting for the encoder to exit: %d events, %v", n, err)
			}
			break
		}
	}
	return r.ReadCloser.Read(p)
}

// The response must read all of the encoder's output after the encoder
// exits. If the pipe closed at exit, the client would get a 200 with an
// empty body.
func TestAnEncoderThatExitsBeforeTheBodyIsReadDeliversEveryByte(t *testing.T) {
	harness := newCaptureHarness(t, "graph.json", silence(0.25, 48000, 2))
	pid := processFIFO(t, "CAPTURE_FAKE_PID")
	start := harness.server.start
	harness.server.start = func(ctx context.Context, plan tapPlan) (*runningTap, error) {
		tap, err := start(ctx, plan)
		if err == nil {
			tap.Body = &afterExit{ReadCloser: tap.Body, pid: pid}
		}
		return tap, err
	}
	// The whole span must fit in the pipe before the first read.
	answer := harness.call(t, "GET",
		"/v1/audio/sinks/liken-1-usb-0573-1573-a34004801402-usb-audio/audio.flac?t=0,0.01")
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		t.Fatalf("reading the body: %v", err)
	}
	// The fake encoder's four-byte marker, then 0.01 s of samples at
	// 48,000 Hz, two channels, and two bytes per sample.
	if len(body) != 4+1920 || !strings.HasPrefix(string(body), "fLaC") {
		t.Errorf("the body is %d bytes and starts %q, want fLaC and 1920 bytes",
			len(body), body[:min(len(body), 4)])
	}
}

// flac and opusenc print a banner and a progress bar to stderr and exit
// 0 on every successful tap. If stderr counted as a failure, every FLAC
// and Opus tap that returned correct audio would be counted as an
// encoder failure.
func TestAnEncoderThatExitedZeroIsNoFailure(t *testing.T) {
	cases := []struct {
		name   string
		exit   tapExit
		failed bool
	}{
		{"a WAV tap the client closed", tapExit{Recorder: -1, Encoder: exitNotRun}, false},
		{"a FLAC tap that finished its span", tapExit{Recorder: -1, Encoder: 0}, false},
		{"an Opus tap this container signalled", tapExit{Recorder: -1, Encoder: -1}, false},
		{"a tap that ran to the end of its input", tapExit{Recorder: 0, Encoder: 0}, false},
		{"an encoder that failed on its own", tapExit{Recorder: -1, Encoder: 1}, true},
		{"pw-record that failed on its own", tapExit{Recorder: 1, Encoder: -1}, true},
	}
	for _, row := range cases {
		if row.exit.failed() != row.failed {
			t.Errorf("%s reads as failed=%v, want %v", row.name, row.exit.failed(), row.failed)
		}
	}
}

// A body is not cut just because a process was still being stopped when
// the last bytes went out. A recorder that this container signals, or
// that a pipe close kills, does not show that the client received less
// than it asked for.
func TestABodyIsCutOnlyWhenItCarriesLessThanItAskedFor(t *testing.T) {
	cases := []struct {
		name          string
		delivered     bool
		left          bool
		encoderFailed bool
		cut           bool
	}{
		{"a span that ran out", true, false, false, false},
		{"a span that ran out under a failing encoder", true, false, true, true},
		{"a client that left", false, true, false, false},
		{"a pipeline that died under a client that stayed", false, false, false, true},
		{"a pipeline that died under a failing encoder", false, false, true, true},
	}
	for _, row := range cases {
		if got := bodyCut(row.delivered, row.left, row.encoderFailed); got != row.cut {
			t.Errorf("%s reads as cut=%v, want %v", row.name, got, row.cut)
		}
	}
}

// A client leaving shows up in the copy as a write error or, when the
// read side fails first, as a done request context. Either signal
// alone can miss it, so endedByClient checks both.
func TestTheRequestContextNamesTheDepartureTheWriteErrorMissed(t *testing.T) {
	if !endedByClient(errClientGone, false) {
		t.Error("endedByClient(errClientGone, false) = false, want true")
	}
	if !endedByClient(errors.New("the sample pipe was closed"), true) {
		t.Error("endedByClient for a read error with the request done = false, want true")
	}
	if endedByClient(errors.New("the sample pipe was closed"), false) {
		t.Error("endedByClient for a read error with the request still live = true, want false")
	}
}

func TestTheLoggedEndCarriesTheExitStatusAndOneLine(t *testing.T) {
	ended := tapExit{Recorder: -1, Encoder: 0, LastLine: "the last line it printed"}
	got := ended.String()
	for _, want := range []string{"pw-record:signalled", "encoder:0", "the last line it printed"} {
		if !strings.Contains(got, want) {
			t.Errorf("the ended field is %q, want it to contain %s", got, want)
		}
	}
	// A WAV tap runs no encoder, so there is no status to report.
	if got := (tapExit{Recorder: -1, Encoder: exitNotRun}).String(); strings.Contains(got, "encoder:") {
		t.Errorf("a WAV tap reports %q, want no encoder status", got)
	}
}

// flac's banner runs to several lines and opusenc redraws its progress
// bar with a carriage return. Logging all of either would bury the rest
// of the log line, so only the last line is kept.
func TestOnlyTheLastLineOfStderrIsLogged(t *testing.T) {
	banner := "flac 1.5.0\nCopyright (C) 2000-2009 Josh Coalson\n" +
		"flac comes with ABSOLUTELY NO WARRANTY.\n" + flacMD5Warning + "\n"
	if got := lastLine(banner); got != flacMD5Warning {
		t.Errorf("the last line is %q, want %q", got, flacMD5Warning)
	}

	progress := "Encoding using libopus 1.5.2\r[|] 00:00:01.00 1x realtime\r" +
		"[/] 00:00:02.00 1x realtime\r[-] 00:00:03.00 1x realtime"
	if got := lastLine(progress); got != "[-] 00:00:03.00 1x realtime" {
		t.Errorf("the last line of a progress bar is %q, want %q", got, "[-] 00:00:03.00 1x realtime")
	}

	if got := lastLine(""); got != "" {
		t.Errorf("a process that printed nothing reports %q, want none", got)
	}
	if got := lastLine("\n\n  \n"); got != "" {
		t.Errorf("a process that wrote only blanks reports %q, want none", got)
	}

	// A very long line is cut, because a person reads the log.
	long := strings.Repeat("x", 500)
	if got := lastLine(long); len(got) > lastLineMax+3 {
		t.Errorf("a long line logged %d characters, want at most %d", len(got), lastLineMax+3)
	}
}

func TestAProcessThisContainerKilledReportsASignal(t *testing.T) {
	if got := exitStatus(nil); got != 0 {
		t.Errorf("a process that ended cleanly reports %d, want 0", got)
	}
	// A process killed by a signal, as the context does to a tap's
	// processes, gives an ExitError with code -1.
	command := exec.Command("/bin/sh", "-c", "kill -TERM $$")
	if got := exitStatus(command.Run()); got != -1 {
		t.Errorf("a signalled process reports %d, want -1", got)
	}
	failing := exec.Command("/bin/sh", "-c", "exit 3")
	if got := exitStatus(failing.Run()); got != 3 {
		t.Errorf("a process that exited 3 reports %d, want 3", got)
	}
	// An error that is not an ExitError has no status. A process that
	// fails to start is reported by startTap with its stderr, before any
	// exit status is read.
	if got := exitStatus(errors.New("the binary is not there")); got != exitUnknown {
		t.Errorf("an error with no status reports %d, want %d", got, exitUnknown)
	}
}

// confirm reads the graph as soon as the pipeline starts and then waits
// longer between reads. If the first wait were a quarter second, every
// tap whose link PipeWire had not yet built would start its body that
// much later.
func TestTheConfirmationLooksAgainSoonAndThenLessOften(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &captureServer{
			version:  "dev",
			readings: newCaptureMetrics("dev"),
			taps:     make(chan struct{}, 1),
			now:      time.Now,
		}
		var at []time.Duration
		started := time.Now()
		server.graph = func(context.Context) ([]byte, error) {
			at = append(at, time.Since(started))
			return readGraphFixture(t, "graph-no-settings.json"), nil
		}
		if err := server.confirm(t.Context(), drillStream, 48); err == nil {
			t.Fatal("the confirmation returned no error for a graph with no link, want the deadline error")
		}
		// The wait starts at 20 ms and doubles up to 250 ms, and the
		// three-second deadline ends the reads.
		ms := time.Millisecond
		want := []time.Duration{0, 20 * ms, 60 * ms, 140 * ms, 300 * ms, 550 * ms, 800 * ms, 1050 * ms,
			1300 * ms, 1550 * ms, 1800 * ms, 2050 * ms, 2300 * ms, 2550 * ms, 2800 * ms}
		if !slices.Equal(at, want) {
			t.Errorf("the confirmation looked at %v, want %v", at, want)
		}
	})
}

func TestTheConfirmationStopsAtTheFirstLookWhenTheLinkIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &captureServer{
			version:  "dev",
			readings: newCaptureMetrics("dev"),
			taps:     make(chan struct{}, 1),
			now:      time.Now,
		}
		looks := 0
		server.graph = func(context.Context) ([]byte, error) {
			looks++
			return readGraphFixture(t, "graph.json"), nil
		}
		started := time.Now()
		if err := server.confirm(t.Context(), drillStream, 46); err != nil {
			t.Fatalf("a link on the target did not confirm: %v", err)
		}
		if looks != 1 {
			t.Errorf("the confirmation read the graph %d times for a link already there, want 1", looks)
		}
		// A link that already exists needs no wait.
		if elapsed := time.Since(started); elapsed != 0 {
			t.Errorf("a confirmed link took %s, want no wait", elapsed)
		}
	})
}

// os/exec returns exec.ErrWaitDelay when a process exits normally but its
// pipes are still open afterward. That is not an exit status of the
// process. Counting it as a failure would mark every finished Opus span
// as cut short, and the client would get the whole body followed by an
// HTTP/2 INTERNAL_ERROR.
func TestAWaitThatReturnedNoStatusIsNotAFailure(t *testing.T) {
	if got := exitStatus(exec.ErrWaitDelay); got != exitUnknown {
		t.Errorf("a wait delay reads as %d, want %d", got, exitUnknown)
	}
	if got := exitStatus(errors.New("the wait went wrong somehow")); got != exitUnknown {
		t.Errorf("an error with no status reads as %d, want %d", got, exitUnknown)
	}
	ended := tapExit{Recorder: -1, Encoder: exitUnknown}
	if ended.failed() {
		t.Error("a wait that returned no status reads as failed, want no failure")
	}
	if got := ended.String(); !strings.Contains(got, "encoder:unknown") {
		t.Errorf("the ended field is %q, want it to contain encoder:unknown", got)
	}
}
