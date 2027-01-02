package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// importersOf lists the files of the operator's binary that import a package.
func importersOf(t *testing.T, imported string) (files []string) {
	t.Helper()
	check(t, filepath.WalkDir(".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && slices.Contains([]string{"cli", "docs", "lab", "storedump", "testdata"}, d.Name()) {
				return fs.SkipDir // other programs, and storedump, which only tests import
			}
			return err
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, i := range file.Imports {
			if i.Path.Value == `"`+imported+`"` {
				files = append(files, name)
			}
		}
		return nil
	}))
	return files
}

// TestTheSecondSQLiteIsOnlyForBackups keeps modernc.org/sqlite out of the
// processes that run all the time. Only the subcommand "read" opens a
// connection with it, and ends after its answer.
// store/storedump has it too, to write databases for tests, so no file of a
// program may import that package.
func TestTheSecondSQLiteIsOnlyForBackups(t *testing.T) {
	for imported, want := range map[string][]string{
		"modernc.org/sqlite": {"reads/pod/backup.go"},
		"github.com/liken-sh/liken/sqlite-operator/reads/pod":       {"read.go"},
		"github.com/liken-sh/liken/sqlite-operator/store/storedump": nil,
	} {
		if got := importersOf(t, imported); !slices.Equal(got, want) {
			t.Errorf("%s is in %v, want only %v", imported, got, want)
		}
	}
}
