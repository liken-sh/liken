package promote

import (
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// diskReads returns the bytes that this process has read from storage.
// Reads that the page cache answers do not count.
func diskReads(t *testing.T) int64 {
	t.Helper()
	content, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skipf("the kernel does not count this process's reads: %v", err)
	}
	match := regexp.MustCompile(`(?m)^read_bytes: (\d+)$`).FindSubmatch(content)
	n, err := strconv.ParseInt(string(match[1]), 10, 64)
	if err != nil {
		t.Fatalf("parsing read_bytes: %v", err)
	}
	return n
}

// The hash of the copy covers the bytes in storage, not the pages that
// the copy left in memory. A tmpfs has no storage below its pages, so
// the test needs a TMPDIR on a disk, as in CI.
func TestTheReadBackReadsFromStorage(t *testing.T) {
	dir := t.TempDir()
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		t.Fatalf("reading the file system of %s: %v", dir, err)
	}
	if fs.Type == unix.TMPFS_MAGIC {
		t.Skipf("%s is on a tmpfs; set TMPDIR to a directory on a disk", dir)
	}
	frame := make([]byte, 8<<20)
	_, _ = rand.NewChaCha8([32]byte{}).Read(frame)
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, frame, 0o644); err != nil {
		t.Fatalf("writing the frame: %v", err)
	}
	copied, _, err := copyFile(from, to)
	if err != nil {
		t.Fatalf("copying the frame: %v", err)
	}
	before := diskReads(t)

	back, err := readBack(to)

	if err != nil || back != copied {
		t.Errorf("readBack returned %s and %v, want the copy's hash %s", back, err, copied)
	}
	if read := diskReads(t) - before; read < int64(len(frame)) {
		t.Errorf("the read-back of %d bytes read %d bytes from storage, want all of them", len(frame), read)
	}
}

// The kernel refuses the advice for a pipe with ESPIPE, as a file system
// with no support for it does with an error of its own.
func TestAReadBackWhoseAdviceIsRefusedStillHashes(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatalf("making the pipe: %v", err)
	}
	written := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(pipe, os.O_WRONLY, 0)
		if err == nil {
			_, err = io.WriteString(w, "frame")
			_ = w.Close()
		}
		written <- err
	}()

	sum, err := readBack(pipe)

	if err := <-written; err != nil {
		t.Fatalf("writing the pipe: %v", err)
	}
	// The SHA-256 of "frame".
	if want := "9dff50df08c635815f4b19da10f756605a34a79a48d4ba48712782502975a70e"; err != nil || sum != want {
		t.Errorf("readBack returned %s and %v, want %s and no error", sum, err, want)
	}
}
