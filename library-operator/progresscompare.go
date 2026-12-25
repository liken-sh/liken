package main

// progresscompare.go is the command progress-compare, which says whether
// copies of the progress store have the same rows. Nothing else can make that
// store again, so before a store takes the place of another one, a person must
// know that no copy has a play that the new one lacks (plan 122).
//
// The command only reads. A line names a row by a hash of its key, because the
// name of a Play has a title in it and other keys name people.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const progressCompareMode = "progress-compare"

const progressCompareUsage = `usage: library-operator progress-compare [--show-keys] [--all] [--wait=2m] COPY [COPY...]
       library-operator progress-compare --repair=N [--wait=2m] COPY COPY [COPY...]

Reads copies of the progress store, and says whether they have the same rows.
With one COPY, it prints the counts and checksums of that one. It writes to no
copy. A COPY is one of these:

  http://127.0.0.1:8081   the API of a Corrosion agent, as a port-forward gives it
  a file                  a backup, or a copy of the file of an agent, with an empty log
  a directory             the volume of a Database, in a pod that mounts it, while
                          its agent runs

A file that was copied from an agent that ran lacks the changes in its log, and
nothing in the file shows that. Use the address of the agent, or a backup.

Several copies of Corrosion are united first, by the rule by which the agents
unite them, and each copy is then compared with the union.

  --show-keys   print the keys of rows, which have titles and names of people
  --all         print every row to look at, and not the first 20 of each kind
  --wait=2m     how long the copies can take to answer; they are read at once

With --repair, it prints what copy N of Corrosion lacks, and changes nothing. The
output is the body of a POST to /v1/transactions of the agent of copy N: one
INSERT INTO crsql_changes for each cell, with the version and the agent that
wrote it first, so no copy sees a new change. Read it first. It has titles and
names of people.

The exit code is 0 when the copies are equal, 1 when they differ, and 2 when a
copy cannot be read whole or its rows and its change records do not agree.
`

// The answers of the command, as its exit code.
const (
	copiesEqual = iota
	copiesDiffer
	copiesUnproven
)

