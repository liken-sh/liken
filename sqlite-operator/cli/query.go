package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

func runQuery(ctx context.Context, c *cluster, o options, stdin io.Reader, stdout io.Writer) error {
	if o.SQL == "" {
		if isTerminal(stdin) {
			fmt.Fprintln(c.stderr, "Reading the SQL from the standard input. End it with Ctrl-D.")
		}
		text, err := io.ReadAll(io.LimitReader(stdin, reads.MaxRequest+1))
		if err != nil {
			return fmt.Errorf("reading the SQL from the standard input: %w", err)
		}
		o.SQL = string(text)
	}
	if strings.TrimSpace(o.SQL) == "" {
		return errors.New("no SQL given: write it as an argument in quotes, or to the standard input")
	}
	uid, err := c.uidOf(ctx, o.Database)
	if err != nil {
		return err
	}
	at, err := c.placeOf(ctx, uid, o.Node)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(stdout)
	err = c.query(ctx, at, reads.Request{Query: o.SQL, CatchUp: o.CatchUp}, printers[o.Output](out))
	return errors.Join(err, out.Flush())
}

// printer takes the rows of one answer.
type printer interface {
	columns([]string) error
	row([]json.RawMessage) error
	// end runs only when the answer is complete.
	end() error
}

func (c *cluster) query(ctx context.Context, at place, r reads.Request, to printer) error {
	return c.read(ctx, at, r, func(in *bufio.Reader) error {
		first, err := nextLine(in)
		if err != nil {
			return err
		}
		if err := to.columns(first.Columns); err != nil {
			return err
		}
		for {
			line, err := nextLine(in)
			switch {
			case err != nil:
				return err
			case line.End != nil:
				return to.end()
			case len(line.Row) != len(first.Columns):
				return fmt.Errorf("the pod sent a row with %d values for %d columns", len(line.Row), len(first.Columns))
			}
			if err := to.row(line.Row); err != nil {
				return err
			}
		}
	})
}

var printers = map[string]func(io.Writer) printer{
	"table": func(w io.Writer) printer { return &table{w: newTabs(w)} },
	"json":  func(w io.Writer) printer { return &objects{w: w} },
	"csv":   func(w io.Writer) printer { return &csv{w} },
}

func newTabs(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 0, 3, ' ', 0) }

// table aligns the columns, which needs the rows in memory. So it aligns this
// many rows at a time.
type table struct {
	w    *tabwriter.Writer
	rows int
}

const alignedRows = 1000

func (t *table) columns(names []string) error {
	cells := make([]string, len(names))
	for i, name := range names {
		cells[i] = inCell(strings.ToUpper(name))
	}
	return t.line(cells)
}

func (t *table) row(values []json.RawMessage) error {
	cells := make([]string, len(values))
	for i, value := range values {
		text, some, err := reads.Text(value)
		if err != nil {
			return err
		}
		cells[i] = inCell(text)
		if !some {
			cells[i] = "NULL"
		}
	}
	return t.line(cells)
}

func (t *table) line(cells []string) error {
	if _, err := fmt.Fprintln(t.w, strings.Join(cells, "\t")); err != nil {
		return err
	}
	if t.rows++; t.rows%alignedRows == 0 {
		return t.w.Flush()
	}
	return nil
}

func (t *table) end() error { return t.w.Flush() }

// inCell keeps a value on its line, and keeps control characters away from the
// terminal, because a program can write any text.
func inCell(text string) string {
	quoted := strconv.Quote(text)
	plain := quoted[1 : len(quoted)-1]
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(plain)
}

// objects is an array with an object for each row, in the order of the
// columns.
type objects struct {
	w     io.Writer
	names []string
	rows  int
}

func (o *objects) columns(names []string) error {
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("two columns have the name %q, and an object of JSON can have it once: name one of them with AS", name)
		}
		seen[name] = true
		o.names = append(o.names, string(reads.Value(name)))
	}
	_, err := io.WriteString(o.w, "[")
	return err
}

func (o *objects) row(values []json.RawMessage) error {
	var b strings.Builder
	if o.rows++; o.rows > 1 {
		b.WriteString(",")
	}
	b.WriteString("\n  {")
	for i, value := range values {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(o.names[i] + ": " + string(value))
	}
	b.WriteString("}")
	_, err := io.WriteString(o.w, b.String())
	return err
}

func (o *objects) end() error {
	last := "]\n"
	if o.rows > 0 {
		last = "\n]\n"
	}
	_, err := io.WriteString(o.w, last)
	return err
}

// csv follows RFC 4180, with a line feed at the end of a line. NULL is empty,
// and an empty text is in quotes. encoding/csv cannot tell them apart.
type csv struct{ w io.Writer }

func (c *csv) columns(names []string) error {
	fields := make([]string, len(names))
	for i, name := range names {
		fields[i] = field(name)
	}
	return c.line(fields)
}

func (c *csv) row(values []json.RawMessage) error {
	fields := make([]string, len(values))
	for i, value := range values {
		text, some, err := reads.Text(value)
		if err != nil {
			return err
		}
		if some {
			fields[i] = field(text)
		}
	}
	return c.line(fields)
}

func (c *csv) line(fields []string) error {
	_, err := io.WriteString(c.w, strings.Join(fields, ",")+"\n")
	return err
}

func (c *csv) end() error { return nil }

func field(text string) string {
	if text != "" && !strings.ContainsAny(text, "\",\r\n") {
		return text
	}
	return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
}
