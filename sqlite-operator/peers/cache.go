package peers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const cacheLimit = 16 << 20
const cacheName = "peers.json"

func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return b, err
}

func readMembers(dir string) ([]Member, error) {
	raw, err := readLimited(filepath.Join(dir, cacheName), cacheLimit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []Member
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	for i, v := range items {
		if !valid(v) || i > 0 && items[i-1].Node >= v.Node {
			return nil, fmt.Errorf("invalid saved peer at index %d", i)
		}
	}
	return items, nil
}

// Sync the parent too, so a reboot cannot undo the rename.
func saveMembers(dir string, items []Member) error {
	b, err := json.Marshal(items)
	if err != nil {
		return err
	}
	if len(b) > cacheLimit {
		return fmt.Errorf("peer list exceeds %d bytes", cacheLimit)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".peers-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, cacheName)); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
