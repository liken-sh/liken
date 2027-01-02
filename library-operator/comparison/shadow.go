package main

// shadow.go walks a real library with one program or more, each into a catalog
// of its own, and compares the catalogs. Nothing that is in use changes: the
// volume is mounted read-only, and each program starts from a copy of the live
// catalog, which a fake agent serves.
//
// The command runs in a pod that is like the scan container of a library's
// Job, with the same environment. It prints how many things differ and never
// which, because the names are those of somebody's library.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

type shadow struct {
	live     string
	schema   string
	work     string
	empty    bool
	details  string
	limit    time.Duration
	programs []string // the first is the one that is right
}

func runShadow(ctx context.Context, arguments []string, out io.Writer) (same bool, err error) {
	var s shadow
	flags := flag.NewFlagSet("shadow", flag.ExitOnError)
	flags.StringVar(&s.live, "live", "", "the directory of the live catalog, mounted read-only")
	flags.StringVar(&s.schema, "schema", "/schema.sql", "schema/catalog.sql of the release that the live catalog has")
	flags.StringVar(&s.work, "work", "/work", "an empty directory for the copies")
	flags.BoolVar(&s.empty, "empty", false, "start from an empty catalog, as a new Library does, and not from the live one")
	flags.StringVar(&s.details, "details", "", "write every difference to this file, with the names of the library")
	flags.DurationVar(&s.limit, "limit", 2*time.Hour, "how long one walk can take")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: comparison shadow [flags] REFERENCE [CANDIDATE]")
		flags.PrintDefaults()
	}
	_ = flags.Parse(arguments)
	if s.programs = flags.Args(); len(s.programs) == 0 || s.live == "" {
		flags.Usage()
		return false, errors.New("give -live and at least one program")
	}
	return s.compare(ctx, out)
}

// walked is one program's walk.
type walked struct {
	program string
	used    ended
	after   outcome
	again   []difference // what a second walk changed
}

func (s *shadow) compare(ctx context.Context, out io.Writer) (bool, error) {
	// The environment is the one of the walk, and GOMEMLIMIT in it is for the
	// program. The comparison holds two catalogs, and needs more.
	debug.SetMemoryLimit(math.MaxInt64)
	// A file of a real library can be new, so only a time since now is one that
	// a program wrote.
	writtenFrom = time.Now()
	started := filepath.Join(s.work, "live")
	if err := s.copyLive(ctx, started); err != nil {
		return false, err
	}
	var walks []walked
	var before outcome
	for at, path := range s.programs {
		one, held, err := s.walk(ctx, started, fmt.Sprintf("walk-%d", at), path)
		if err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		before, walks = held, append(walks, one)
	}

	table := tabwriter.NewWriter(out, 2, 8, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(table, "program\texit code\ttime\tCPU\tpeak\trows\tchanged by a second walk\t")
	for _, one := range walks {
		fmt.Fprintf(table, "%s\t%d\t%s\t%s\t%.1f MB\t%d\t%d\t\n", filepath.Base(one.program), one.used.Code, one.used.Took.Round(time.Millisecond),
			one.used.CPU.Round(time.Millisecond), float64(one.used.Peak)/1e6, rowCount(one.after), len(one.again))
	}
	_ = table.Flush()

	sections := []section{}
	same := true
	for at, one := range walks {
		same = same && one.used.Code == walks[0].used.Code && len(one.again) == len(walks[0].again)
		sections = append(sections, section{fmt.Sprintf("the live catalog and %s", one.program), changes(before, one.after)},
			section{fmt.Sprintf("%s and its second walk", one.program), one.again})
		if at > 0 {
			found := changes(walks[0].after, one.after)
			sections = append(sections, section{fmt.Sprintf("%s and %s", walks[0].program, one.program), found})
			same = same && len(found) == 0
		}
	}
	for _, one := range sections {
		fmt.Fprintf(out, "%s: %d differences, %d of them with a name that is not UTF-8\n", one.name, len(one.found), notUTF8(one.found))
		counts(out, one.found)
	}
	return same, s.writeDetails(sections)
}

type section struct {
	name  string
	found []difference
}

// notUTF8 counts the differences that show a byte that is no text, which
// quoting writes as \x and two digits.
func notUTF8(found []difference) int {
	count := 0
	for _, one := range found {
		if strings.Contains(one.Where+one.Want+one.Got, `\x`) {
			count++
		}
	}
	return count
}

// counts prints how many differences there are of each kind.
func counts(out io.Writer, found []difference) {
	kinds := map[string]int{}
	for _, one := range found {
		kinds[one.Kind]++
	}
	for _, kind := range union(kinds, nil) {
		fmt.Fprintf(out, "  %s: %d\n", kind, kinds[kind])
	}
}

func (s *shadow) writeDetails(sections []section) error {
	if s.details == "" {
		return nil
	}
	var text bytes.Buffer
	for _, one := range sections {
		fmt.Fprintln(&text, one.name)
		report(&text, one.found, len(one.found)+1)
	}
	return os.WriteFile(s.details, text.Bytes(), 0o600)
}

// copyLive writes a copy of the live catalog as it is at one moment.
func (s *shadow) copyLive(ctx context.Context, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil || s.empty {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.live, "database.sqlite")+"?mode=ro&_pragma=busy_timeout(30000)")
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, filepath.Join(to, "database.sqlite")); err != nil {
		_ = db.Close()
		return fmt.Errorf("copying the live catalog: %w", err)
	}
	return db.Close()
}

