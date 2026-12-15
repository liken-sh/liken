package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/liken/machine"
	"golang.org/x/sys/unix"
)

type fluxSlot struct {
	name    string
	dir     string
	release *machine.Release
}

// Protected by the fetcher's lock. This cache lives for one operator
// process. In particular, a restarted pod cannot inherit checkedID
// from the Machine it reads out of the API.
type fluxPayloadCheck struct {
	key          string
	running      bool
	problem      string
	watchProblem string
	requested    bool
}

// A release may still have its old document after an interrupted copy.
// Notice replaced files even if an inotify wake is still queued. Ignore
// access times because this check reads the files itself.
func fluxPayloadKey(requestID string, s *machine.FluxSyncTransferStatus, slots [2]fluxSlot) (string, string) {
	h := sha256.New()
	fmt.Fprintf(h, "%s %s %s %s\n", requestID, s.BootID, s.SlotA, s.SlotB)
	for _, slot := range slots {
		files := []string{machine.LayerName, machine.LayerSidecarName}
		for _, artifact := range slot.release.Artifacts {
			if !filepath.IsLocal(artifact.Name) || filepath.Base(artifact.Name) != artifact.Name {
				return "", fmt.Sprintf("Check the artifact names in slot %s", slot.name)
			}
			files = append(files, artifact.Name)
		}
		for _, name := range files {
			var st unix.Stat_t
			if err := unix.Lstat(filepath.Join(slot.dir, name), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
				return "", fmt.Sprintf("Check %s in slot %s for a missing or unreadable file", name, slot.name)
			}
			fmt.Fprintf(h, "%d %d %d %v %v\n", st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim)
		}
	}
	return string(h.Sum(nil)), ""
}

func (f *fetcher) checkFluxPayload(requestID string, s *machine.FluxSyncTransferStatus, slots [2]fluxSlot) string {
	if f == nil {
		return "Waiting for the release verifier"
	}
	key, problem := fluxPayloadKey(requestID, s, slots)
	if problem != "" {
		return problem
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	check := &f.fluxPayload
	if check.watchProblem != "" {
		return check.watchProblem
	}
	const pending = "Verifying the release artifacts and deployment layer on both slots"
	if f.busy || check.running {
		return pending
	}
	if check.key == key {
		return check.problem
	}

	// Hashing the two system images can outlast the heartbeat deadline.
	// At most one worker runs. If a new request arrives while it works,
	// its completion wakes the pass that starts checking the new one.
	check.key, check.running = key, true
	go func() {
		problem := verifyFluxPayload(slots)
		f.mu.Lock()
		check.running = false
		if check.key == key {
			check.problem = problem
		}
		f.mu.Unlock()
		if f.wake != nil {
			f.wake()
		}
	}()
	return pending
}

func verifyFluxPayload(slots [2]fluxSlot) string {
	for _, slot := range slots {
		verified := make(map[string]bool)
		for _, artifact := range slot.release.Artifacts {
			if err := verifySlotFile(artifact, filepath.Join(slot.dir, artifact.Name)); err != nil {
				return fmt.Sprintf("Check %s in slot %s against release.yaml", artifact.Name, slot.name)
			}
			verified[artifact.Name] = true
		}
		for _, name := range []string{"vmlinuz", "microcode.cpio", "boot.cpio", "liken.sqfs"} {
			if !verified[name] {
				return fmt.Sprintf("The release in slot %s does not list %s", slot.name, name)
			}
		}
		sidecar, err := os.ReadFile(filepath.Join(slot.dir, machine.LayerSidecarName))
		if err != nil {
			return fmt.Sprintf("Cannot read %s in slot %s", machine.LayerSidecarName, slot.name)
		}
		digest, err := machine.ParseLayerSidecar(sidecar)
		if err != nil {
			return fmt.Sprintf("Check %s in slot %s", machine.LayerSidecarName, slot.name)
		}
		layer, err := os.Open(filepath.Join(slot.dir, machine.LayerName))
		if err != nil {
			return fmt.Sprintf("Cannot read %s in slot %s", machine.LayerName, slot.name)
		}
		err = machine.VerifyLayer(digest, layer)
		layer.Close()
		if err != nil {
			return fmt.Sprintf("Check %s in slot %s against %s", machine.LayerName, slot.name, machine.LayerSidecarName)
		}
	}
	return ""
}
