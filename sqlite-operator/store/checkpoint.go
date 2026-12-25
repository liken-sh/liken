package store

import (
	"errors"
	"fmt"

	"github.com/ncruces/go-sqlite3"
)

// Checkpoint says how far a checkpoint got.
type Checkpoint struct {
	// Pages is how many pages the log has.
	Pages int
	// Done is how many of them are in the database.
	Done int
	// Blocked is whether a reader with an old snapshot kept the rest in the
	// log. The log grows until that reader ends its transaction.
	Blocked bool
}

// Checkpoint moves the log into the database when at least pages of it are
// not there yet, and never waits for a program. SQLite makes a program do
// this in its own commit at 1,000 pages, with two syncs, so the agent calls
// it at a smaller number.
func (s *Store) Checkpoint(pages int) (Checkpoint, error) {
	pending := s.files.pending()
	if pending == 0 || pending < pages {
		return Checkpoint{Pages: pending}, nil
	}
	log, done, err := s.checkpoint()
	if errors.Is(err, sqlite3.BUSY) {
		// Another connection does the same work now.
		return Checkpoint{Pages: pending}, nil
	}
	if err != nil {
		return Checkpoint{}, fmt.Errorf("moving the log into the database: %w", damage(s.prove(err)))
	}
	return Checkpoint{Pages: log, Done: done, Blocked: done < log}, nil
}

func (s *Store) checkpoint() (log, done int, err error) {
	s.writing.Lock()
	defer s.writing.Unlock()
	return log, done, s.writer.guard(func() (err error) {
		log, done, err = s.writer.c.WALCheckpoint("main", sqlite3.CHECKPOINT_PASSIVE)
		return err
	})
}
