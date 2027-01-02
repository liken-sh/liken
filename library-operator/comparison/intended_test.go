package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

var leftOut = intended{Differences: []difference{{"rows of movies", `"a"`, "", "(nothing)"}}, Containers: []string{"films/scan", "films/arrival"}, Reason: "a name that isn't UTF-8"}

func TestOnlyTheExactDifferenceIsIntended(t *testing.T) {
	a := allowedBy([]intended{leftOut}, "small", []string{"films/scan"})
	found := []difference{{"rows of movies", `"a"`, "x", "(nothing)"}, {"rows of movies", `"a"`, "x", "y"}, {"rows of movies", `"b"`, "x", "(nothing)"}, {"movies.title", `"a"`, "x", "(nothing)"}}
	if got := a.rest(found); len(got) != 3 {
		t.Errorf("rest = %+v, want the other three", got)
	}
}

func TestAnEntryCountsForTheContainersThatItNames(t *testing.T) {
	for name, test := range map[string]struct {
		ran            []string
		library        string
		list, required int
	}{
		"none of them":       {[]string{"films/nfo"}, "small", 0, 0},
		"one of them":        {[]string{"films/scan"}, "small", 1, 0},
		"all of them":        {[]string{"films/scan", "films/arrival"}, "small", 1, 1},
		"in another library": {[]string{"films/scan", "films/arrival"}, "large", 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			a := allowedBy([]intended{leftOut}, test.library, test.ran)
			if len(a.list) != test.list || len(a.required) != test.required {
				t.Errorf("allowedBy = %+v, want %d entries, %d of them required", a, test.list, test.required)
			}
		})
	}
}

func TestAnEntryWithoutAContainerDoesNotCountBesidesIt(t *testing.T) {
	alone := leftOut
	alone.Containers, alone.Without = []string{"films/probe"}, []string{"films/nfo"}
	for _, ran := range [][]string{{"films/probe"}, {"films/probe", "films/nfo"}} {
		if got := len(allowedBy([]intended{alone}, "small", ran).required); got != 2-len(ran) {
			t.Errorf("after %v: %d entries, want %d", ran, got, 2-len(ran))
		}
	}
}

func TestAnEntryThatIsGoneIsReported(t *testing.T) {
	var out bytes.Buffer
	a := allowedBy([]intended{leftOut}, "small", leftOut.Containers)
	if a.gone(&out, nil) != 1 || !strings.Contains(out.String(), `rows of movies: "a"`) {
		t.Errorf("gone wrote %q, want the entry", out.String())
	}
	if a.gone(&out, []difference{{"rows of movies", `"a"`, "x", "(nothing)"}}) != 0 {
		t.Error("gone reports an entry that is there")
	}
}

func TestAnEntryOfOneComparisonCountsOnlyThere(t *testing.T) {
	later := leftOut
	later.In = "candidate after reference"
	a := allowedBy([]intended{leftOut, later}, "small", leftOut.Containers)
	for name, want := range map[string][2]int{"": {1, 1}, "candidate after reference": {2, 1}, "cleanup": {1, 0}} {
		if one := a.in(name); len(one.list) != want[0] || len(one.required) != want[1] {
			t.Errorf("in %q: %d entries, %d of them required, want %v", name, len(one.list), len(one.required), want)
		}
	}
}

func TestEachDifferenceWithTheNameOfATitleIsIntended(t *testing.T) {
	a := allowedBy([]intended{{Names: []string{"A Film", "Caf\uFFFD", "Another"}, Containers: []string{"films/scan"}, Reason: "left out"}}, "small", []string{"films/scan"})
	found := []difference{{"requests", "films/nfo", "GET /A Film", absent}, {"messages on the bus", "films/close", "Caf\xe9/a.mkv", absent}, {"rows of files", `"A Fin/a.mkv"`, "x", absent}}
	if got := a.rest(found); len(got) != 1 || got[0].Where != `"A Fin/a.mkv"` {
		t.Errorf("rest = %+v, want the one of another title", got)
	}
	if got := a.gone(io.Discard, found); got != 1 {
		t.Errorf("gone = %d, want 1 for the name that no difference has", got)
	}
}

func TestTheListOfTheRepositoryIsComplete(t *testing.T) {
	if _, err := readIntended(intendedText); err != nil {
		t.Error(err)
	}
	if _, err := readIntended([]byte(`[{"containers":["films/nfo"],"differences":[{"kind":"files","where":"\"a\""}]}]`)); err == nil {
		t.Error("an entry with no reason is accepted")
	}
}
