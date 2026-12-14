package machine

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// BeginNetworkTrial leaves even an older slot with just the proven
// manifest to boot. That slot cannot distinguish an attempted edit
// in staged.yaml from one it has never tried. Record the outcome of
// an interruption before handing control to the new network.
func (s ManifestStore) BeginNetworkTrial(raw []byte) error {
	staged, err := s.LoadStaged()
	if err != nil {
		return err
	}
	if len(raw) == 0 || ManifestHash(staged) != ManifestHash(raw) {
		return fmt.Errorf("the staged Machine changed during storage setup")
	}
	rejection := NewRejection(raw, "the machine restarted before proving the network change", time.Now().UTC())
	if err := s.Reject(rejection); err != nil {
		return err
	}
	return s.WriteAttempted(rejection.Hash)
}

// ResolveNetworkTrial promotes an edit after rejoin or rejects it for
// the supplied reason. Only the winner may act on the result.
// The operator and PID 1 can reach opposite decisions at the deadline.
// Lock the directory because promoting or rejecting replaces the files.
func (s ManifestStore) ResolveNetworkTrial(hash, reason string) (bool, error) {
	dir, err := os.Open(s.dir)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
		return false, err
	}
	attempted, err := s.LoadAttempted()
	if err != nil || hash == "" || hash != attempted {
		return false, err
	}
	raw, err := s.load(rejectedManifest)
	if err != nil || raw == nil || ManifestHash(raw) != hash {
		return false, err
	}
	if reason == "" {
		if err := os.Rename(filepath.Join(s.dir, rejectedManifest), filepath.Join(s.dir, provenManifest)); err != nil {
			return false, err
		}
		_ = os.Remove(filepath.Join(s.dir, rejectionNote))
	} else {
		previous, err := s.LoadProven()
		if err != nil {
			return false, err
		}
		if previous == nil {
			return false, fmt.Errorf("the network trial has no fallback manifest")
		}
		if _, _, err := ParseKnown(previous); err != nil {
			return false, fmt.Errorf("reading the fallback manifest: %w", err)
		}
		if err := s.writeRejection(NewRejection(raw, reason, time.Now().UTC())); err != nil {
			return false, err
		}
	}
	if err := os.Remove(filepath.Join(s.dir, attemptedMarker)); err != nil {
		return false, err
	}
	return true, syncDir(s.dir)
}
