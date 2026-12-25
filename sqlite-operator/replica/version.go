// Package replica keeps the copies of a database in agreement. It has no
// goroutine, clock, socket, or file: an event comes in, the package reads
// and writes a Store, and it returns the messages to send. The same events
// always give the same result, so a simulator can replay any history.
//
// plans/00-design.md describes the version of a row and the exchange.
package replica

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"slices"
	"strings"
)

// Type is the storage class of a Value. The numbers are part of the
// encoding.
type Type uint8

const (
	Null Type = iota
	Integer
	Real
	Text
	Blob
)

// Value is one SQLite value. Only the field of its Type is set. Text keeps
// the bytes that SQLite stored, which might not be valid UTF-8.
type Value struct {
	Type    Type
	Integer int64
	Real    float64
	Bytes   []byte
}

// Equal compares storage, as the encoding does: 1 and 1.0 differ, and so
// do a text and a blob with the same bytes.
func (v Value) Equal(o Value) bool {
	return bytes.Equal(appendValue(nil, v), appendValue(nil, o))
}

// Column is a column outside the primary key.
type Column struct {
	Name  string
	Value Value
}

// Key names a row: its table, and the values of the primary key in the
// order of the key.
type Key struct {
	Table  string
	Values []Value
}

// Run is the edits From to Through of one site on one row. The numbers in
// between that the site gave to other rows are no edits of this one.
type Run struct {
	Site          int64
	From, Through int64
}

func (r Run) contains(site, n int64) bool {
	return r.Site == site && r.From <= n && n <= r.Through
}

// MaxPast is how many earlier runs a version keeps. Dropping the oldest can
// report an edit as lost that somebody saw. It never hides a lost edit.
const MaxPast = 7

// Stamp names one version. Two different versions of a row have the same
// stamp only after a file went back in time.
type Stamp struct {
	At   int64 // milliseconds since the Unix epoch, or later; see Doubtful
	Site int64
	N    int64
}

// Version is one state of a row. It never changes after it is written.
type Version struct {
	Stamp
	From int64 // the start of the current run; plans/00-design.md calls it lo
	Past []Run // the earlier runs, oldest first
	Dead bool
	// Columns has the columns whose value is not the constant default,
	// sorted by name. It is empty for a deleted row.
	Columns []Column
}

// Row is a key and its version.
type Row struct {
	Key     Key
	Version Version
}

// Next is the version of an edit that a site makes on top of old. A nil old
// is a row that this copy never had. A clock that says a time before 1970 counts as
// the first millisecond, because a time under zero is for a doubtful version. The triggers of store/ compute the same
// result in SQL.
func Next(old *Version, now, site, n int64, dead bool, columns []Column) Version {
	now = max(now, 1)
	v := Version{Stamp: Stamp{At: now, Site: site, N: n}, From: n, Dead: dead, Columns: columns}
	if old == nil {
		return v
	}
	v.At = max(now, old.At+1)
	v.Past = slices.Clone(old.Past)
	// The counter is behind the old edit only after the file went back in time.
	// A run cannot end before it starts, so the edit then starts another one.
	if old.Site == site && old.N < n {
		v.From = old.From
		return v
	}
	v.Past = append(v.Past, Run{Site: old.Site, From: old.From, Through: old.N})
	if extra := len(v.Past) - MaxPast; extra > 0 {
		v.Past = v.Past[extra:]
	}
	return v
}

// Saw reports whether v was written on top of the version with stamp s,
// directly or through later versions.
func (v Version) Saw(s Stamp) bool {
	if (Run{Site: v.Site, From: v.From, Through: v.N}).contains(s.Site, s.N) {
		return true
	}
	return slices.ContainsFunc(v.Past, func(r Run) bool { return r.contains(s.Site, s.N) })
}

// runs has the edits that the version was built on, and the version, oldest first.
func (v Version) runs(yield func(Run) bool) {
	for _, r := range v.Past {
		if !yield(r) {
			return
		}
	}
	yield(Run{Site: v.Site, From: v.From, Through: v.N})
}

// goneWith has the edits of a site that are gone when a version loses: the version
// itself, and all that it was built on without those that the winner saw. A nil
// winner is not known. A version that was built on more edits than it can name
// could have any number under the ones that it names, and none over last.
func (v Version) goneWith(site int64, winner *Version, last int64) (gone []Run) {
	for r := range v.runs {
		if r.Site != site {
			continue
		}
		last = min(last, r.From-1)
		if winner != nil {
			for seen := range winner.runs {
				if seen.contains(site, r.From) {
					r.From = seen.Through + 1
				}
			}
		}
		if r.Through == v.N && r.Site == v.Site {
			r.From = min(r.From, v.N)
		}
		if r.From <= r.Through {
			gone = append(gone, r)
		}
	}
	if len(v.Past) >= MaxPast && last > 0 {
		gone = append(gone, Run{Site: site, From: 1, Through: last})
	}
	return gone
}

// Possible reports whether some site could have written the version. No copy
// stores or sends one that is not: damage made it.
func (v Version) Possible() bool {
	if !v.Stamp.possible() || !(Run{Site: v.Site, From: v.From, Through: v.N}).possible() {
		return false
	}
	if v.Doubtful() && (v.From != v.N || len(v.Past) > 0) {
		return false
	}
	return !slices.ContainsFunc(v.Past, func(r Run) bool { return !r.possible() })
}

