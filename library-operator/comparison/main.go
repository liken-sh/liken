// Command comparison runs the programs of a library's Jobs in two builds, one
// on each of two copies of one library, and finds every difference: in the
// catalog, in the files, in the requests to the providers, in the messages on
// the bus, and in how each container ends.
//
// It needs root and Linux. The Makefile of library-operator has its targets:
//
//	make comparison                                     # builds the two programs
//	make compare                                        # every Job
//	make compare-fact FACT=films/nfo:overview+tagline   # two facts of one container
//
// The comparison with a real library is the command "comparison shadow"
// (shadow.go).
package main

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/liken-sh/liken/library-operator/comparison/clock"
)

// settings are what the flags say.
type settings struct {
	component   string // the directory library-operator
	work        string
	run         string // the directory of this run, under work
	held        []*os.File
	size        string
	seed        uint64
	speed       int
	limit       time.Duration
	reference   string
	candidate   string
	ported      string
	has         [][]string // the modes and facts of each candidate, for -ported present
	differences string
	left        []intended // what -differences writes
	jobs        string
	only        string
	second      bool
	examples    int
	plant       bool
	recording   string
	write       bool

	world *world
	steps []step
	last  []step // the containers that delete the libraries from the catalog
}

// speedOf is how fast the monotonic clock of a container runs. A phase with a
// limit on its time would reach it at a high speed on a busy machine, and then
// leave work that the other side does. So in a large library the phases that
// read the videos have the real clock, and their limit of 15 minutes. So does
// the reporter, which gives up a read of the catalog after 30 seconds.
func (s *settings) speedOf(one step) int {
	limited := 5
	phases := []string{"color", "dialogue"}
	if s.size == "large" {
		limited, phases = 1, append(phases, "probe", "trailer-files", "reporter")
	}
	if slices.Contains(phases, one.Name) {
		return min(s.speed, limited)
	}
	return s.speed
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "overlay" {
		// The Makefile builds the reference with this.
		path, err := clock.Overlay(os.Args[2], os.Args[3])
		end(err)
		fmt.Println(path)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 && os.Args[1] == "shadow" {
		same, err := runShadow(ctx, os.Args[2:], os.Stdout)
		end(err)
		if !same {
			os.Exit(1)
		}
		return
	}
	var set settings
	flag.StringVar(&set.component, "component", ".", "the directory library-operator of a checkout")
	flag.StringVar(&set.work, "work", "/work/comparison", "the directory for the libraries, the saved states, and the runs")
	flag.StringVar(&set.size, "size", "small", "the library: small, unreadable, or large")
	flag.Uint64Var(&set.seed, "seed", 1, "the seed of the library")
	flag.IntVar(&set.speed, "speed", 20, "how many times faster than the real clock the programs wait")
	flag.DurationVar(&set.limit, "limit", 30*time.Minute, "how long one container can take")
	flag.StringVar(&set.reference, "reference", "", "the program that is right, built with the clock of the comparison")
	flag.StringVar(&set.candidate, "candidate", "", "the program to compare with it, several with commas, or nothing to compare the reference with itself")
	flag.StringVar(&set.differences, "differences", "", "a file to write every difference to, in the form of testdata/intended.json")
	flag.StringVar(&set.ported, "ported", "", "what the candidate runs: modes and facts with commas, all, or present for those that it has. The reference runs the others")
	flag.StringVar(&set.jobs, "jobs", "", "the Jobs to run, with commas, or nothing for all of them")
	flag.StringVar(&set.only, "only", "", "only these containers, as films/nfo, or these facts, as films/nfo:overview+tagline")
	flag.BoolVar(&set.second, "second", true, "also run each side a second time, and after the other program")
	flag.IntVar(&set.examples, "examples", 5, "how many differences of each kind to print")
	flag.BoolVar(&set.plant, "plant", false, "change one thing at a time on one side, and check that the comparison finds it")
	flag.StringVar(&set.recording, "recording", "", "compare the candidate with what this file says the right program did, and run no reference")
	flag.BoolVar(&set.write, "write", false, "write the file of -recording from what the reference does")
	flag.Parse()

	same, err := set.compare(ctx, os.Stdout)
	end(err)
	if !same {
		os.Exit(1)
	}
}

func end(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "comparison:", err)
		os.Exit(2)
	}
}

