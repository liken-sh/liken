package sequencer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A regular file can exercise the descriptor and its raw writes, but
// must fail the sequencer's first ioctl.
func eventFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seq")
	if err := os.WriteFile(path, identity, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenRejectsAFileThatDoesNotSpeakTheProtocol(t *testing.T) {
	if _, err := Open(eventFile(t)); !errors.Is(err, unix.ENOTTY) {
		t.Errorf("got %v, want ENOTTY", err)
	}
}

func TestTheDescriptorCarriesTheExactBytesAndStopsOnClose(t *testing.T) {
	path := eventFile(t)
	d, err := openNode(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.close() })
	dst := make([]byte, 128)
	if n, err := d.read(dst); err != nil || !bytes.Equal(dst[:n], identity) {
		t.Fatalf("read %x, %v, want %x", dst[:n], err, identity)
	}
	if n, err := d.write(identity); err != nil || n != len(identity) {
		t.Fatalf("wrote %d bytes, %v, want %d", n, err, len(identity))
	}
	if err := d.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.write(identity); err == nil {
		t.Error("wrote to a closed file")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, bytes.Repeat(identity, 2)) {
		t.Errorf("file contains %x, %v, want two requests", got, err)
	}
}
