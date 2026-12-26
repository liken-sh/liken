package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// format is the version of the tables whose names start with liken_. A
// program that finds another number must not guess what they mean.
const format = 1

var (
	// ErrFormat means that another version of this component made the file.
	ErrFormat = errors.New("the file has a format that this version does not know")
	// ErrDamaged means that SQLite cannot read the file. Refill repairs it
	// from another copy.
	ErrDamaged = errors.New("the database file is damaged")
	// ErrBusy means that a program kept the write lock for the whole of
	// Options.BusyLimit.
	ErrBusy = errors.New("another connection holds the write lock")
)

const (
	// busyTimeout is one wait of SQLite for a lock. SQLite can give up earlier,
	// for example while another process recovers the log, so begin tries again
	// until the limit.
	busyTimeout      = 5 * time.Second
	defaultBusyLimit = time.Minute
)

// Options describe the copy to open.
type Options struct {
	// Dir is the directory of the copy. Open makes it.
	Dir string
	// Schema is the accepted schema. Nil keeps the one of the file, so a
	// copy opens with no API server.
	Schema *Schema
	// PageSize is how many bytes each page of the file is to have: 1024, 2048, or 4096. Zero
	// keeps the size of a file, and gives a new one the default of SQLite. Open replaces a
	// file that has another size when Alone says that no program can have it open. When that
	// fails, the copy opens with the old size, and Store.OldPages has the reason.
	PageSize int
	Alone    bool
	// BootID is the ID of this boot of the machine, from BootID.
	BootID string
	// Recorded is the counter from Recorded.Read, or 0 when there is none.
	Recorded int64
	// BusyLimit is how long a write waits for a program that writes. The
	// default is a minute.
	BusyLimit time.Duration
}

// Store is one copy of a database in a file that programs also write. It
// implements replica.Store.
type Store struct {
	files     files
	busyLimit time.Duration

	writing sync.Mutex // guards writer and tables
	writer  *conn
	reading sync.Mutex // guards reader, and tables together with writing
	reader  *conn
	tables  map[string]*table
	schema  *Schema
	// emptying is held by EmptyLog, which has a connection of its own, and emptyWaits is for
	// the one of its next call.
	emptying   sync.Mutex
	emptyWaits lockWaits
	// heldAt is the first page of the log that was not in the database when EmptyLog last
	// waited for a reader in vain, or 0.
	heldAt int

	// ctx ends every operation. proven is what prove found.
	ctx    context.Context
	proof  sync.Once
	proven error

	seen seen
	// fresh is whether Open gave the copy a new site.
	fresh bool
	// regained is what Open took from after a damaged place of the log.
	regained *Regained
	found    int64 // the counter of FoundCounter

	page      pageSize
	converted bool
	oldPages  error
}

var _ replica.Store = (*Store)(nil)

// Open opens the copy in a directory, or makes an empty one. No program may
// have access to the directory before Open returns, because Open gives the
// copy a new site when the file could have gone back in time.
//
// The end of ctx stops every operation of the store.
func Open(ctx context.Context, o Options) (*Store, error) {
	if err := os.RemoveAll(filepath.Join(o.Dir, convertedName)); err != nil {
		return nil, fmt.Errorf("opening the copy in %s: %w", o.Dir, err)
	}
	s, err := open(ctx, o, &dirFiles{dir: o.Dir})
	// The commits after a damaged place are in a log with pages of the old size.
	if err != nil || o.PageSize == 0 || o.PageSize == s.PageSize() || s.regained != nil {
		return s, err
	}
	return s.convert(ctx, o)
}

