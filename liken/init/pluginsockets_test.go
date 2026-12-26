package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/liken/machine"
)

// kubeletRoot puts podEphemeral in a temporary directory and returns
// the path of plugins_registry there. The name is short because Linux
// limits the path of a Unix socket to 107 bytes.
func kubeletRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	saved := roleMounts[machine.PodEphemeralRole]
	mount := saved
	mount.path = root
	roleMounts[machine.PodEphemeralRole] = mount
	t.Cleanup(func() { roleMounts[machine.PodEphemeralRole] = saved })
	return filepath.Join(root, "plugins_registry")
}

// leaveSocket makes the socket file that a killed process leaves.
func leaveSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating the directory of the socket: %v", err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("listening on %s: %v", path, err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatalf("closing %s: %v", path, err)
	}
}

func TestSweepDeletesOldPluginSockets(t *testing.T) {
	registry := kubeletRoot(t)
	top := filepath.Join(registry, "audio.liken.sh-reg.sock")
	nested := filepath.Join(registry, "csi", "driver-reg.sock")
	leaveSocket(t, top)
	leaveSocket(t, nested)

	sweepPluginSockets()

	for _, path := range []string{top, nested} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("stat of %s returned %v, want the socket deleted", path, err)
		}
	}
}

func TestSweepKeepsOtherFiles(t *testing.T) {
	registry := kubeletRoot(t)
	driver := filepath.Join(filepath.Dir(registry), "plugins", "dra.sock")
	leaveSocket(t, driver)
	leaveSocket(t, filepath.Join(registry, "audio.liken.sh-reg.sock"))
	note := filepath.Join(registry, "note")
	if err := os.WriteFile(note, []byte("kept"), 0o644); err != nil {
		t.Fatalf("writing %s: %v", note, err)
	}

	sweepPluginSockets()

	for _, path := range []string{registry, note, driver} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("stat of %s: %v, want it kept", path, err)
		}
	}
}

func TestSweepAcceptsAMachineWithNoRegistry(t *testing.T) {
	registry := kubeletRoot(t)

	sweepPluginSockets()

	if _, err := os.Lstat(registry); !os.IsNotExist(err) {
		t.Errorf("stat of %s returned %v, want it absent so the kubelet creates it", registry, err)
	}
}
