package main

// A CSI driver or a DRA driver registers with the kubelet through a
// socket in plugins_registry. The directory is on podEphemeral, so a
// socket file that a pod left stays there across a reboot. When the
// kubelet starts, it dials every socket file in the directory, and it
// retries one that does not answer until the file is deleted. The
// driver's next pod replaces the file, but a machine that no longer
// runs that driver gets no next pod, and its kubelet logs an error
// every two minutes from then on.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/liken/machine"
)

// sweepPluginSockets deletes the registration sockets that an earlier
// boot left. It must run before k3s starts. No pod runs then, so no
// process listens on any of them. A restart of k3s without a reboot
// must not call it, because the drivers' pods keep running through one,
// and a driver creates its socket only when it starts.
//
// The search includes subdirectories, because the kubelet's does. A
// failure is printed and the boot continues, because a socket that
// stays costs only log lines.
func sweepPluginSockets() {
	registry := filepath.Join(roleMounts[machine.PodEphemeralRole].path, "plugins_registry")
	err := filepath.WalkDir(registry, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type() != fs.ModeSocket {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		fmt.Printf("liken: deleted %s, a socket from an earlier boot\n", path)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "liken: deleting the kubelet plugin sockets of an earlier boot: %v\n", err)
	}
}
