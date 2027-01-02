package main

// lognames.go finds the names of a library in the log of a program. People
// copy a log into a public issue, so a log line identifies a title only by its
// id in the catalog.

import (
	"path"
	"strconv"
	"strings"
)

// namesOf returns the titles, the people, and the names of files in a catalog.
// It takes those of some length with a space, because any log has words like
// "movie.nfo" or "Alien".
func namesOf(tables map[string]map[string]map[string]string) map[string]bool {
	names := map[string]bool{}
	for _, rows := range tables {
		for _, row := range rows {
			for _, column := range []string{"title", "name", "path"} {
				text, err := strconv.Unquote(row[column])
				if err != nil {
					continue
				}
				if column == "path" {
					text = path.Base(text)
				}
				if len(text) >= 8 && strings.Contains(text, " ") {
					names[text] = true
				}
			}
		}
	}
	return names
}

// linesWith returns the lines of a log that have one of the names.
func linesWith(names map[string]bool, log string) []string {
	var found []string
	for line := range strings.Lines(log) {
		for name := range names {
			if strings.Contains(line, name) {
				found = append(found, strings.TrimSpace(line))
				break
			}
		}
	}
	return found
}
