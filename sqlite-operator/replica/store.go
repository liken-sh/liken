package replica

// Store is one copy of a database. store/ implements it on SQLite, and the
// simulator in memory.
type Store interface {
	// View runs f on one consistent state of the copy.
	View(f func(Tx) error) error
	// Update runs f in one transaction that excludes every other writer,
	// the programs of the node included. It commits when f returns nil.
	Update(f func(Tx) error) error
	// TryUpdate is Update when no program has the write lock for longer than a
	// moment, about 50 ms. Otherwise it reports false, and f did not run.
	TryUpdate(f func(Tx) error) (bool, error)
	// Sync returns after every commit that a View has seen is on disk.
	// Nothing leaves the node before that.
	Sync() error
}

// State is the one row of liken_state.
type State struct {
	Site int64
	// Seq is the change counter. Each local edit and each Put raises it by
	// one, and it never goes back.
	Seq int64
	// SealedThrough is the counter through which every row has a checksum.
	SealedThrough int64
	// HeldThrough is the greatest counter through which one peer confirmed
	// every local edit.
	HeldThrough int64
	// Whole is whether this copy has had every edit that was durable, and lost
	// none since, as far as this file can tell. A doubtful version can stand for a
	// durable edit, so it ends this, and so does a file that went back. A new file
	// is not whole.
	Whole bool
}

// Change is a row, with the counter of its last change in this copy.
type Change struct {
	Row
	Seq int64
	// Sum is the stored checksum. An edit by a program leaves it as it was
	// and clears Sealed, so Sum is then the checksum of an earlier version,
	// which the tree of fingerprints still contains. It is zero for a row
	// that was never sealed.
	Sum Sum
	// Leaf is where the tree of fingerprints has Sum.
	Leaf uint16
	// Sealed is whether Sum belongs to this version. A sealed row whose
	// contents have another checksum is damaged.
	Sealed bool
	// Local is whether this copy wrote the version, under its present site
	// or an earlier one.
	Local bool
}

// broken reports whether the row is damaged: its contents do not match its
// checksum, or no site could have written its version.
func (ch Change) broken() bool {
	// Only this package makes a doubtful version, and it stores a checksum too.
	return ch.Sealed && ch.Row.Sum() != ch.Sum || !ch.Version.Possible() || ch.Version.Doubtful() && !ch.Sealed
}

// misplaced reports whether the stored number of the leaf is damaged. The row
// itself is whole when it is not broken.
func (ch Change) misplaced() bool { return ch.Sealed && ch.Leaf != ch.Key.Leaf() }

// Listed is what the comparison of a leaf needs to know about a row.
type Listed struct {
	Key Key
	Stamp
	Sum    Sum
	Sealed bool // as in Change
}

// LostRecord is an edit that another edit replaced without having seen it.
// Its identity is Row.Sum(), so the contents count: the damaged copy of an
// edit does not hide the undamaged one.
type LostRecord struct {
	Row Row
	// Day is when a node first noticed, in days since the Unix epoch.
	Day int64
	// Reason is one of the Lost constants.
	Reason string
}

// CheckedRecord is what a scrub finds of a lost record. Any part of a damaged
// one can be wrong.
type CheckedRecord struct {
	Sum   Sum // the stored one, or zero when it has another length
	Day   int64
	Table string
	// Damaged is whether the record has another checksum than the one that it
	// was stored with, or no node could have made it, or a program would read
	// it wrong.
	Damaged bool
	// Marker is whether this is a LostMarker, which is neither damaged nor
	// whole. Through is the one of the marker.
	Marker  bool
	Through int64
	// Whole is whether the record itself matches its checksum. Then only what
	// a program reads beside it can be damaged, or the day.
	Whole  bool
	Record LostRecord
}

// LostMarker stays in the place of a lost record that nobody can read. The edit
// in it can be one of this copy, so an answer to a program counts it, also after
// a restart. The record replaces the marker when a peer sends it again.
type LostMarker struct {
	Sum   Sum    // the checksum of the record
	Table string // of the edit, as far as anybody can read it
	Day   int64  // when this copy found the damage
	// Through is the change counter at that time. A later edit is not in the
	// record. Zero says that every edit of the site of this copy is later, so
	// only a store that gets a new site can write it.
	Through int64
}

