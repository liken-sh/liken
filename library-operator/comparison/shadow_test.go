package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The agent of the live catalog has the file open, and nobody else can write
// the directory or a file in it.
func TestTheLiveCatalogIsCopiedFromAReadOnlyDirectory(t *testing.T) {
	live := t.TempDir()
	a, err := startAgent(t.Context(), live, "../schema/catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.close() })
	files, err := filepath.Glob(live + "/database.sqlite*")
	if err != nil || len(files) != 3 {
		t.Fatalf("the live catalog has the files %q, want the database, its log, and the index of the log: %v", files, err)
	}
	for _, path := range files {
		if err := os.Chmod(path, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(live, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(live, 0o755) })

	to := filepath.Join(t.TempDir(), "copy")
	s := shadow{live: live}
	if err := s.copyLive(context.Background(), to); err != nil {
		t.Fatal(err)
	}
	copied, err := startAgent(t.Context(), to, "../schema/catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = copied.close() })
	want, err := readTables(a.db, testBegan)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readTables(copied.db, testBegan)
	if err != nil {
		t.Fatal(err)
	}
	if found := compare(outcome{Tables: want}, outcome{Tables: got}); len(found) != 0 {
		t.Errorf("the copy differs: %+v", found)
	}
}

func TestTheCountsNameNoTitle(t *testing.T) {
	var out bytes.Buffer
	counts(&out, []difference{{"movies.title", "the-quiet-harbor", "A", "B"}, {"movies.title", "another", "A", "B"}})
	if got := out.String(); got != "  movies.title: 2\n" || strings.Contains(got, "harbor") {
		t.Errorf("counts = %q", got)
	}
}

func TestANameThatIsNotTextIsCountedApart(t *testing.T) {
	found := []difference{{"rows of files", quoted("Caf\xe9/a.mkv", testBegan), "x", absent}, {"rows of files", quoted("Café/a.mkv", testBegan), "x", absent}}
	if got := notUTF8(found); got != 1 {
		t.Errorf("notUTF8 = %d, want 1", got)
	}
}