// walk runs one program twice on its own copy. It returns the catalog before
// the first walk too.
func (s *shadow) walk(ctx context.Context, from, name, path string) (one walked, before outcome, err error) {
	dir := filepath.Join(s.work, name)
	catalog := filepath.Join(dir, "catalog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return one, before, err
	}
	if err := os.CopyFS(catalog, os.DirFS(from)); err != nil {
		return one, before, err
	}
	a, err := startAgent(ctx, catalog, s.schema)
	if err != nil {
		return one, before, err
	}
	defer func() { err = errors.Join(err, a.close()) }()
	if before.Tables, err = readTables(a.db, writtenFrom); err != nil {
		return one, before, err
	}
	one.program = path
	if one.used, err = s.scan(ctx, dir, "first", path); err != nil {
		return one, before, err
	}
	if one.after.Tables, err = readTables(a.db, writtenFrom); err != nil {
		return one, before, err
	}
	if _, err = s.scan(ctx, dir, "again", path); err != nil {
		return one, before, err
	}
	var last outcome
	if last.Tables, err = readTables(a.db, writtenFrom); err != nil {
		return one, before, err
	}
	one.again = changes(one.after, last)
	return one, before, nil
}

// scan runs the program in the environment of this process, with every place
// that it writes to under dir.
func (s *shadow) scan(ctx context.Context, dir, name, path string) (ended, error) {
	phases, art := filepath.Join(dir, name, "phases"), filepath.Join(dir, name, "art")
	if err := errors.Join(os.MkdirAll(phases, 0o755), os.MkdirAll(art, 0o755)); err != nil {
		return ended{}, err
	}
	limited, stop := context.WithTimeout(ctx, s.limit)
	defer stop()
	command := exec.CommandContext(limited, path, "scan")
	command.Env = append(os.Environ(), "LIBRARY_CATALOG_DATABASE="+filepath.Join(dir, "catalog"), "LIBRARY_PHASES="+phases,
		"LIBRARY_WALK_MARKS="+filepath.Join(phases, "walk-marks.sqlite"), "JOB_NAME=shadow-"+name)
	if os.Getenv("LIBRARY_ART") != "" {
		command.Env = append(command.Env, "LIBRARY_ART="+art)
	}
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	log, err := os.Create(filepath.Join(dir, name+".log"))
	if err != nil {
		return ended{}, err
	}
	defer log.Close()
	command.Stdout, command.Stderr = log, log
	used, err := measure(command, nil)
	if err != nil {
		return used, err
	}
	if failed, _ := filepath.Glob(filepath.Join(phases, "*.failed")); len(failed) > 0 {
		return used, fmt.Errorf("the walk failed: its log is %s", log.Name())
	}
	return used, limited.Err()
}
