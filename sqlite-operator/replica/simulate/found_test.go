package simulate_test

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// search looks for the bugs in random histories, to see how many that takes. A push
// only replays the saved ones.
var (
	search = flag.Bool("search", false, "look for the planted bugs in random histories")
	save   = flag.Bool("save", false, "with -search, save a short history of each bug that has none")
)

// budget is how many random histories may pass before the search gives a bug up.
const budget = 20_000

func TestTheSimulatorFindsEachPlantedBug(t *testing.T) {
	hidden := slices.DeleteFunc(slices.Clone(plantedBugs), func(b planted) bool { return len(b.without) == 0 })
	var mutants []mutant
	for _, bug := range plantedBugs {
		mutants = append(mutants, slices.Concat(bug.without, bug.patches))
	}
	for _, bug := range hidden {
		mutants = append(mutants, bug.without)
	}
	program, overlay := buildMutants(t, mutants)
	for i, bug := range plantedBugs {
		t.Run(bug.name, func(t *testing.T) {
			t.Parallel()
			if bug.test != "" {
				wantTestToFail(t, overlay, i+1, bug.test)
				return
			}
			_, missing := os.Stat(bug.history())
			switch {
			case *search:
				args := []string{"-n", strconv.Itoa(budget)}
				if *save && missing != nil {
					args = append(args, "-save", bug.history())
				}
				found := run(t, program, i+1, args...)
				if found.Failure == "" && missing != nil {
					t.Fatalf("the bug survived %d histories", found.Histories)
				}
				t.Logf("after %d histories: %s", found.Histories, cmp.Or(found.Failure, "not found, but the saved history finds it"))
			case missing != nil:
				t.Fatalf("no saved history finds this bug. To make one:\ngo test ./replica/simulate -run '^TestTheSimulatorFindsEachPlantedBug$/^%s$' -search -save", bug.name)
			default:
				if found := run(t, program, i+1, "-replay", bug.history()); found.Failure == "" {
					t.Error("the saved history does not find the bug any more. Delete it and make another one")
				}
				if found := run(t, program, 0, "-replay", bug.history()); found.Failure != "" {
					t.Errorf("the saved history fails with no bug: %s", found.Failure)
				}
			}
		})
	}
	// The other defence is not needed when there is no bug.
	for i, bug := range hidden {
		t.Run(bug.name+" without the bug", func(t *testing.T) {
			t.Parallel()
			if found := run(t, program, len(plantedBugs)+i+1, "-replay", bug.history()); found.Failure != "" {
				t.Errorf("the saved history fails with no bug: %s", found.Failure)
			}
		})
	}
}

// wantTestToFail runs one test of the replica package on a mutant.
func wantTestToFail(t *testing.T, overlay string, number int, name string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-overlay", overlay, "-run", "^"+name+"$", "..")
	cmd.Env = append(os.Environ(), mutantVariable+"="+strconv.Itoa(number))
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "--- FAIL: "+name) {
		t.Errorf("%s does not find the bug: %v\n%s", name, err, out)
	}
}

// run runs the program as one of its mutants. The mutant 0 is the real code.
func run(t *testing.T, program string, number int, args ...string) (found simulate.Found) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, append(args, "-quiet", "-workers", "1")...)
	cmd.Env = append(os.Environ(), mutantVariable+"="+strconv.Itoa(number))
	// The program ends when this pipe closes, also when a time limit ends the test.
	if _, err := cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running the simulator: %v\n%s", err, out)
	}
	if err := json.Unmarshal(out, &found); err != nil {
		t.Fatal(err)
	}
	return found
}

func write(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}
