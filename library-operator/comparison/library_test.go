package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The bytes of a tree, by path. The owners need root, so they are left out.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	held := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		held[path[len(root):]] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func libraryOf(t *testing.T, seed uint64) map[string]string {
	t.Helper()
	root := t.TempDir()
	w := makeWorld(librarySizes["small"], seed)
	if err := w.write(root).err; err != nil {
		t.Fatal(err)
	}
	return tree(t, root)
}

func TestASeedMakesOneLibrary(t *testing.T) {
	first, second, other := libraryOf(t, 1), libraryOf(t, 1), libraryOf(t, 2)
	if len(first) < 500 {
		t.Errorf("the library has %d files, want at least 500", len(first))
	}
	changed := 0
	for path, data := range first {
		if second[path] != data {
			t.Errorf("%s is another file in the second library", path)
		}
		if other[path] != data {
			changed++
		}
	}
	if changed == 0 {
		t.Error("another seed made the same library")
	}
}

func TestTheLargeLibraryHasItsNumbers(t *testing.T) {
	w := makeWorld(librarySizes["large"], 1)
	episodes := 0
	for _, s := range w.Series {
		episodes += len(s.Episodes)
	}
	if len(w.Films) != 1750 || episodes != 8580 {
		t.Errorf("the library has %d films and %d episodes, want 1750 and 8580", len(w.Films), episodes)
	}
}

// A walk that can't read one file fails, and then no phase after it works. So
// only the library "unreadable" has such a file.
func TestTheWalkCanReadEveryFileButInOneLibrary(t *testing.T) {
	for name, size := range map[string]librarySize{
		"small":      librarySizes["small"],
		"unreadable": librarySizes["unreadable"],
		// Every form of a film is in the first 300 of the large library.
		"large": {Films: 300, Series: 10, Episodes: 40, People: 200},
	} {
		root := t.TempDir()
		if err := makeWorld(size, 1).write(root).err; err != nil {
			t.Fatal(err)
		}
		found := 0
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if entry.IsDir() && filepath.Ext(path) == ".nfo" {
				found++
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if (found > 0) != size.Unreadable {
			t.Errorf("the library %s has %d folders with the name of an .nfo file", name, found)
		}
	}
}
