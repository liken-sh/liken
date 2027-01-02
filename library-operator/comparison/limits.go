package main

// limits.go handles a phase that stopped at its limit of 15 minutes. How far
// it came says how fast the machine was, and not what the program does, so
// only what both programs handled is compared.

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// What both programs log at the limit.
const limitReached = "reached its time limit"

// withoutUnfinished leaves out the differences of the files and titles that
// only one of the programs handled before its limit, and says how many there
// are. It changes nothing where no phase reached its limit.
func withoutUnfinished(out io.Writer, want, got outcome, found []difference) []difference {
	limited := false
	for side, steps := range map[string][]stepOutcome{"reference": want.Steps, "candidate": got.Steps} {
		for _, one := range steps {
			if strings.Contains(one.used.Output, limitReached) {
				limited = true
				fmt.Fprintf(out, "  %s %s in the %s, so only what both programs handled is compared\n", one.Name, limitReached, side)
			}
		}
	}
	if !limited {
		return found
	}
	// An attempt is a row for each file or title that a phase handled.
	const attempts = "attempts"
	handled, one := 0, map[string]bool{}
	for _, key := range union(want.Tables[attempts], got.Tables[attempts]) {
		row, held := want.Tables[attempts][key]
		other, alsoHeld := got.Tables[attempts][key]
		switch {
		case held && alsoHeld:
			handled++
		case held:
			one[nameOf(row)] = true
		default:
			one[nameOf(other)] = true
		}
	}
	rest := slices.DeleteFunc(slices.Clone(found), func(d difference) bool {
		for name := range one {
			if d.names(name) {
				return true
			}
		}
		return false
	})
	fmt.Fprintf(out, "  %d attempts are in both, and %d files and titles are left out because only one program came to them, with %d differences\n", handled, len(one), len(found)-len(rest))
	return rest
}

// nameOf is the file or the title of an attempt, without the quotes.
func nameOf(attempt map[string]string) string {
	if name, err := strconv.Unquote(attempt["item"]); err == nil {
		return name
	}
	return attempt["item"]
}
