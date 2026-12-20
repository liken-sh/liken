package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// shellQuerier returns a querier whose child is a shell script.
func shellQuerier(script string, timeout time.Duration) *querier {
	return &querier{
		command: func(ctx context.Context, path string) *exec.Cmd {
			return exec.CommandContext(ctx, "/bin/sh", "-c", script, "query", path)
		},
		timeout: timeout,
	}
}

func TestAQueryThatSucceedsReturnsItsReport(t *testing.T) {
	q := shellQuerier(`echo '{"vendor":"iHD","configs":[{"profile":18,"entrypoint":1,"rtFormat":256}],"videoProcFormats":["P010"]}'`, time.Minute)
	got, err := q.query(context.Background(), "/dev/dri/renderD128")
	if err != nil {
		t.Fatalf("querying the fake render node: %v", err)
	}
	if got.Vendor != "iHD" || len(got.Configs) != 1 || got.Configs[0].RTFormat != rtFormatYUV420_10 {
		t.Errorf("report = %+v, want vendor iHD with one config", got)
	}
}

func TestAQueryThatFailsReturnsItsStderr(t *testing.T) {
	q := shellQuerier(`echo "vaInitialize on $1: unknown libva error" >&2; exit 1`, time.Minute)
	_, err := q.query(context.Background(), "/dev/dri/renderD128")
	if err == nil || !strings.Contains(err.Error(), "vaInitialize on /dev/dri/renderD128: unknown libva error") {
		t.Errorf("err = %v, want the child's stderr word for word", err)
	}
}

// Cancel as soon as the child writes its first line. The open pipe
// keeps it blocked in read until the command kills it.
type cancelOnOutput struct {
	cancel context.CancelFunc
}

func (c cancelOnOutput) Write(p []byte) (int, error) {
	c.cancel()
	return len(p), nil
}

func TestCancelingAQueryKillsItsChild(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	// If the child survives cancellation, let read return EOF so the
	// test can report the unexpected exit status.
	backstop := time.AfterFunc(5*time.Second, func() { writer.Close() })
	defer backstop.Stop()
	q := querier{command: func(ctx context.Context, path string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo ready; read line")
		cmd.Stdin = reader
		return cmd
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	err = q.run(ctx, "/dev/dri/renderD128", cancelOnOutput{cancel}, io.Discard)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("the child exited with %v, want SIGKILL", err)
	}
}

func TestAQueryThatHangsReportsItsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := querier{timeout: 100 * time.Millisecond}
		hang := func(ctx context.Context, path string, stdout, stderr io.Writer) error {
			_, _ = io.WriteString(stderr, "libva info: loading the driver")
			<-ctx.Done()
			return ctx.Err()
		}
		start := time.Now()
		_, err := q.queryWith(t.Context(), "/dev/dri/renderD128", hang)
		if err == nil || !strings.Contains(err.Error(), "did not finish within 100ms") ||
			!strings.Contains(err.Error(), "libva info: loading the driver") {
			t.Errorf("err = %v, want a timeout that holds what the child wrote", err)
		}
		if elapsed := time.Since(start); elapsed != q.timeout {
			t.Errorf("the query took %s, want it stopped after %s", elapsed, q.timeout)
		}
	})
}

func TestAQueryThatWritesNoJSONFails(t *testing.T) {
	q := shellQuerier(`echo "not a report"`, time.Minute)
	_, err := q.query(context.Background(), "/dev/dri/renderD128")
	if err == nil || !strings.Contains(err.Error(), "decoding the report") {
		t.Errorf("err = %v, want one that says the report did not decode", err)
	}
}

func TestTheChildRefusesAQueryWithNoRenderNode(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{queryMode}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage") {
		t.Errorf("code = %d, stderr = %q, want code 2 and a usage line", code, stderr.String())
	}
}

func TestTheChildWritesTheQueryFailureToStderrAndExitsWith1(t *testing.T) {
	var stdout, stderr bytes.Buffer
	driver := &libva{getDisplayDRM: func(int32) uintptr { return 0 }}
	code := runQuery([]string{"/dev/null"}, &stdout, &stderr, driver.query)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "vaGetDisplayDRM returned no display for /dev/null") {
		t.Fatalf("exit %d, report %q, diagnostic %q", code, &stdout, &stderr)
	}
}

// The child owns its display for exactly one query. A driver can
// refuse initialization even after libva found the DRM display.
func queryDriver(t *testing.T, initStatus int32) *libva {
	t.Helper()
	l := tenBitDriver().libva()
	l.getDisplayDRM = func(int32) uintptr { return 1 }
	l.initialize = func(uintptr, *int32, *int32) int32 { return initStatus }
	closed := false
	l.terminate = func(uintptr) int32 { closed = true; return vaStatusSuccess }
	t.Cleanup(func() {
		if closed != (initStatus == vaStatusSuccess) {
			t.Errorf("vaTerminate called = %t after vaInitialize returned %d", closed, initStatus)
		}
	})
	return l
}

func TestTheParentReadsTheChildsDriverReport(t *testing.T) {
	driver := queryDriver(t, vaStatusSuccess)
	child := func(_ context.Context, path string, stdout, stderr io.Writer) error {
		if code := runQuery([]string{path}, stdout, stderr, driver.query); code != 0 {
			return errors.New("the query failed")
		}
		return nil
	}
	q := querier{timeout: queryTimeout}
	got, err := q.queryWith(t.Context(), "/dev/null", child)
	if err != nil || got.Vendor != "Fake VA driver 1.0" || !capabilitiesOf(got)["scale10bit"] {
		t.Fatalf("driver report = %+v, %v", got, err)
	}
}

func TestTheChildReportsAFailureToInitializeTheDriver(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runQuery([]string{"/dev/null"}, &stdout, &stderr, queryDriver(t, 1).query)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "vaInitialize on /dev/null: operation failed") {
		t.Fatalf("exit %d, report %q, diagnostic %q", code, &stdout, &stderr)
	}
}

func TestTheChildFailsWhenTheReportPipeCloses(t *testing.T) {
	var stderr bytes.Buffer
	reader, writer := io.Pipe()
	defer writer.Close()
	reader.Close()
	code := runQuery([]string{"/dev/null"}, writer, &stderr, queryDriver(t, vaStatusSuccess).query)
	if code != 1 || !strings.Contains(stderr.String(), io.ErrClosedPipe.Error()) {
		t.Fatalf("exit %d, diagnostic %q", code, &stderr)
	}
}

func TestQueryingARemovedDeviceReportsItsPath(t *testing.T) {
	path := t.TempDir() + "/removed"
	_, err := (&libva{}).query(path)
	if !os.IsNotExist(err) || !strings.Contains(err.Error(), path) {
		t.Fatalf("query of removed device returned %v", err)
	}
}