const (
	LostToLaterEdit = "LostToLaterEdit" // two nodes edited the row at the same time
	LostDamaged     = "LostDamaged"     // the contents did not match the checksum
	LostSameStamp   = "LostSameStamp"   // a copy went back in time and used a stamp twice
	LostUnreadable  = "LostUnreadable"  // only of a LostMarker
)

// Possible reports whether a node could have made the record.
func (r LostRecord) Possible() bool {
	switch r.Reason {
	case LostToLaterEdit, LostDamaged, LostSameStamp:
		return r.Row.Version.Possible()
	}
	return false
}

// Tx is one transaction. A write outside Update is an error.
type Tx interface {
	// State is an error when the store can tell that something set the counter
	// back, also when edits have raised it again since.
	State() (State, error)
	// SetState writes every field except Seq, which only edits and Put raise.
	SetState(State) error

	// Own reports whether this copy has or had the site, as Change.Local does.
	Own(site int64) (bool, error)

	// Row reads the current version of a row, deleted rows included.
	Row(Key) (Change, bool, error)
	// Knows reports whether the copy has the table and every column of the
	// row. Put refuses a row that it does not know.
	Knows(Row) bool
	// Put replaces the row and its version, with its checksum. It takes the
	// next value of Seq and runs no trigger.
	Put(Row) error
	// Seal stores the checksum of a row that a program wrote, and marks the
	// row as sealed. seq is the counter of the Change that sum was computed
	// from. When the row has another counter by now it is an error, because
	// the checksum of an earlier version would make the row look damaged,
	// and a repair would replace the newer edit.
	Seal(key Key, seq int64, sum Sum) error

	// Changes calls f for each row with a counter over after, in the order
	// of the counter, until f returns false.
	Changes(after int64, f func(Change) bool) error
	// Sums calls f for each stored checksum, in any order, those of rows
	// that were edited since included. A row that was never sealed has none.
	Sums(f func(leaf uint16, sum Sum)) error
	// Doubtful counts the rows of each table whose version is doubtful, which is
	// those with a time under zero. A table with none is not in the map.
	Doubtful() (map[string]int64, error)
	// DoubtfulRows calls f for at most limit of them, until f returns false.
	DoubtfulRows(limit int, f func(Key) bool) error
	// Leaf lists the rows of a leaf that have a stored checksum, as they are in the
	// table. When damage took a row out of the index of the leaves, it is not in the list.
	Leaf(leaf uint16, f func(Listed) bool) error
	// LeafSums calls f for each checksum of a leaf in the index of the leaves, without the
	// table. So it is faster than Leaf, and damage can make the two differ.
	LeafSums(leaf uint16, f func(Sum)) error
	// RepairLeaves makes that index again from the tables. Put and Seal fail for a row that
	// is not in the index with the checksum that the table has.
	RepairLeaves() error

	// Strays reads the next limit rows of the tables of the programs, after a
	// key, and calls f with each one that has no version, until f returns
	// false. The Version has only the columns. The zero Key starts with the
	// first table. It returns the last key that it read, and whether there is
	// no other row.
	Strays(after Key, limit int, f func(Row) bool) (last Key, whole bool, err error)

	// Stray reads one such row.
	Stray(Key) (Row, bool, error)

	// AddLost stores a record. If the copy has it, the earliest day stays, and
	// everything else that differs is written again.
	// The row can have a table or a column that the copy does not know.
	AddLost(LostRecord) error
	// Lost calls f for each record of a day that is whole.
	Lost(day int64, f func(LostRecord) bool) error
	// CheckLost reads the next limit records in the order of the stored
	// checksums, and calls f with each. It goes on after a stored checksum, or
	// starts with the first record when after is empty. It returns the last
	// checksum that it read, and whether there is no other record. The function
	// f cannot use the Tx.
	CheckLost(after []byte, limit int, f func(CheckedRecord)) (last []byte, whole bool, err error)
	// DropDamagedLost removes the record that is stored under a checksum. The
	// zero one stands for each stored checksum of another length.
	DropDamagedLost(Sum) error
	// MarkLost stores a marker under the checksum of a record, in the place of
	// what is there. AddLost of the record replaces it, and DropLost removes it
	// by its day.
	MarkLost(LostMarker) error
	// LostDays lists the days that have a record.
	LostDays() ([]int64, error)
	// DropLost removes the records of every day before day.
	DropLost(day int64) error
}
