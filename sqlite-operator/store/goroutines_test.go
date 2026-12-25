package store

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
)

var (
	onlySeveral     = flag.Bool("several.goroutines", false, "leave out the tests that say they have one goroutine, for a run with the race detector")
	checkGoroutines = flag.Bool("goroutines.check", false, "run all tests one after the other, and fail also when one says that it has one goroutine and starts another")
	countGoroutines = flag.Bool("goroutines.count", false, "print how many goroutines each of those tests started, for -goroutines.check")
)

const startedLine = "goroutines started by "

// oneGoroutine is for a test that starts nothing beside itself. The race detector finds
// nothing in it, except in state that it shares with another test, and makes it several
// times slower. `make deep-race` runs all tests with the detector. A test that does
// not call this runs with the race detector on each push. `make deep-race` finds a test
// that calls it and starts a goroutine, or lets the store or database/sql start one. The
// call comes after t.Parallel, because other tests run until that returns.
func oneGoroutine(t *testing.T) {
	t.Helper()
	if *onlySeveral {
		t.Skip("it has one goroutine: make deep-race runs it with the race detector")
	}
	if *countGoroutines {
		runtime.GC() // The first one starts the goroutines of the collector.
		before := goroutinesCreated()
		t.Cleanup(func() { fmt.Printf("\n%s%s %d\n", startedLine, t.Name(), goroutinesCreated()-before) })
	}
}

// goroutinesCreated also counts those that ended.
func goroutinesCreated() uint64 {
	sample := []metrics.Sample{{Name: "/sched/goroutines-created:goroutines"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

// The other subtests of a parallel test run in between, so a test with more goroutines
// than expected runs again alone.
func TestATestWithOneGoroutineStartsNoOther(t *testing.T) {
	if !*checkGoroutines {
		t.Skip("it runs every test again, one after the other: make deep-race")
	}
	more, tests := testsWithMore(t, ".")
	if tests < 100 {
		t.Errorf("only %d tests said how many goroutines they started", tests)
	}
	for name := range more {
		if alone, _ := testsWithMore(t, "^"+name+"$"); alone[name] != 0 {
			t.Errorf("%s started %d goroutines beside its subtests, so it may not call oneGoroutine", name, alone[name])
		}
	}
}

// testsWithMore runs tests in another process, and says how many goroutines too many each
// of them started. t.Run starts one for each subtest, and the output has a line for each.
func testsWithMore(t *testing.T, run string) (more map[string]int, tests int) {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.v", "-test.parallel=1", "-goroutines.count", "-test.run", run)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Errorf("%v\n%s", err, output)
	}
	more = map[string]int{}
	subtests := map[string]int{}
	for line := range strings.Lines(string(output)) {
		if name, is := strings.CutPrefix(line, "=== RUN   "); is {
			if parent, _, sub := strings.Cut(name, "/"); sub {
				subtests[parent]++
			}
		}
		var name string
		var started int
		if n, _ := fmt.Sscanf(line, startedLine+"%s %d", &name, &started); n == 2 {
			if tests++; started != subtests[name] {
				more[name] = started - subtests[name]
			}
		}
	}
	return more, tests
}
