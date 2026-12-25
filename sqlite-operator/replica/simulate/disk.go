// Package simulate runs histories of faults against copies of a database, and
// checks that nothing is lost. A history is a plain list of steps, so it can
// be replayed, printed, saved, and shrunk.
//
// The histories run on any Disk. This package has one in memory, and store/
// can run the same histories on SQLite.
package simulate

import (
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Disk is the storage of one node, and what the faults do to it. After Kill,
// PowerCut, and Restore the Store of an earlier Open is dead.
type Disk interface {
	// Open starts the store. An empty disk gets the site.
	Open(site int64) (replica.Store, error)
	// Edit writes a row as a program does, through the triggers. Columns has
	// the columns that are not their defaults. It reports false for an edit
	// that changes nothing, and for a table that the schema does not have.
	Edit(now int64, key replica.Key, dead bool, columns []replica.Column) (bool, error)
	// Migrate applies one of the Schemas, by its index. It only goes up.
	Migrate(schema int) error
	// Kill ends every process of the node. The commits stay.
	Kill() error
	// PowerCut loses the commits after the last Sync, except for the first
	// keep of them.
	PowerCut(keep int) error
	// Image copies the disk, and Restore puts an image back.
	Image() (any, error)
	Restore(any) error
	// Flip changes one bit of a row, behind the back of the store. It reports
	// false when there is nothing to change.
	Flip(key replica.Key, what Flipped, bit int) (bool, error)
	// FlipLost changes one bit of a lost record. It reports false when there
	// is none.
	FlipLost(record, bit int) (bool, error)
	// FlipSite changes one bit of the site, and the site stays positive.
	FlipSite(bit int) error
	// Stray writes a row that no trigger sees. It reports false when the table
	// has the row, deleted or not.
	Stray(key replica.Key, columns []replica.Column) (bool, error)
	// Lie makes Sync report success and do nothing, from now on.
	Lie()
}

// Flipped is the part of a row that a fault damages.
type Flipped int

const (
	Contents Flipped = iota // the value of a column
	Checksum                // the stored checksum
	At                      // the numbers of the version
	Site
	N
	From
	Past      // the earlier runs
	Tombstone // whether the row is deleted
	flippedParts
	Leaf // where the tree of fingerprints has the checksum
	// The parts of the index of the leaves, or of the table alone. Each of the others
	// changes both.
	EntrySum  // the checksum in the index
	Entry     // the index has nothing for the row
	TableSum  // the checksum in the table
	TableLeaf // the leaf in the table
)

// Loser is a Disk that can lose a part of a row. It reports false when there is
// nothing to lose, or nobody could notice.
type Loser interface {
	Lose(key replica.Key, what Lost) (bool, error)
}

// Lost is the part of a row that is gone.
type Lost int

const (
	LostRow     Lost = iota // and its version is still there
	LostVersion             // and the row is still there
	LostBoth
	lostParts
)

// FlipVersion changes one bit of a version, for a Disk that has it as numbers.
func FlipVersion(v *replica.Version, what Flipped, bit int) bool {
	number := func(n *int64) bool { *n ^= int64(uint64(1) << (bit % 64)); return true }
	switch what {
	case At:
		return number(&v.At)
	case Site:
		return number(&v.Site)
	case N:
		return number(&v.N)
	case From:
		return number(&v.From)
	case Past:
		if len(v.Past) == 0 {
			return false
		}
		v.Past = slices.Clone(v.Past)
		r := &v.Past[bit/64%len(v.Past)]
		return number([]*int64{&r.Site, &r.From, &r.Through}[bit/64%3])
	case Tombstone:
		v.Dead, v.Columns = !v.Dead, nil
		return true
	}
	return false
}

// Schemas are the versions of the schema, for a Disk that runs SQL. A node
// starts with the first, and the others reach the nodes at different times.
var Schemas = []string{
	`CREATE TABLE plays (id INTEGER NOT NULL, position INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (id)) WITHOUT ROWID;`,
	`CREATE TABLE plays (id INTEGER NOT NULL, position INTEGER NOT NULL DEFAULT 0, rating INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (id)) WITHOUT ROWID;`,
	`CREATE TABLE plays (id INTEGER NOT NULL, position INTEGER NOT NULL DEFAULT 0, rating INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (id)) WITHOUT ROWID;
CREATE TABLE notes (id INTEGER NOT NULL, body INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (id)) WITHOUT ROWID;`,
}

// knows is what each of the Schemas has besides the table plays with the
// column position.
func knows(schema int, table, column string) bool {
	switch table + "." + column {
	case "plays.position", "plays.":
		return true
	case "plays.rating":
		return schema >= 1
	case "notes.body", "notes.":
		return schema >= 2
	}
	return false
}
