package peers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

// TestSavedPeersThatCannotBeRead starts without the API server, and then with
// it. The links must come up, and the next start must find a good list.
func TestSavedPeersThatCannotBeRead(t *testing.T) {
	for _, test := range []struct {
		name  string
		saved func([]Member) any
	}{
		{"cut short", func([]Member) any { return nil }},
		{"no address", func(m []Member) any { return []Member{{Node: "n0", PodUID: "uid-0"}, m[1]} }},
		{"one node twice", func(m []Member) any { return []Member{m[0], m[1], m[1]} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				saved, err := json.Marshal(test.saved(w.members))
				check(t, err)
				if test.saved(w.members) == nil {
					saved = []byte(`[{"Node":"n0"`)
				}
				path := filepath.Join(a.cfg.StateDir, cacheName)
				check(t, os.WriteFile(path, saved, 0o600))
				a.start(t)
				equal(t, a.Members(), w.members)
				got, err := readMembers(a.cfg.StateDir)
				check(t, err)
				equal(t, got, w.members)
			})
		})
	}
}

func TestTheSavedPeersAreTooLong(t *testing.T) {
	dir := t.TempDir()
	check(t, os.WriteFile(filepath.Join(dir, cacheName), nil, 0o600))
	check(t, os.Truncate(filepath.Join(dir, cacheName), cacheLimit+1))
	_, err := readMembers(dir)
	equal(t, err != nil, true)
}

// TestTheDiskTakesNoPeers has a list that cannot be saved. The links work, and
// the old list stays for the next start.
func TestTheDiskTakesNoPeers(t *testing.T) {
	for _, test := range []struct {
		name  string
		block func(t *testing.T, dir string)
	}{
		{"no new file", func(t *testing.T, dir string) { check(t, os.Chmod(dir, 0o500)) }},
		{"the name is a directory", func(t *testing.T, dir string) { check(t, os.Mkdir(filepath.Join(dir, cacheName), 0o700)) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				test.block(t, a.cfg.StateDir)
				a.start(t)
				equal(t, a.Members(), w.members)
				left, err := filepath.Glob(filepath.Join(a.cfg.StateDir, ".peers-*"))
				check(t, err)
				equal(t, len(left), 0)
			})
		})
	}
}
