//go:build !likenprofile

package profile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOrdinaryBuildCreatesNoProfileDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "liken-profile")
	Start(dir)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("checking for the profile directory returned %v, want no directory", err)
	}
}