func (s *settings) prepare() error {
	size, known := librarySizes[s.size]
	if !known {
		return fmt.Errorf("no size %q: give small, unreadable, or large", s.size)
	}
	if s.reference == "" && (s.recording == "" || s.write) {
		return errors.New("give the program that is right with -reference")
	}
	if s.recording != "" && (s.size != "small" || s.seed != 1 || s.jobs != "" || s.only != "") {
		return errors.New("a recording is of the whole small library with the seed 1, so give no other size, seed, or container")
	}
	s.world = makeWorld(size, s.seed)
	s.world.placeFolders()
	jobs, err := readJobs()
	if err != nil {
		return err
	}
	names := jobOrder
	if s.jobs != "" {
		names = strings.Split(s.jobs, ",")
	} else if s.last, err = steps(jobs, cleanupOrder); err != nil {
		return err
	}
	if s.steps, err = steps(jobs, names); err != nil {
		return err
	}
	if err := s.removeOldRuns(); err != nil {
		return err
	}
	s.run = filepath.Join(s.work, "runs", time.Now().Format("0102-150405")+fmt.Sprintf("-%d", os.Getpid()))
	return errors.Join(os.MkdirAll(s.run, 0o755), s.use(s.run))
}

// The runs that stay on the disk, and the builds of the comparison whose
// states do. A run has some copies of the library.
const keptRuns = 3

// use holds a directory for as long as this process runs, so another run that
// makes room leaves it alone.
func (s *settings) use(dir string) error {
	opened, err := os.Open(dir)
	if err != nil {
		return err
	}
	s.held = append(s.held, opened)
	return syscall.Flock(int(opened.Fd()), syscall.LOCK_SH)
}

func inUse(dir string) bool {
	opened, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer opened.Close()
	return errors.Is(syscall.Flock(int(opened.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func (s *settings) removeOldRuns() error {
	for _, kind := range []string{"runs", "states"} {
		held, err := os.ReadDir(filepath.Join(s.work, kind))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		age := func(entry os.DirEntry) time.Time {
			info, err := entry.Info()
			if err != nil {
				return time.Time{}
			}
			return info.ModTime()
		}
		slices.SortFunc(held, func(one, other os.DirEntry) int { return age(other).Compare(age(one)) })
		for _, old := range held[min(keptRuns-1, len(held)):] {
			dir := filepath.Join(s.work, kind, old.Name())
			if inUse(dir) {
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// library returns the state that every run starts from: the volumes, and an
// empty catalog.
func (s *settings) library() (string, error) {
	// The state belongs to this build of the comparison, because another one
	// can make another library.
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	parts := []string{self}
	if s.reference != "" {
		parts = append(parts, s.reference)
	}
	sum, err := sumOf(parts...)
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.work, "states", fmt.Sprintf("%s-%d-%s", s.size, s.seed, sum), "start")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), s.use(filepath.Dir(path))); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	staged := fmt.Sprintf("%s.partial-%d", path, os.Getpid())
	for _, claim := range []string{"claims/media", "claims/art", "root/phases", "root/var/lib/library-catalog"} {
		if err := os.MkdirAll(filepath.Join(staged, claim), 0o755); err != nil {
			return "", err
		}
	}
	if err := makeVolume(s.world, filepath.Join(staged, "claims/media")); err != nil {
		return "", err
	}
	return path, os.Rename(staged, path)
}

func sumOf(paths ...string) (string, error) {
	sum := sha256.New()
	for _, path := range paths {
		held, err := os.Open(path)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(sum, held)
		_ = held.Close()
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", sum.Sum(nil))[:12], nil
}

// programs returns what runs each step on the reference side and on the
// candidate side.
func (s *settings) programs() (reference, candidate func(step) program, err error) {
	right := program{Name: "reference", Path: s.reference}
	reference = func(step) program { return right }
	if s.candidate == "" {
		return reference, reference, nil
	}
	var others []program
	for at, path := range s.candidates() {
		other := program{Name: candidateName(at), Path: path, Candidate: true}
		if _, err := buildinfo.ReadFile(path); err != nil { // It is no Go program.
			if other.Preload, err = clock.Library(filepath.Join(s.work, "clock", runtime.GOARCH)); err != nil {
				return nil, nil, err
			}
		}
		others = append(others, other)
	}
	return reference, func(one step) program {
		for at, other := range others {
			if (s.recording != "" && s.ported == "") || s.ported == "all" || (s.ported == "present" && hasAll(s.has[at], one)) || hasAll(strings.Split(s.ported, ","), one) {
				return other
			}
		}
		return right
	}, nil
}

// printUsage writes what each container used on the two sides.
func printUsage(out io.Writer, want, got []stepOutcome, candidate func(step) program, steps []step) {
	table := tabwriter.NewWriter(out, 2, 8, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(table, "container\treference time\tcandidate time\treference CPU\tcandidate CPU\treference peak\tcandidate peak\trequests\tran by\t")
	for at, one := range want {
		if at >= len(got) {
			break
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%.1f MB\t%.1f MB\t%d\t%s\t\n", one.Name, one.used.Took.Round(time.Millisecond), got[at].used.Took.Round(time.Millisecond), one.used.CPU.Round(time.Millisecond), got[at].used.CPU.Round(time.Millisecond),
			float64(one.used.Peak)/1e6, float64(got[at].used.Peak)/1e6, len(one.Requests), candidate(steps[at]).Name)
	}
	_ = table.Flush()
}