func open(ctx context.Context, o Options, f files) (_ *Store, err error) {
	s := &Store{files: f, busyLimit: o.BusyLimit, ctx: ctx}
	if s.busyLimit == 0 {
		s.busyLimit = defaultBusyLimit
	}
	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("opening the copy in %s: %w", o.Dir, damage(s.prove(err))), s.Close())
		}
	}()
	if err := f.prepare(); err != nil {
		return nil, err
	}
	logs, err := f.later(ctx)
	if err != nil {
		return nil, err
	}
	// The counter of the file is older than the lost commits, so the old site would give
	// their numbers to other edits.
	s.fresh = len(logs) > 0
	if s.writer, err = connect(ctx, f, s.busyLimit, ``); err != nil {
		return nil, err
	}
	if err := s.writer.guard(func() error { return s.setUp(ctx, o, logs) }); err != nil {
		return nil, err
	}
	if err := f.ready(); err != nil {
		return nil, err
	}
	if s.reader, err = connect(ctx, f, s.busyLimit, `PRAGMA query_only = ON`); err != nil {
		return nil, err
	}
	// The first read of a connection maps the shared memory. Nothing else
	// then has to create it.
	var state replica.State
	if err := s.View(func(t replica.Tx) error { return t.(*tx).checkCounter() }); err != nil {
		return nil, err
	}
	if err := f.stay(); err != nil {
		return nil, err
	}
	if err := s.regain(ctx, logs, o.Recorded); err != nil {
		return nil, err
	}
	if state, err = s.state(); err != nil {
		return nil, err
	}
	s.seen.start(state.Seq)
	return s, s.Sync()
}

func (s *Store) state() (state replica.State, err error) {
	return state, s.View(func(tx replica.Tx) error {
		state, err = tx.State()
		return err
	})
}

// setUp makes or updates the tables, and gives the copy its site, in one
// transaction.
func (s *Store) setUp(ctx context.Context, o Options, logs []string) error {
	if err := checkFormat(s.writer); err != nil {
		return err
	}
	inode, err := s.files.inode()
	if err != nil {
		return err
	}
	// The size stays for good once the file has a page or a write-ahead log.
	if err := setPageSize(s.writer.c, cmp.Or(pageSize(o.PageSize), unstatedPageSize)); err != nil {
		return err
	}
	// Every program of the node needs the log and its shared memory. A
	// program that changed the mode has to be undone too.
	if err := script(s.writer.c, `PRAGMA journal_mode = WAL`); err != nil {
		return err
	}
	if err := each(s.writer.c, func(row *sqlite3.Stmt) error { s.page = pageSize(row.ColumnInt64(0)); return nil }, `PRAGMA page_size`); err != nil {
		return err
	}
	fresh, first, err := isFresh(s.writer, o.BootID, inode, o.Recorded)
	if err != nil {
		return err
	}
	s.fresh, s.found = s.fresh || fresh, first.found
	// A repair raises the counter, and so do the rows that come back.
	if err := nameLater(o.Dir, logs, first); err != nil {
		return err
	}
	for _, path := range logs {
		if first := firstOpenOf(path); first.known {
			s.found = min(s.found, first.found) // An earlier Open found it.
		}
	}
	if !s.fresh {
		if err := s.install(ctx, o, inode, false); !errors.Is(err, errContradiction) {
			return err
		}
		// The check counts the entries of the indexes too. A wrong index of the
		// agent is no reason for a refill, because its table has every row.
		if err := s.inUpdate(func(tx *tx) error { return rebuildShadowIndexes(tx.conn) }); err != nil {
			return err
		}
	}
	// A power cut can damage a file, and it needs a new boot.
	if err := quickCheck(s.writer); err != nil {
		return err
	}
	return s.install(ctx, o, inode, true)
}

// install repairs a contradiction only when proven, which is whether a check
// found the file healthy.
func (s *Store) install(ctx context.Context, o Options, inode int64, proven bool) error {
	return s.inUpdate(func(tx *tx) (err error) {
		if err := applySchema(ctx, s.writer, o.Schema, proven); err != nil {
			return err
		}
		if s.schema, err = storedSchema(ctx, s.writer); err != nil {
			return err
		}
		s.tables = prepareTables(s.schema)
		tx.tables = s.tables
		if err := tx.checkCounter(); errors.Is(err, errContradiction) && proven {
			if err := tx.repairCounter(o.Recorded); err != nil {
				return fmt.Errorf("repairing the change counter: %w", err)
			}
			s.fresh = true
		} else if err != nil {
			return err
		}
		if !s.fresh {
			return nil
		}
		return installSite(tx, o.BootID, inode, o.Recorded)
	})
}

