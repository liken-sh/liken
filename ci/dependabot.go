package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// dependabotFile is the path of the generated Dependabot configuration.
// GitHub reads the configuration only from this path.
const dependabotFile = ".github/dependabot.yml"

// dependabotEntry is one ecosystem that Dependabot updates, with every
// directory that holds one of its manifests.
type dependabotEntry struct {
	Ecosystem   string
	Directories []string
}

// Dependabot renders the Dependabot configuration, with one entry for
// each ecosystem. The gomod entry lists each directory with a go.mod,
// the cargo entry each directory with a Cargo.lock, and the
// github-actions entry the repository root, for .github/workflows, and
// each composite action in .github/actions. Dependabot opens a security
// update only for a directory that the configuration lists, so
// `generate -check` fails at a commit that adds a module, a crate, or
// an action without its directory. A member of a Cargo workspace has no
// Cargo.lock, and the workspace's directory covers it. The template,
// dependabot.yml.tmpl, explains the settings of each entry.
func Dependabot(root string) ([]byte, error) {
	files, err := sourceFiles(root)
	if err != nil {
		return nil, err
	}
	var modules, crates []string
	actions := []string{"/"}
	for _, file := range files {
		name := path.Base(file)
		if matched, _ := path.Match(".github/actions/*/action.y*ml", file); matched {
			actions = append(actions, path.Join("/", path.Dir(file)))
			continue
		}
		if name != "go.mod" && name != "Cargo.lock" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, file)); errors.Is(err, fs.ErrNotExist) {
			// git can list a file that is deleted from the working tree.
			continue
		} else if err != nil {
			return nil, err
		}
		dir := path.Join("/", path.Dir(file))
		if name == "go.mod" {
			modules = append(modules, dir)
		} else {
			crates = append(crates, dir)
		}
	}
	var entries []dependabotEntry
	for _, entry := range []dependabotEntry{{"gomod", modules}, {"cargo", crates}, {"github-actions", actions}} {
		if len(entry.Directories) == 0 {
			continue
		}
		slices.Sort(entry.Directories)
		entries = append(entries, entry)
	}
	return render("dependabot.yml.tmpl", entries)
}
