package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// fileName is the style's directory, the program number, and the name.
var fileName = regexp.MustCompile(`^([a-z0-9]+(?:-[a-z0-9]+)*)/([0-9]{1,3})-([a-z0-9]+(?:-[a-z0-9]+)*)\.txt$`)

// loadPatterns reads every file, in the order of the programs. When it can't
// use some, the error names each of them.
func loadPatterns(directory string) ([]pattern, error) {
	files, err := texts(directory)
	if err != nil {
		return nil, fmt.Errorf("reading the patterns in %s: %w", directory, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s has no patterns, want some such as rock/001-straight-eighths.txt", directory)
	}
	named := func(name string) (string, bool) {
		for file, text := range files {
			if parts := fileName.FindStringSubmatch(file); parts != nil && parts[3] == name {
				return text, true
			}
		}
		return "", false
	}
	var patterns []pattern
	var failed []error
	taken := map[string]string{}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		p, err := load(path, files[path], named)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", path, err))
			continue
		}
		for _, claim := range []string{fmt.Sprintf("the program %d", p.program), fmt.Sprintf("the name %q", p.name)} {
			if other, ok := taken[claim]; ok {
				failed = append(failed, fmt.Errorf("%s: %s already has %s, choose another", path, other, claim))
			}
			taken[claim] = path
		}
		patterns = append(patterns, p)
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("the bass can't use these files in %s:\n%w", directory, errors.Join(failed...))
	}
	slices.SortFunc(patterns, func(a, b pattern) int { return cmp.Compare(a.program, b.program) })
	return patterns, nil
}

// texts reads the files below a directory, by their path in it.
func texts(directory string) (map[string]string, error) {
	files, read := os.DirFS(directory), map[string]string{}
	return read, fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := fs.ReadFile(files, path)
		read[path] = string(text)
		return err
	})
}

func load(path, text string, named func(string) (string, bool)) (pattern, error) {
	parts := fileName.FindStringSubmatch(path)
	if parts == nil {
		return pattern{}, errors.New("the file's name isn't <style>/<program>-<name>.txt in lowercase letters, digits, and hyphens, such as rock/001-straight-eighths.txt")
	}
	program, _ := strconv.Atoi(parts[2])
	if program < 1 || program > 128 {
		return pattern{}, fmt.Errorf("the program is %d, want 1 to 128", program)
	}
	p, err := parse(text, named)
	if err != nil {
		return pattern{}, err
	}
	p.style, p.program, p.name = parts[1], program, parts[3]
	return p, nil
}

// describe writes the list that the operator shows in status.patterns.
func describe(patterns []pattern) string {
	var list strings.Builder
	list.WriteString("patterns:\n")
	for _, p := range patterns {
		// The names have only letters, digits, and hyphens, and quotes keep
		// one such as 1-2 or no a string.
		fmt.Fprintf(&list, "  - { name: %q, style: %q, program: %d, beats: %d, unit: %d, quarterNotesPerMinute: %d }\n",
			p.name, p.style, p.program, p.beats, p.unit, p.quarterNotesPerMinute)
	}
	return list.String()
}
