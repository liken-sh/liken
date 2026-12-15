package machine

import (
	"errors"
	"os"
	"path/filepath"
)

// ReadFluxSlot identifies the release that can boot from this slot.
// The installer and downloader write release.yaml last, after checking
// the artifacts. The caller must check the digest against the catalog.
func ReadFluxSlot(dir string) (*Release, string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "release.yaml"))
	if err != nil {
		return nil, "", err
	}
	release, err := ParseRelease(raw)
	if err != nil {
		return nil, "", err
	}
	if !release.SupportsFluxSyncTransfer() {
		return nil, "", errors.New("the release cannot retire the local Flux sync file")
	}
	return release, "sha256:" + ManifestHash(raw), nil
}

// ReadBootID checks whether the boot changed while the operator
// verified init's acknowledgement.
func (t FactsTree) ReadBootID() (string, error) {
	booted, err := t.readTime("boot/time")
	if err != nil {
		return "", err
	}
	return BootID(BootStatus{Time: booted}), nil
}
