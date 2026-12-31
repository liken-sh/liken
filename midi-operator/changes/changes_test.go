package changes

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const patience = 3 * time.Second

func watching(t *testing.T, directory string) *Watch {
	t.Helper()
	w, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	if err := w.Add(directory); err != nil {
		t.Fatal(err)
	}
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAChangeIsReported(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, directory string)
	}{
		{"a new file", func(t *testing.T, directory string) {
			must(t, os.WriteFile(filepath.Join(directory, "new.mid"), nil, 0o644))
		}},
		{"a file that is gone", func(t *testing.T, directory string) {
			must(t, os.Remove(filepath.Join(directory, "old.mid")))
		}},
		// Somebody lets everybody read it.
		{"a file with another mode", func(t *testing.T, directory string) {
			must(t, os.Chmod(filepath.Join(directory, "old.mid"), 0o600))
		}},
		{"a new directory", func(t *testing.T, directory string) {
			must(t, os.Mkdir(filepath.Join(directory, "rock"), 0o755))
		}},
		// The kubelet does this when a ConfigMap changes.
		{"a link that is replaced", func(t *testing.T, directory string) {
			must(t, os.Rename(filepath.Join(directory, "..data_tmp"), filepath.Join(directory, "..data")))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := t.TempDir()
			must(t, os.WriteFile(filepath.Join(directory, "old.mid"), nil, 0o644))
			must(t, os.Symlink("..2026_12_30", filepath.Join(directory, "..data_tmp")))
			w := watching(t, directory)
			c.change(t, directory)
			select {
			case <-w.Changed():
			case <-time.After(patience):
				t.Error("nobody reported the change")
			}
		})
	}
}

func TestADirectoryThatIsNotThere(t *testing.T) {
	w := watching(t, t.TempDir())
	if err := w.Add(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a directory that isn't there is watched")
	}
}