// Schema is the schema that the copy has.
func (s *Store) Schema() *Schema {
	s.reading.Lock()
	defer s.reading.Unlock()
	return s.schema
}

// HasNewSite reports whether Open gave the copy a new site, because the
// copy is new, the machine booted, or the file went back in time.
func (s *Store) HasNewSite() bool { return s.fresh }

// FoundCounter is the counter that the file had before Open changed it. When it is lower
// than the recorded one, the file lacked edits, and those of Regained are back. The
// counter of the copy does not show that, because a repair of the counter and the rows
// of Regained raise it. Each Open gives the lower number again until Settled.
func (s *Store) FoundCounter() int64 { return s.found }

// Apply changes the copy to a newer schema and makes the triggers again, in
// one transaction. It returns the error of Compare when the schema does
// more than add.
func (s *Store) Apply(ctx context.Context, schema *Schema) error {
	if err := s.prove(s.apply(ctx, schema)); err != nil {
		return fmt.Errorf("applying the schema: %w", damage(err))
	}
	return nil
}

func (s *Store) apply(ctx context.Context, schema *Schema) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	err := s.writer.guard(func() error {
		return s.inUpdate(func(*tx) error { return applySchema(ctx, s.writer, schema, false) })
	})
	if err != nil {
		return err
	}
	s.reading.Lock()
	defer s.reading.Unlock()
	s.schema, s.tables = schema, prepareTables(schema)
	s.writer.forget()
	if s.reader.failed == nil {
		s.reader.forget()
	}
	return nil
}

// View runs f on one snapshot of the copy.
func (s *Store) View(f func(replica.Tx) error) error { return s.prove(s.view(f)) }

func (s *Store) view(f func(replica.Tx) error) error {
	s.reading.Lock()
	defer s.reading.Unlock()
	return s.reader.guard(func() error {
		// The first statement that reads takes the snapshot, so read at once.
		if err := script(s.reader.c, `BEGIN; SELECT seq FROM liken_state LIMIT 1`); err != nil {
			return errors.Join(fmt.Errorf("starting to read: %w", damage(err)), s.reader.rollback())
		}
		err := f(&tx{conn: s.reader, tables: s.tables})
		s.reader.rollback()
		return damage(err)
	})
}

// Update runs f in a transaction that holds the write lock from its start.
func (s *Store) Update(f func(replica.Tx) error) error { return s.prove(s.update(f)) }

func (s *Store) update(f func(replica.Tx) error) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	return s.writer.guard(func() error {
		return damage(s.inUpdate(func(tx *tx) error { return f(tx) }))
	})
}

// tryLimit is how long TryUpdate waits for the write lock.
const tryLimit = 50 * time.Millisecond

// TryUpdate is Update when no program has the write lock for longer than a moment.
// Otherwise it returns false and no error, and f did not run.
func (s *Store) TryUpdate(f func(replica.Tx) error) (bool, error) {
	done, err := s.tryUpdate(f)
	return done, s.prove(err)
}

func (s *Store) tryUpdate(f func(replica.Tx) error) (done bool, err error) {
	// An Update keeps this lock while it waits for a program.
	end := time.Now().Add(tryLimit)
	for !s.writing.TryLock() {
		if time.Now().After(end) {
			return false, nil
		}
		time.Sleep(time.Millisecond)
	}
	defer s.writing.Unlock()
	err = s.writer.guard(func() error {
		if err := s.begin(time.Until(end)); errors.Is(err, ErrBusy) && s.ctx.Err() == nil {
			return nil
		} else if err != nil {
			return damage(err)
		}
		if err := s.inTransaction(func(tx *tx) error { return f(tx) }); err != nil {
			return damage(err)
		}
		done = true
		return nil
	})
	return done && err == nil, err
}

