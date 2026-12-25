package simulate_test

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// histories is how many random histories the test runs, always from seed 0. So
// a failure is one of the change, and Go can cache the result. `make deep`
// runs more, and new ones. With the race detector, 200 take half of the time of this
// package, and the package has to stay under a minute of one CPU.
var histories = flag.Int("histories", 200, "how many random histories to run")

const steps = 150

// floors is how often each kind of event has to happen in floorHistories
// histories. A run of fewer histories has to reach its share, when the share
// is 20 or more. When a change of the generator makes one of them rare, the
// simulator would say less than it seems to. Each is about half of the present
// number.
const floorHistories = 4_000

var floors = map[string]int{
	"agents stopped by a full disk":                  1_900,
	"alert Damaged":                                  50,
	"alert Doubtful":                                 580,
	"copies whole again":                             1_900,
	"doubtful rows after an event":                   8_100,
	"announcements overtaken by a new life":          3_600,
	"announcements overtaken by a power cut":         880,
	"announcements overtaken by a wiped disk":        300,
	"announcements overtaken by an edit":             10_000,
	"quiet moments":                                  1_100,
	"alert DamagedLostRecord":                        90,
	"alert Future":                                   15,
	"alert SameStamp":                                5,
	"alert Site":                                     400,
	"alert Stray":                                    110,
	"alert WentBack":                                 53,
	"alert Unchecked":                                3,
	"bits flipped":                                   740,
	"bits flipped in a lost record":                  170,
	"bits flipped in a leaf":                         165,
	"bits flipped in a table and not in its index":   40,
	"entries of the index damaged":                   60,
	"bits flipped in a site":                         450,
	"bits flipped in a version":                      120,
	"changes followed":                               52_000,
	"comparisons complete":                           100_000,
	"comparisons incomplete":                         1_400,
	"agents stopped by a counter":                    2_400,
	"copies that rest":                               5_000,
	"counters set back":                              2_400,
	"disks that lie":                                 2_100,
	"disks wiped":                                    2_100,
	"edits":                                          40_000,
	"edits during an event":                          8_800,
	"edits told as overwritten":                      6_500,
	"fingerprints checked":                           14_000,
	"events with no damage so far":                   280_000,
	"kills":                                          3_500,
	"lost rows that the copy noticed":                250,
	"seconds of an import":                           5_000,
	"seconds of other writers":                       1_500,
	"reports of a safe removal with an older schema": 500,
	"large rows":                                     310,
	"lost records written":                           66_000,
	"messages":                                       1_000_000,
	"messages lost":                                  25_000,
	"messages repeated":                              3_300,
	"new sites":                                      4_000,
	"nodes removed safely":                           70,
	"old images restored":                            1_000,
	"old images restored unnoticed":                  380,
	"peers overflowed":                               3_300,
	"power cuts":                                     3_500,
	"reports of a safe eviction":                     790,
	"reports of a safe removal":                      510,
	"reports with nothing unsent":                    2_500,
	"objects that came late":                         400,
	"programs that caught up":                        3_600,
	"rows lost":                                      250,
	"versions lost":                                  330,
	"rows and versions lost":                         350,
	"doubtful rows named":                            22,
	"rows merged":                                    80_000,
	"rows renewed":                                   140,
	"rows that changed hands":                        1_100,
	"rows without a version":                         210,
	"programs that read their rows again":            900,
	"programs that outlived the agent":               5_000,
	"programs that asked again":                      10_400,
	"waits answered":                                 11_000,
	"waits ended by a new site":                      3_500,
	"rows that left with no checksum":                3_200,
	"bits flipped before the seal":                   48,
	"agents that died before they saved the list":    150,
	"agents that died before their messages":         2_500,
	// The oracle excuses these as damaged rows. They are too rare for a floor above zero,
	// and testdata/a-number-on-the-list-of-a-newer-file.json has one.
	"edits with a number on the list of a newer file": 0,
	"lists of checksums lost":                         9,
	// The oracle has a rule for these, so a long run has to use it.
	"edits on damaged contents that nobody can notice": 1,
	"rows written before the answer with them":         1_000,
	"rows astray before a comparison":                  500,
	"slow comparisons":                                 300,
	"peers that lost nothing during a comparison":      29_000,
	"seconds after a node started again":               15_000,
	"durable edits that lost, at an eviction":          19_000,
}

