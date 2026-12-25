package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Recorded is the last counter that the agent saw in a copy, in a file
// outside the copy. A copy with a lower counter went back in time. Its
// directory is in /run, which is empty after a boot, so the file needs no
// sync.
type Recorded struct {
	Dir string
	// Name tells the copies apart, such as the UID of the Database.
	Name string
	// BootID guards against a directory that outlives the boot.
	BootID string
}

func (r Recorded) path() string { return filepath.Join(r.Dir, r.Name+".counter") }

// Read returns 0 when nothing was recorded during this boot.
func (r Recorded) Read() (int64, error) {
	data, err := os.ReadFile(r.path())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading the recorded counter: %w", err)
	}
	boot, number, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
	if boot != r.BootID {
		return 0, nil
	}
	counter, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("reading the recorded counter in %s: %w", r.path(), err)
	}
	return counter, nil
}

// Write records the counter. A reader finds the old file or the new one.
func (r Recorded) Write(counter int64) error {
	next := r.path() + ".new"
	err := os.WriteFile(next, fmt.Appendf(nil, "%s %d\n", r.BootID, counter), 0o600)
	if err == nil {
		err = os.Rename(next, r.path())
	}
	if err != nil {
		return fmt.Errorf("recording the counter: %w", err)
	}
	return nil
}