func (s Stamp) possible() bool { return s.At >= -maxAt && s.At <= maxAt && s.Site > 0 && s.N > 0 }

// Doubtful reports whether nobody knows if the contents are true, because the row
// was damaged or had no version. Every edit has a later time, so a doubtful
// version never replaces one. It has seen no other version. The row is doubtful
// until a program writes it, or a node comes that has a whole version.
func (s Stamp) Doubtful() bool { return s.At < 0 }

// doubtful is the version of contents that a site found at a time. The time counts
// down. So when a doubtful version is damaged in its turn, the whole one of
// another node wins against what the damage left. That can fail when the damage is
// also in the time and the clock of this node is behind.
func doubtful(found Version, now, site, n int64) Version {
	at := -max(now, 1)
	if found.Possible() && found.Doubtful() {
		at = min(at, max(found.At, 1-maxAt)-1)
	}
	return Version{Stamp: Stamp{At: at, Site: site, N: n}, From: n, Dead: found.Dead, Columns: found.Columns}
}

func (r Run) possible() bool {
	return r.Site > 0 && r.From > 0 && r.From <= r.Through && r.Through < math.MaxInt64
}

// sameContents compares what a program can see of two versions.
func (v Version) sameContents(o Version) bool {
	return v.Dead == o.Dead && slices.EqualFunc(v.Columns, o.Columns, func(a, b Column) bool {
		return a.Name == b.Name && a.Value.Equal(b.Value)
	})
}

// Sum is the checksum of a row.
type Sum [16]byte

// Compare orders two versions of one row. Every node gets the same greatest
// version, whatever the order of arrival.
func Compare(a, b Row) int {
	dead := func(v Version) int {
		if v.Dead {
			return 1
		}
		return 0
	}
	if c := cmp.Or(
		cmp.Compare(a.Version.At, b.Version.At),
		cmp.Compare(a.Version.Site, b.Version.Site),
		cmp.Compare(a.Version.N, b.Version.N),
		cmp.Compare(dead(a.Version), dead(b.Version)),
	); c != 0 {
		return c
	}
	x, y := a.Sum(), b.Sum()
	return bytes.Compare(x[:], y[:])
}

// Sum is the first 16 bytes of the SHA-256 of the row's encoding.
func (r Row) Sum() Sum { return sumOf(r.Append(make([]byte, 0, 256))) }

func sumOf(encoded []byte) (s Sum) {
	full := sha256.Sum256(encoded)
	copy(s[:], full[:])
	return s
}

// Leaf is the place of a row in the tree of fingerprints: the first two
// bytes of the SHA-256 of its table and key.
func (k Key) Leaf() uint16 {
	full := sha256.Sum256(k.Append(make([]byte, 0, 64)))
	return binary.BigEndian.Uint16(full[:])
}

// Append adds the encoding of the key to b.
func (k Key) Append(b []byte) []byte {
	b = appendBytes(b, []byte(k.Table))
	b = binary.AppendUvarint(b, uint64(len(k.Values)))
	for _, v := range k.Values {
		b = appendValue(b, v.asKey())
	}
	return b
}

// asKey is the one form of the key values that SQLite finds equal. In a
// column with no declared type, 1 and 1.0 are the same key.
func (v Value) asKey() Value {
	// 2^63 is a real that no int64 equals, and converting it overflows.
	if v.Type != Real || v.Real < math.MinInt64 || v.Real >= math.MaxInt64 {
		return v
	}
	if n := int64(v.Real); float64(n) == v.Real {
		return Value{Type: Integer, Integer: n}
	}
	return v
}

// Append adds the encoding of the row to b. It is the input of the checksum
// and the form on the wire, so a change needs a new protocol version.
func (r Row) Append(b []byte) []byte {
	v := r.Version
	b = r.Key.Append(b)
	b = binary.AppendVarint(b, v.At)
	b = binary.AppendVarint(b, v.Site)
	b = binary.AppendVarint(b, v.N)
	b = binary.AppendVarint(b, v.From)
	b = binary.AppendUvarint(b, uint64(len(v.Past)))
	for _, p := range v.Past {
		b = binary.AppendVarint(b, p.Site)
		b = binary.AppendVarint(b, p.From)
		b = binary.AppendVarint(b, p.Through)
	}
	if v.Dead {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = binary.AppendUvarint(b, uint64(len(v.Columns)))
	for _, c := range v.Columns {
		b = appendBytes(b, []byte(c.Name))
		b = appendValue(b, c.Value)
	}
	return b
}

// SortColumns puts columns in the order that the encoding needs.
func SortColumns(columns []Column) {
	slices.SortFunc(columns, func(a, b Column) int { return strings.Compare(a.Name, b.Name) })
}

func appendBytes(b, data []byte) []byte {
	b = binary.AppendUvarint(b, uint64(len(data)))
	return append(b, data...)
}

func appendValue(b []byte, v Value) []byte {
	b = append(b, byte(v.Type))
	switch v.Type {
	case Integer:
		return binary.AppendVarint(b, v.Integer)
	case Real:
		if v.Real == 0 {
			// SQLite stores a negative zero, but no comparison and no
			// function in SQL can tell it from zero, so a trigger never
			// sees the change.
			v.Real = 0
		}
		return binary.BigEndian.AppendUint64(b, math.Float64bits(v.Real))
	case Text, Blob:
		return appendBytes(b, v.Bytes)
	}
	return b
}
