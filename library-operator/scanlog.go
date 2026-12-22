package main

// scanlog.go holds the lines a walk and a rescan write about the facts they
// reopened. A gap count that grows says there is work, and these lines say
// why: a file replaced at its path, an output that is gone, or an art file
// asked of a show the season no longer maps.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// One line for each replaced file, with the size the probe record holds and
// the size on the volume, as the collector takes the folder. A replaced file
// is an event at human scale, one import at a time, so each one gets a line.
func (s *scanner) logReplaced(reopened reopenedFacts) {
	for _, file := range reopened.replaced {
		s.logf("replaced file %s: %d bytes in the probe record, %d on the volume",
			s.named(file.path), file.recorded, file.found)
	}
	for _, skipped := range reopened.skippedShows {
		s.logf("%s: %s", s.named(skipped.path), skipped.reason)
	}
}

// One line of counts for the read, and none where it reopened nothing. The
// missing outputs get a count for each fact and no line each, because one
// deleted tree of tiles or art can be thousands of them. The attempts of
// files that are gone are in the line too, though they reopen nothing,
// because the read leaves them out the same way.
func (s *scanner) logReopened(reopened reopenedFacts) {
	if len(reopened.replaced) == 0 && reopened.missingTotal() == 0 && reopened.reshown == 0 && reopened.gone == 0 {
		return
	}
	s.logf("reopened the facts of %d replaced files, %d missing outputs%s, and %d art files of another show, "+
		"and left out %d attempts of files that are gone",
		len(reopened.replaced), reopened.missingTotal(), missingByFact(reopened.missing), reopened.reshown, reopened.gone)
}

// The counts of the missing outputs, by the name of the fact, as in
// " (1 poster, 2 trickplay)".
func missingByFact(missing map[string]int) string {
	if len(missing) == 0 {
		return ""
	}
	var counts []string
	for _, fact := range slices.Sorted(maps.Keys(missing)) {
		counts = append(counts, fmt.Sprintf("%d %s", missing[fact], fact))
	}
	return " (" + strings.Join(counts, ", ") + ")"
}
