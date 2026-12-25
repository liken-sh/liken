package main

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

var leakRounds = flag.Int("leak.rounds", 6, "how often the test of the descriptors opens, damages, repairs, and closes a copy")

// descriptors counts what this process has open, by kind.
func descriptors(t *testing.T) map[string]int {
	const own = "/proc/self/fd"
	entries, err := os.ReadDir(own)
	check(t, err)
	kinds := map[string]int{}
	for _, e := range entries {
		to, err := os.Readlink(filepath.Join(own, e.Name()))
		if err != nil {
			continue // the one of ReadDir
		}
		kind, _, _ := strings.Cut(to, ":")
		if strings.HasPrefix(to, "/") {
			kind = "file " + filepath.Base(to)
		} else if strings.Contains(to, "inotify") {
			kind = "inotify"
		}
		kinds[kind]++
	}
	return kinds
}

// TestARepairLeavesNothingOpen is not parallel, because it counts for the whole process.
// The kernel allows a user few watches of files, so one of them for each repair would
// stop the agent of a node after a month.
func TestARepairLeavesNothingOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		waits bool
		stays bool // the agent, which only closes and opens the copy
	}{
		{"a repair", false, true},
		{"a repair that waits for its disk", true, true},
		{"a repair, and the end of the agent", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "b-keeper")
			b := w.nodes["b-keeper"]
			b.mayEnd, b.disk = true, newBadDisk(t, b.dir)
			b.free = func(string) (int64, error) {
				if b.disk.takesNothing() {
					return 0, nil
				}
				return math.MaxInt64 / 2, nil
			}
			round := func(i int) {
				if i == 0 || !tc.stays {
					b.start().use()
				}
				b.set("row", i)
				b.closes(errReadable, func() { // This error opens the copy again with no pause.
					b.breakHeader()
					if tc.waits {
						b.disk.refuse(unix.ENOSPC)
					}
				})
				if tc.waits {
					b.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
					b.disk.takesAll()
					b.agent.Load().space.look() // It comes every 10 seconds.
				}
				eventually(t, "the file was repaired", func() bool { return b.repaired() && len(b.keptFiles(incompleteFile, salvagedFile)) == i+1 })
				if !tc.stays {
					b.stop()
				}
			}
			const warm = 2 // The first ones open what stays, such as the shared watch.
			for i := range warm {
				round(i)
			}
			// A copy at rest has the fewest files open. When something else opens one for a
			// moment, this counts one too many, but a leak would leave one for each round.
			eventually(t, "the copy rests", func() bool { return !tc.stays || b.rests() })
			before, routines := descriptors(t), runtime.NumGoroutine()
			for i := range *leakRounds {
				round(warm + i)
			}
			var after map[string]int
			eventually(t, fmt.Sprintf("no more is open than before, %v", before), func() bool {
				after = descriptors(t)
				for kind, count := range after {
					if count > before[kind] {
						return false
					}
				}
				return true
			})
			eventually(t, "the goroutines ended", func() bool { return runtime.NumGoroutine() <= routines+2 })
			t.Logf("after %d rounds: %v, goroutines %d and %d", *leakRounds, after, routines, runtime.NumGoroutine())
		})
	}
}

// TestWhatOneCopyKeepsOpen says how much an agent needs. A pod has a mount, which is
// no descriptor of the agent, and each program that asks has a connection.
func TestWhatOneCopyKeepsOpen(t *testing.T) {
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	b.start()
	b.use()
	b.becomesWhole()
	var last int
	var sockets []*socket
	for _, pods := range []int{1, 50} {
		for len(sockets) < pods {
			sockets = append(sockets, b.notify())
			sockets[len(sockets)-1].send(`{"ready":{}}`)
			sockets[len(sockets)-1].answer()
		}
		all := descriptors(t)
		n := all["socket"] // An idle copy closes two of its three connections to the files.
		t.Logf("%d pods: %v", pods, all)
		if last > 0 {
			equal(t, n-last, 2*49) // This process also has the ends of the programs.
		}
		last = n
	}
}

const fewDescriptors = "SQLITE_OPERATOR_TEST_FEW_DESCRIPTORS"

// TestAnAgentWithoutDescriptors runs the test below in a process of its own, because the
// limit is for the whole process.
func TestAnAgentWithoutDescriptors(t *testing.T) {
	t.Parallel()
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEachOpenWithoutADescriptor$", "-test.v")
	c.Env = append(os.Environ(), fewDescriptors+"=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestEachOpenWithoutADescriptor closes a copy and leaves the process too few descriptors
// to open it again, or to repair it. This says nothing about the file or the disk.
func TestEachOpenWithoutADescriptor(t *testing.T) {
	if os.Getenv(fewDescriptors) == "" {
		t.Skip("TestAnAgentWithoutDescriptors runs it in a process of its own")
	}
	var normal unix.Rlimit
	check(t, unix.Getrlimit(unix.RLIMIT_NOFILE, &normal))
	for _, damaged := range []bool{false, true} {
		for left := range 12 {
			t.Run(fmt.Sprintf("damaged %t, %d left", damaged, left), func(t *testing.T) {
				w := newWorld(t, "b-keeper")
				b := w.nodes["b-keeper"]
				b.start().use()
				b.becomesWhole()
				b.set("row", 7)
				defer unix.Setrlimit(unix.RLIMIT_NOFILE, &normal)
				if damaged {
					eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
					b.breakHeader()
				}
				b.ask(func(*live) error {
					check(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: limitThatLeaves(left), Max: normal.Max}))
					return errors.New("the test closes the copy")
				})
				eventually(t, "the copy opens, or its condition names the reason", func() bool {
					ready := b.condition(sqlite.Ready)
					return ready.Reason == "TooManyOpenFiles" || b.copyIs(true) && w.api.posted("CopyDamaged") > 0 == damaged
				})
				time.Sleep(300 * time.Millisecond) // for two more tries
				equal(t, w.api.posted(sqlite.DamagedFileNotKept), 0)
				for _, kind := range []string{sqlite.DiskFailed, sqlite.DiskFull} {
					equal(t, string(b.condition(kind).Status), "False")
				}
				if !damaged {
					equal(t, string(b.condition(sqlite.Damaged).Status), "False")
				}
				check(t, unix.Setrlimit(unix.RLIMIT_NOFILE, &normal))
				eventually(t, "the copy opens again", func() bool { return b.copyIs(true) && w.api.posted("CopyDamaged") > 0 == damaged })
				b.use().sees("row", 7)
				equal(t, b.saved().Finding, finding{})
				equal(t, len(b.keptFiles(unreadFile, incompleteFile, salvagedFile)) > 0, damaged)
			})
		}
	}
}

func (m *machine) condition(kind string) (found sqlite.Condition) {
	for _, c := range m.api.copies(m.w.t)[m.name].Status.Conditions {
		if c.Type == kind {
			found = c
		}
	}
	return found
}

// limitThatLeaves finds the limit under which so many numbers are free when the copy is
// closed. The kernel gives the lowest free number, and the limit is above the highest.
func limitThatLeaves(left int) uint64 {
	used := map[uint64]bool{}
	entries, _ := os.ReadDir("/proc/self/fd")
	for _, e := range entries {
		to, err := os.Readlink("/proc/self/fd/" + e.Name())
		if number, bad := strconv.ParseUint(e.Name(), 10, 64); bad == nil && err == nil && !strings.Contains(to, "database.sqlite") {
			used[number] = true
		}
	}
	limit := uint64(0)
	for ; left > 0 || used[limit]; limit++ {
		if !used[limit] {
			left--
		}
	}
	return limit
}