// ceilings is how often a check may leave something out in floorHistories
// histories, because a program wrote on top of a damaged version. More would
// mean that the excuse hides a fault. Each is some times the present number,
// which is below 10 for each, so that a change of the seeds does not fail the
// test. A run of fewer histories has the same ceilings.
var ceilings = map[string]int{
	"excused edits": 40,
	"excused keys":  30,
	// An answer names a row that the program did not lose, and the program reads it
	// again. Twice the present number.
	"rows named with no need": 5_500,
}

func TestEveryPropertyHoldsInRandomHistories(t *testing.T) {
	found := simulate.Search(simulate.Seeds{Count: uint64(*histories), Steps: steps, Workers: runtime.GOMAXPROCS(0)}, simulate.NewMemory)
	if found.Failure != "" {
		t.Fatalf("seed %d: %s\nrun ./search with -from %d -n 1 for the shrunk history", found.Seed, found.Failure, found.Seed)
	}
	for name, floor := range floors {
		if got, want := found.Stats[name], floor**histories/floorHistories; want >= 20 && got < want {
			t.Errorf("%s: got %d, want at least %d", name, got, want)
		}
	}
	for name, ceiling := range ceilings {
		if got, most := found.Stats[name], max(ceiling, ceiling**histories/floorHistories); got > most {
			t.Errorf("%s: got %d, want at most %d", name, got, most)
		}
	}
	known := map[string]bool{}
	for _, r := range reasons {
		known["allowed "+r.name] = true
		if got, most := found.Stats["allowed "+r.name], max(r.most, r.most**histories/floorHistories); got > most {
			t.Errorf("%s was the only reason %d times, want at most %d", r.name, got, most)
		}
	}
	for name := range found.Stats {
		if known[name] {
			continue
		}
		if _, ok := ceilings[name]; ok {
			continue
		}
		if _, ok := floors[name]; !ok {
			t.Errorf("%s: this kind of event has no floor", name)
		}
	}
}

func TestEveryPropertyHoldsInTheSavedHistories(t *testing.T) {
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("found %d histories in testdata, and error %v", len(files), err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			history, err := simulate.Load(file)
			if err != nil {
				t.Fatal(err)
			}
			if w := simulate.Run(history, simulate.NewMemory); w.Failure != "" {
				t.Error(w.Failure)
			}
			// Many of them are from the time before the network kept an order.
			loose := slices.Concat([]simulate.Step{{Kind: "loose"}}, history)
			if w := simulate.Run(loose, simulate.NewMemory); w.Failure != "" {
				t.Errorf("on a network that keeps no order: %s", w.Failure)
			}
		})
	}
}

func TestTheSameSeedGivesTheSameHistoryAndResult(t *testing.T) {
	run := func() (events []string, stats map[string]int) {
		w := simulate.RunLogged(simulate.Generate(7, steps), simulate.NewMemory, func(format string, args ...any) {
			events = append(events, format)
		})
		return events, w.Stats
	}
	events, stats := run()
	for range 5 {
		if e, s := run(); !slices.Equal(e, events) || !reflect.DeepEqual(s, stats) {
			t.Fatal("two runs of one seed differ")
		}
	}
}

// lying is a disk that says that it kept what it did not. The oracle does not
// know, so a history fails.
func lying() (simulate.Disk, error) {
	disk, err := simulate.NewMemory()
	if err == nil {
		disk.Lie()
	}
	return disk, err
}

func TestShrinkKeepsTheFailureAndDropsTheRest(t *testing.T) {
	found := simulate.Search(simulate.Seeds{Count: 100, Steps: steps, Workers: 1}, lying)
	if found.Failure == "" {
		t.Fatal("no history found the disks that lie")
	}
	long := simulate.Generate(found.Seed, steps)
	short := simulate.Shrink(long, lying)
	if len(short) == 0 || len(short) > len(long)/3 {
		t.Errorf("got %d steps of %d", len(short), len(long))
	}
	if want, got := simulate.Run(long, lying).Kind(), simulate.Run(short, lying).Kind(); got != want {
		t.Errorf("the short history breaks %q, and the long one %q", got, want)
	}
}

func TestASavedHistoryIsTheSameWhenItIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	want := simulate.Generate(1, steps)
	if err := simulate.Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := simulate.Load(path)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %d steps and error %v, want the %d steps that were saved", len(got), err, len(want))
	}
}

func TestLoadNamesTheFileThatIsNoHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "reading the history " + path + ": unexpected end of JSON input"
	if _, err := simulate.Load(path); err == nil || err.Error() != want {
		t.Errorf("got error %v, want %s", err, want)
	}
}