func runProgressCompare() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	code := progressCompare(stopped, os.Args[2:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func progressCompare(ctx context.Context, arguments []string, out, problems io.Writer) int {
	compared := &comparison{}
	wait, repaired := copyReadWait, 0
	var named []string
	for _, argument := range arguments {
		switch {
		case argument == "--show-keys":
			compared.showKeys = true
		case argument == "--all":
			compared.showAll = true
		case strings.HasPrefix(argument, "--wait="):
			var err error
			if wait, err = time.ParseDuration(strings.TrimPrefix(argument, "--wait=")); err != nil || wait <= 0 {
				fmt.Fprint(problems, progressCompareUsage)
				return copiesUnproven
			}
		case strings.HasPrefix(argument, "--repair="):
			var err error
			if repaired, err = strconv.Atoi(strings.TrimPrefix(argument, "--repair=")); err != nil || repaired < 1 {
				fmt.Fprint(problems, progressCompareUsage)
				return copiesUnproven
			}
		case strings.HasPrefix(argument, "-"):
			fmt.Fprint(problems, progressCompareUsage)
			return copiesUnproven
		default:
			named = append(named, argument)
		}
	}
	if len(named) == 0 || repaired > len(named) {
		fmt.Fprint(problems, progressCompareUsage)
		return copiesUnproven
	}
	if compared.copies = readProgressCopies(ctx, named, wait, repaired > 0, problems); compared.copies == nil {
		return copiesUnproven
	}
	if repaired > 0 {
		return compared.repair(repaired-1, out, problems)
	}
	report := bufio.NewWriter(out)
	compared.out = report
	code := compared.run()
	if err := report.Flush(); err != nil {
		fmt.Fprintln(problems, err)
		return copiesUnproven
	}
	return code
}

const copyReadWait = 2 * time.Minute

// readProgressCopies reads all copies at once, so that they are from nearly the
// same moment and one slow agent costs only its own time. It names each copy
// that it could not read whole, and then answers none.
func readProgressCopies(ctx context.Context, named []string, wait time.Duration, origins bool, problems io.Writer) []*progressCopy {
	bounded, done := context.WithTimeout(ctx, wait)
	defer done()
	copies, failures := make([]*progressCopy, len(named)), make([]error, len(named))
	var reads sync.WaitGroup
	for at, each := range named {
		reads.Go(func() { copies[at], failures[at] = readProgressCopy(bounded, each, origins) })
	}
	reads.Wait()
	for at, err := range failures {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("it did not answer whole within %v (--wait)", wait)
		}
		if err != nil {
			fmt.Fprintf(problems, "copy %d was not read: %v\n", at+1, err)
			copies = nil
		}
	}
	return copies
}

type comparison struct {
	copies   []*progressCopy
	showKeys bool
	showAll  bool
	out      io.Writer
}

func (c *comparison) run() int {
	for at, copied := range c.copies {
		c.describe(at, copied)
	}
	union, conflicts := c.reference()
	differ := false
	if len(c.copies) > 1 {
		differ = c.differences(union)
	}
	faulty := c.report(conflicts, "")
	for at, copied := range c.copies {
		faulty = c.report(copied.faults, fmt.Sprintf("copy %d, ", at+1)) || faulty
	}
	switch {
	case faulty:
		fmt.Fprintln(c.out, "\nresult: the lines above with \"fault\" must be explained before anybody trusts these copies")
		return copiesUnproven
	case differ:
		fmt.Fprintln(c.out, "\nresult: the copies differ")
		return copiesDiffer
	case len(c.copies) > 1:
		fmt.Fprintln(c.out, "\nresult: the copies are equal")
	}
	return copiesEqual
}

func (c *comparison) describe(at int, copied *progressCopy) {
	keeper := "sqlite-operator"
	if copied.corrosion {
		keeper = "Corrosion"
	}
	if copied.site != "" {
		keeper += ", site " + copied.site
	}
	fmt.Fprintf(c.out, "copy %d, of %s\n", at+1, keeper)
	if copied.awaited > 0 {
		fmt.Fprintf(c.out, "  its agent knows of %s that it does not have\n", counted(int(copied.awaited), "change"))
	}
	for _, name := range copied.lacks {
		fmt.Fprintf(c.out, "  %s is not in this copy, so its default counts\n", name)
	}
	c.sums(copied)
}

// sums prints the number of rows of each table and one hash over them.
func (c *comparison) sums(copied *progressCopy) {
	for _, shape := range progressShapes {
		count, sum := tableSum(copied.tables[shape.table])
		fmt.Fprintf(c.out, "  %-24s %8d rows  sha256 %s\n", shape.table, count, sum)
	}
}

// tableSum hashes the live rows in the order of their keys. Each row ends with
// a byte that quote() does not write into a value by itself.
func tableSum(rows map[string]*progressCopyRow) (int, string) {
	count, sum := 0, sha256.New()
	for _, key := range slices.Sorted(maps.Keys(rows)) {
		if row := rows[key]; row.live {
			count++
			io.WriteString(sum, row.text+"\x1e")
		}
	}
	return count, hex.EncodeToString(sum.Sum(nil))
}

// reference is what every copy is compared with: the union of the copies of
// Corrosion, or the first copy when there are none.
func (c *comparison) reference() (*progressCopy, []progressFault) {
	var clocked []*progressCopy
	for _, copied := range c.copies {
		if copied.corrosion {
			clocked = append(clocked, copied)
		}
	}
	switch len(clocked) {
	case 0:
		return c.copies[0], nil
	case 1:
		return clocked[0], nil
	}
	union, conflicts := uniteProgress(clocked)
	fmt.Fprintln(c.out, "the union of the copies of Corrosion")
	c.sums(union)
	return union, conflicts
}

// differences prints how each copy differs from the reference. It names a row
// when a person has to look at it: one that a single copy has, one that no
// copy has whole, and one that a copy still has after its deletion.
func (c *comparison) differences(reference *progressCopy) bool {
	differ := false
	for at, copied := range c.copies {
		for _, shape := range progressShapes {
			missing, other := 0, 0
			for key, wanted := range reference.tables[shape.table] {
				switch held := copied.tables[shape.table][key]; {
				case !wanted.live:
				case held == nil || !held.live:
					missing++
				case held.text != wanted.text:
					other++
				}
			}
			var deleted, unknown []string
			for key, held := range copied.tables[shape.table] {
				wanted := reference.tables[shape.table][key]
				switch {
				case !held.live || wanted != nil && wanted.live:
				case reference.corrosion && wanted != nil:
					deleted = append(deleted, key)
				default:
					unknown = append(unknown, key)
				}
			}
			if missing+other+len(deleted)+len(unknown) == 0 {
				continue
			}
			differ = true
			fmt.Fprintf(c.out, "copy %d, %s: %d rows missing, %d with other contents, %d too many\n",
				at+1, shape.table, missing, other, len(deleted)+len(unknown))
			c.look(shape.table, deleted, fmt.Sprintf("copy %d has it, and a newer change deleted it", at+1))
			others := "copy 1 does not"
			if reference.corrosion {
				others = "the copies of Corrosion never knew it"
			}
			c.look(shape.table, unknown, fmt.Sprintf("copy %d has it, and %s", at+1, others))
		}
	}
	for _, shape := range progressShapes {
		c.rare(reference, shape.table)
	}
	return differ
}

// rare names the rows that would be lost with one copy.
func (c *comparison) rare(reference *progressCopy, table string) {
	whole := make([][]string, len(c.copies))
	var nowhere []string
	for key, wanted := range reference.tables[table] {
		if !wanted.live {
			continue
		}
		holders := []int{}
		for at, copied := range c.copies {
			if held := copied.tables[table][key]; held != nil && held.live && held.text == wanted.text {
				holders = append(holders, at)
			}
		}
		switch len(holders) {
		case 0:
			nowhere = append(nowhere, key)
		case 1:
			whole[holders[0]] = append(whole[holders[0]], key)
		}
	}
	c.look(table, nowhere, "no copy has all of its newest values")
	for at, keys := range whole {
		c.look(table, keys, fmt.Sprintf("only copy %d has its newest values", at+1))
	}
}

const rowsShown = 20

// look prints the rows of one kind that a person has to look at.
func (c *comparison) look(table string, keys []string, why string) {
	slices.Sort(keys)
	for at, key := range keys {
		if at == rowsShown && !c.showAll {
			fmt.Fprintf(c.out, "  look at %d more rows of %s (--all prints them): %s\n", len(keys)-at, table, why)
			return
		}
		fmt.Fprintf(c.out, "  look at %s: %s\n", c.named(table, key), why)
	}
}

func (c *comparison) report(faults []progressFault, of string) bool {
	lines := make([]string, len(faults))
	for at, fault := range faults {
		lines[at] = fault.what
		if fault.table != "" {
			lines[at] = c.named(fault.table, fault.key) + ": " + fault.what
		}
	}
	slices.Sort(lines)
	for _, line := range lines {
		fmt.Fprintf(c.out, "fault: %s%s\n", of, line)
	}
	return len(faults) > 0
}

// named is a table and a key as a report may show them.
func (c *comparison) named(table, key string) string {
	if key == "" {
		return table
	}
	if c.showKeys {
		return table + " " + strings.ReplaceAll(key, "\x1f", " ")
	}
	return table + " " + hashed(key)
}

// uniteProgress does what the agents do with each other's change records. For
// a row, the greatest causal length wins, and for a column of the records with
// that length, the greatest version. Two values with one version are a
// conflict. Corrosion would take the greater value, but one recorder never
// makes such a pair, so a person must find out what did.
func uniteProgress(copies []*progressCopy) (*progressCopy, []progressFault) {
	union := &progressCopy{corrosion: true, tables: map[string]map[string]*progressCopyRow{}}
	var conflicts []progressFault
	for _, shape := range progressShapes {
		union.tables[shape.table] = map[string]*progressCopyRow{}
		for _, copied := range copies {
			for key, row := range copied.tables[shape.table] {
				conflicts = append(conflicts, union.unite(shape.table, key, row)...)
			}
		}
		for _, row := range union.tables[shape.table] {
			row.live = row.length%2 == 1
			row.text = shape.textOf(row)
		}
	}
	return union, conflicts
}

func (c *progressCopy) unite(table, key string, from *progressCopyRow) []progressFault {
	into := c.row(table, key)
	if from.length > into.length {
		into.length = from.length
		into.text = from.text
		into.cells = maps.Clone(from.cells)
		return nil
	}
	if from.length < into.length {
		return nil
	}
	if into.text == "" {
		into.text = from.text
	}
	var conflicts []progressFault
	for name, cell := range from.cells {
		held, recorded := into.cells[name]
		if !recorded || cell.version > held.version {
			into.cells[name] = cell
			continue
		}
		if cell.version == held.version && cell.value != held.value {
			conflicts = append(conflicts, progressFault{table: table, key: key,
				what: "two copies have different values in " + name + " with one version"})
		}
	}
	return conflicts
}

// textOf makes the text of a united row from its cells. A key has no cell, so
// it comes from the text of any copy of the row.
func (s progressShape) textOf(row *progressCopyRow) string {
	if row.length%2 == 0 {
		return ""
	}
	values := strings.Split(row.text, "\x1f")
	for at, column := range s.compared() {
		if column.key || at >= len(values) {
			continue
		}
		values[at] = column.fallback
		if cell, recorded := row.cells[column.name]; recorded {
			values[at] = cell.value
		}
	}
	return strings.Join(values, "\x1f")
}
