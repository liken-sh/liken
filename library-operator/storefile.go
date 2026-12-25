package main

// storefile.go is a storeCopy in a SQLite file that sqlite-operator keeps on
// this machine. The volume of a Database has the file and the socket of the
// agent. The program writes the file itself, and the triggers in it record
// each edit for the agent, which brings the edits to the other machines.
//
// The program must not run as root, because root can delete the log of the
// file, and that damages the copy of the machine.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"modernc.org/sqlite"
)

// The names of the files in the volume of a Database.
const (
	storeFileName  = "database.sqlite"
	storeAgentName = "notify.sock"
)

// maxReaders bounds the connections that read at the same time. Each one keeps
// its own cache and its own form of the schema, which is a few MiB, and the
// reporter follows 17 tables at once. A read that finds none free waits, so a
// read must not start another one while it takes its rows.
//
// readerCache is the page cache of one connection in KiB, as SQLite takes it.
const (
	maxReaders  = 4
	readerCache = "2000"
)

// storeFile is one copy, and how an error names the store that it keeps.
type storeFile struct {
	store  string
	writer *fileWriter
	reader *sql.DB
	agent  *notify.Client
	// What every follow and subscribe of this program hears of.
	changes storeChanges
}

var _ storeCopy = (*storeFile)(nil)

// openStoreFile opens the copy in the volume at dir. attach is a file that
// each read of the store can join, and is empty for none.
func openStoreFile(ctx context.Context, store, dir, attach string) (*storeFile, error) {
	path := filepath.Join(dir, storeFileName)
	file := &storeFile{
		store: store,
		// NORMAL waits for no disk at a commit. The agent waits for the disk
		// itself before an edit leaves this machine, so waitDurable promises
		// the same as with FULL.
		writer: newFileWriter(path, `synchronous(NORMAL)`),
		reader: openFile(path, attach, `query_only(1)`, `cache_size(-`+readerCache+`)`),
		agent:  notify.New(filepath.Join(dir, storeAgentName)),
	}
	// Without the second line, database/sql closes all but two of them after
	// each use, and a new connection reads the whole schema again.
	file.reader.SetMaxOpenConns(maxReaders)
	file.reader.SetMaxIdleConns(maxReaders)
	// Nothing opens a file before the first read. A volume that is not there
	// is an error now, and not in the middle of a walk.
	if _, err := notify.ReadState(ctx, file.reader); err != nil {
		file.close()
		return nil, fmt.Errorf("opening %s: %w", store, err)
	}
	return file, nil
}

func (f *storeFile) close() {
	f.writer.close()
	f.reader.Close()
}

// fileAddress is the address of a SQLite file, with the settings of every
// connection of this program.
//
//   - mode=rw refuses a file that is not there. Without it, SQLite makes an
//     empty one, and the program would write into a file that no agent has.
//   - The agent and the other pods of the machine write the same file. SQLite
//     lets in one writer at a time, and busy_timeout is how long a write waits
//     for its turn.
//   - An insert into a table with the triggers of sqlite-operator can need a
//     temporary file. The images of this program are built from scratch and
//     have no /tmp, so the insert would fail with SQLITE_IOERR_GETTEMPPATH.
//     temp_store(2) keeps temporary files in memory.
func fileAddress(path string, pragmas ...string) string {
	settings := url.Values{"mode": {"rw"}, "_pragma": append([]string{`busy_timeout(30000)`, `temp_store(2)`}, pragmas...)}
	return (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: settings.Encode()}).String()
}

// openFile opens a SQLite file for a program of this repository. attach is
// another file that each connection can read too, and is empty for none.
func openFile(path, attach string, pragmas ...string) *sql.DB {
	return sql.OpenDB(fileConnector{address: fileAddress(path, pragmas...), attach: attach})
}

type fileConnector struct{ address, attach string }

func (c fileConnector) Driver() driver.Driver { return &sqlite.Driver{} }