// inUpdate needs the lock of the writer.
func (s *Store) inUpdate(f func(*tx) error) error {
	if err := s.begin(s.busyLimit); err != nil {
		return err
	}
	return s.inTransaction(f)
}

// inTransaction ends the transaction of begin.
func (s *Store) inTransaction(f func(*tx) error) error {
	err := s.transact(f)
	if err == nil {
		return nil
	}
	if rollback := s.writer.rollback(); rollback != nil {
		return errors.Join(err, rollback)
	}
	return err
}

// transact runs f between BEGIN and COMMIT.
func (s *Store) transact(f func(*tx) error) error {
	t := &tx{conn: s.writer, tables: s.tables, write: true}
	before, err := s.counter()
	if err != nil {
		return err
	}
	s.seen.others(before)
	if err := f(t); err != nil {
		return err
	}
	after, err := s.counter()
	if err != nil {
		return err
	}
	s.seen.own(after)
	if err := s.writer.c.Exec(`COMMIT`); err != nil {
		s.seen.own(before)
		return fmt.Errorf("committing: %w", err)
	}
	return nil
}

// begin takes the write lock.
func (s *Store) begin(limit time.Duration) error {
	ctx := contextOf(s.writer.c)
	for start := time.Now(); ; {
		err := s.writer.lockToWrite(ctx, limit-time.Since(start))
		if err == nil {
			if err = s.writer.c.Exec(`BEGIN IMMEDIATE`); err == nil {
				return nil
			}
			err = errors.Join(err, s.writer.unlock())
		}
		if ctx.Err() != nil || !errors.Is(err, sqlite3.BUSY) && !errors.Is(err, ErrBusy) {
			return fmt.Errorf("starting to write: %w", err)
		}
		if waited := time.Since(start); waited >= limit {
			return fmt.Errorf("%w for %s, so end the transaction of the program that writes: %w", ErrBusy, waited.Round(time.Millisecond), err)
		}
		// SQLite usually waited already. This is for the cases where it
		// returned at once.
		time.Sleep(time.Millisecond)
	}
}

// counter reads the change counter with the write lock held. A file that
// Open has not set up yet has none.
func (s *Store) counter() (seq int64, err error) {
	if s.seen.signal == nil {
		return 0, nil
	}
	state, err := (&tx{conn: s.writer}).State()
	return state.Seq, err
}

// Sync returns after every commit that a View has seen is on disk.
func (s *Store) Sync() error {
	if err := s.files.sync(); err != nil {
		return fmt.Errorf("syncing the copy to disk: %w", err)
	}
	return nil
}

// Rest closes the connections and gives their memory back, some MiB for each
// copy. The next operation opens them again, in about a millisecond. A watch goes
// on. Call it when the copy was quiet for a while.
func (s *Store) Rest() error {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.reading.Lock()
	defer s.reading.Unlock()
	if err := errors.Join(s.reader.rest(), s.writer.rest()); err != nil {
		return fmt.Errorf("closing the connections of a quiet copy: %w", err)
	}
	return nil
}

// Close leaves the log and the shared memory in place, because programs
// cannot make them in a directory that only root can write.
func (s *Store) Close() error {
	s.emptying.Lock()
	defer s.emptying.Unlock()
	s.writing.Lock()
	defer s.writing.Unlock()
	s.reading.Lock()
	defer s.reading.Unlock()
	return errors.Join(s.reader.close(), s.writer.close(), s.files.close())
}

// damage marks the errors of SQLite that mean a damaged file.
func damage(err error) error {
	if err == nil || errors.Is(err, ErrDamaged) {
		return err
	}
	if errors.Is(err, sqlite3.CORRUPT) || errors.Is(err, sqlite3.NOTADB) {
		return fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	return err
}
