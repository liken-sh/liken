package main

import (
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/liken-sh/liken/sqlite-operator"

// goFiles are the sources of a package, without its tests.
func goFiles(t *testing.T, dir string) (files []string) {
	t.Helper()
	all, err := filepath.Glob(path.Join(dir, "*.go"))
	check(t, err)
	return slices.DeleteFunc(all, func(name string) bool { return strings.HasSuffix(name, "_test.go") })
}

// needs lists the sources of a program, with those of each package of this
// module that it imports.
func needs(t *testing.T, program string) (files []string) {
	t.Helper()
	seen := map[string]bool{program: true}
	for left := []string{program}; len(left) > 0; left = left[1:] {
		for _, name := range goFiles(t, left[0]) {
			files = append(files, name)
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			check(t, err)
			for _, i := range file.Imports {
				dir, local := strings.CutPrefix(strings.Trim(i.Path.Value, `"`), module+"/")
				if local && !seen[dir] {
					seen[dir] = true
					left = append(left, dir)
				}
			}
		}
	}
	return files
}

// lines gives the words of each line of a file, without the comments.
func lines(t *testing.T, name string) (list [][]string) {
	t.Helper()
	data, err := os.ReadFile(name)
	check(t, err)
	for line := range strings.Lines(string(data)) {
		if words := strings.Fields(line); len(words) > 0 && !strings.HasPrefix(words[0], "#") {
			list = append(list, words)
		}
	}
	return list
}

func inside(name, dir string) bool { return strings.HasPrefix(name, strings.TrimSuffix(dir, "/")+"/") }

// TestEachDockerfileCopiesWhatItBuilds finds an import that builds here and not
// in the image. Each file copies its packages by name.
func TestEachDockerfileCopiesWhatItBuilds(t *testing.T) {
	ignored := lines(t, ".dockerignore")
	for dockerfile, program := range map[string]string{"Dockerfile": ".", "Dockerfile.cli": "cli"} {
		var copied []string
		for _, words := range lines(t, dockerfile) {
			if words[0] == "COPY" && !strings.HasPrefix(words[1], "--from=") {
				copied = append(copied, words[1:len(words)-1]...)
			}
		}
		for _, name := range needs(t, program) {
			if !slices.ContainsFunc(copied, func(from string) bool {
				matches, _ := path.Match(from, name)
				return matches || inside(name, from)
			}) {
				t.Errorf("%s builds with %s and does not copy it", dockerfile, name)
			}
			if slices.ContainsFunc(ignored, func(words []string) bool { return words[0] == name || inside(name, words[0]) }) {
				t.Errorf("%s builds with %s, and .dockerignore leaves it out", dockerfile, name)
			}
		}
	}
}