func (c fileConnector) Connect(ctx context.Context) (driver.Conn, error) {
	base, err := sqlite.NewConnector(c.address)
	if err != nil {
		return nil, err
	}
	conn, err := base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.prepare(ctx, conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// prepare makes the connection leave the log of the file alone. Otherwise the
// last connection that closes deletes the log, when its user may do that.
// Nobody but the agent may delete the log of a store.
func (c fileConnector) prepare(ctx context.Context, conn driver.Conn) error {
	if _, err := conn.(sqlite.FileControl).FileControlPersistWAL("main", 1); err != nil {
		return err
	}
	if c.attach == "" {
		return nil
	}
	_, err := conn.(driver.ExecerContext).ExecContext(ctx, `ATTACH ? AS attached`,
		[]driver.NamedValue{{Ordinal: 1, Value: fileAddress(c.attach)}})
	return err
}

// apply reads the state of the copy before and after the statements, inside
// their transaction, so the edits between the two are those of the triggers.
func (f *storeFile) apply(ctx context.Context, statements []statement) (writeMade, error) {
	var made writeMade
	err := f.writer.transact(ctx, func(run runner) error {
		before, err := notify.ReadState(ctx, run.conn)
		if err != nil {
			return err
		}
		applied, err := run.all(ctx, statements)
		if err != nil {
			return err
		}
		after, err := notify.ReadState(ctx, run.conn)
		made = writeMade{applied: applied, actor: siteName(after.Site), after: before.Seq, version: after.Seq}
		return err
	})
	if err != nil {
		return writeMade{}, fmt.Errorf("writing to %s: %w", f.store, err)
	}
	return made, nil
}

func siteName(site int64) string { return strconv.FormatInt(site, 10) }

// query reads the state of the copy in the transaction of the read, so the
// cursor names exactly what the read saw.
func (f *storeFile) query(ctx context.Context, read statement,
	columns func(names []string), row func(cells []any) error) (cursor, error) {
	seen, err := f.read(ctx, read, columns, row)
	if err != nil {
		return cursor{}, fmt.Errorf("reading %s: %w", f.store, err)
	}
	return seen, nil
}

func (f *storeFile) read(ctx context.Context, read statement,
	columns func(names []string), row func(cells []any) error) (cursor, error) {
	tx, err := f.reader.BeginTx(ctx, nil)
	if err != nil {
		return cursor{}, err
	}
	defer tx.Rollback()
	state, err := notify.ReadState(ctx, tx)
	if err != nil {
		return cursor{}, err
	}
	return cursor{site: state.Site, seq: state.Seq}, eachRow(ctx, tx, read, columns, row)
}

// eachRow runs one read, and calls columns and row as storeCopy.query does.
func eachRow(ctx context.Context, from interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, read statement, columns func(names []string), row func(cells []any) error) error {
	rows, err := from.QueryContext(ctx, read.sql, read.params...)
	if err != nil {
		return err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	if columns != nil {
		columns(names)
	}
	for rows.Next() {
		cells, into := make([]any, len(names)), make([]any, len(names))
		for at := range cells {
			into[at] = &cells[at]
		}
		if err := rows.Scan(into...); err != nil {
			return err
		}
		if err := row(cells); err != nil {
			return err
		}
	}
	return rows.Err()
}

// follow asks the shadow table of the table for an edit past the cursor each
// time the agent says that the copy changed. A copy that became another one
// counts from another number, so every edit in it is past the cursor.
//
// An edit that comes in between the agent's report and the read here is
// reported again, and the caller then reads the table once more.
func (f *storeFile) follow(ctx context.Context, table string, since cursor, opened, changed func()) error {
	open := false
	err := f.changes.follow(ctx, f.agent, func(now notify.State) error {
		if !open {
			open = true
			opened()
		}
		if now.Site != since.site {
			since = cursor{}
		}
		news := false
		if err := f.reader.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM liken_sync_`+table+` WHERE liken_seq > ?)`, since.seq).Scan(&news); err != nil {
			return err
		}
		since = cursor{site: now.Site, seq: now.Seq}
		if news {
			changed()
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("following %s: %w", f.store, err)
	}
	return nil
}

// subscribe reads the whole answer again each time the copy changed, and
// reports what differs. It keeps the answer in memory, so it is for a read
// with a small one. A row whose cells changed leaves the answer first, and
// arrives again with its new cells.
func (f *storeFile) subscribe(ctx context.Context, read statement,
	ready func(), row func(columns []string, cells []any, deleted bool)) error {
	var before []answerRow
	first := true
	err := f.changes.follow(ctx, f.agent, func(notify.State) error {
		var columns []string
		var now []answerRow
		if _, err := f.read(ctx, read, func(names []string) { columns = names }, func(cells []any) error {
			now = append(now, answerRow{text: fmt.Sprintf("%#v", cells), cells: cells})
			return nil
		}); err != nil {
			return err
		}
		for _, gone := range missingFrom(now, before) {
			row(columns, gone.cells, true)
		}
		for _, arrived := range missingFrom(before, now) {
			row(columns, arrived.cells, false)
		}
		before = now
		if first && ready != nil {
			ready()
		}
		first = false
		return nil
	})
	if err != nil {
		return fmt.Errorf("following an answer of %s: %w", f.store, err)
	}
	return nil
}

// answerRow is one row of an answer, and the text that tells it from others.
type answerRow struct {
	text  string
	cells []any
}

// missingFrom returns the rows that held does not have, in their order.
func missingFrom(held, rows []answerRow) []answerRow {
	texts := make(map[string]bool, len(held))
	for _, each := range held {
		texts[each.text] = true
	}
	var missing []answerRow
	for _, each := range rows {
		if !texts[each.text] {
			missing = append(missing, each)
		}
	}
	return missing
}

// catchUp asks again when the copy became another one during the wait, because
// nobody knows which of the two the agent spoke of.
func (f *storeFile) catchUp(ctx context.Context) (cursor, error) {
	for {
		before, err := notify.ReadState(ctx, f.reader)
		if err != nil {
			return cursor{}, fmt.Errorf("reading %s: %w", f.store, err)
		}
		if err := f.agent.CatchUp(ctx); err != nil {
			return cursor{}, fmt.Errorf("catching up with %s: %w", f.store, err)
		}
		after, err := notify.ReadState(ctx, f.reader)
		if err != nil {
			return cursor{}, fmt.Errorf("reading %s: %w", f.store, err)
		}
		if after.Site == before.Site {
			return cursor{site: after.Site, seq: after.Seq}, nil
		}
	}
}

func (f *storeFile) waitDurable(ctx context.Context, made writeMade, own func(storeRow) bool) error {
	edits, err := f.edits(ctx, made)
	if err != nil {
		return err
	}
	err = f.agent.Wait(ctx, edits)
	if refused, ok := errors.AsType[*notify.Error](err); ok && refused.Reason == notify.SiteChanged {
		return &writeAgainError{}
	}
	if lost, ok := errors.AsType[*notify.OverwrittenError](err); ok {
		return doubtedRows{rows: storeRows(lost.Rows), unnamed: lost.Unnamed}.about(own)
	}
	if doubtful, ok := errors.AsType[*notify.DoubtfulError](err); ok {
		return doubtedRows{rows: storeRows(doubtful.Rows), unnamed: doubtful.Unnamed, replaced: doubtful.Replaced}.about(own)
	}
	if err != nil {
		return fmt.Errorf("whether a write to %s is safe: %w", f.store, err)
	}
	return nil
}

// edits is the name of a write as the agent takes it. A write of no statement
// has no name, and stands for everything that the copy holds now.
func (f *storeFile) edits(ctx context.Context, made writeMade) (notify.Edits, error) {
	if made.actor == "" {
		now, err := notify.ReadState(ctx, f.reader)
		if err != nil {
			return notify.Edits{}, fmt.Errorf("reading %s: %w", f.store, err)
		}
		return notify.Edits{Site: now.Site, From: now.Seq, Through: now.Seq}, nil
	}
	site, err := strconv.ParseInt(made.actor, 10, 64)
	if err != nil {
		return notify.Edits{}, fmt.Errorf("the write was not made in %s: %w", f.store, err)
	}
	return notify.Edits{Site: site, From: made.after, Through: made.version}, nil
}

func storeRows(named []notify.Row) []storeRow {
	rows := make([]storeRow, len(named))
	for at, row := range named {
		rows[at] = storeRow{table: row.Table, key: row.Key}
	}
	return rows
}
