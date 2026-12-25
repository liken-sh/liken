// Package storetest checks that a replica.Store does what the interface
// says. The SQLite store and the store of the simulator both run it.
package storetest

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Schema is the schema that a Copy must have.
const Schema = `
CREATE TABLE a (k TEXT NOT NULL PRIMARY KEY, x TEXT, y INTEGER NOT NULL DEFAULT 7);
CREATE TABLE b (site INTEGER NOT NULL, n BLOB NOT NULL, z, PRIMARY KEY (site, n)) WITHOUT ROWID;`

// Copy is an empty store with Schema, whose State has a site.
type Copy struct {
	Store replica.Store
	// Edit writes a row the way a program does: with the next value of the
	// counter, the version of replica.Next, and no checksum.
	Edit func(key replica.Key, dead bool, columns []replica.Column)
}

func text(s string) replica.Value {
	return replica.Value{Type: replica.Text, Bytes: []byte(s)}
}

func integer(i int64) replica.Value { return replica.Value{Type: replica.Integer, Integer: i} }

func keyA(k string) replica.Key {
	return replica.Key{Table: "a", Values: []replica.Value{text(k)}}
}

func x(s string) []replica.Column { return []replica.Column{{Name: "x", Value: text(s)}} }

func remote(key replica.Key, at, n int64, columns []replica.Column) replica.Row {
	return replica.Row{Key: key, Version: replica.Version{
		Stamp: replica.Stamp{At: at, Site: 1000, N: n}, From: n, Columns: columns,
		Past: []replica.Run{{Site: 900, From: 1, Through: 4}},
	}}
}

// fixture runs transactions that must not fail.
type fixture struct {
	*testing.T
	Copy
}

func (f fixture) view(run func(replica.Tx) error) {
	f.Helper()
	if err := f.Store.View(run); err != nil {
		f.Fatal(err)
	}
}

func (f fixture) update(run func(replica.Tx) error) {
	f.Helper()
	if err := f.Store.Update(run); err != nil {
		f.Fatal(err)
	}
}

func (f fixture) put(rows ...replica.Row) {
	f.Helper()
	f.update(func(tx replica.Tx) error {
		for _, r := range rows {
			if err := tx.Put(r); err != nil {
				return err
			}
		}
		return nil
	})
}

func (f fixture) row(key replica.Key) (c replica.Change, found bool) {
	f.Helper()
	f.view(func(tx replica.Tx) (err error) {
		c, found, err = tx.Row(key)
		return err
	})
	return c, found
}

func (f fixture) state() (s replica.State) {
	f.Helper()
	f.view(func(tx replica.Tx) (err error) {
		s, err = tx.State()
		return err
	})
	return s
}

func (f fixture) changes(after int64) (all []replica.Change) {
	f.Helper()
	f.view(func(tx replica.Tx) error {
		return tx.Changes(after, func(c replica.Change) bool { all = append(all, c); return true })
	})
	return all
}

func (f fixture) sums() (all []replica.Sum) {
	f.Helper()
	f.view(func(tx replica.Tx) error {
		return tx.Sums(func(_ uint16, s replica.Sum) { all = append(all, s) })
	})
	return all
}

func (f fixture) leaf(leaf uint16) (all []replica.Listed) {
	f.Helper()
	f.view(func(tx replica.Tx) error {
		return tx.Leaf(leaf, func(l replica.Listed) bool { all = append(all, l); return true })
	})
	return all
}

func (f fixture) seal(key replica.Key) replica.Sum {
	f.Helper()
	var sum replica.Sum
	f.update(func(tx replica.Tx) error {
		c, _, err := tx.Row(key)
		sum = c.Row.Sum()
		return cmp.Or(err, tx.Seal(key, c.Seq, sum))
	})
	return sum
}

func (f fixture) lost(day int64) (all []replica.LostRecord) {
	f.Helper()
	f.view(func(tx replica.Tx) error {
		return tx.Lost(day, func(r replica.LostRecord) bool { all = append(all, r); return true })
	})
	return all
}

func (f fixture) addLost(records ...replica.LostRecord) {
	f.Helper()
	f.update(func(tx replica.Tx) error {
		for _, r := range records {
			if err := tx.AddLost(r); err != nil {
				return err
			}
		}
		return nil
	})
}

// Run runs every check, each on a new copy.
func Run(t *testing.T, newCopy func(*testing.T) Copy) {
	for _, c := range []struct {
		name string
		run  func(fixture)
	}{
		{"a put row reads back", putReadsBack},
		{"a deleted row reads back", putDeleted},
		{"a put raises the counter by one", putCounts},
		{"a put row is sealed and not local", putIsSealed},
		{"a repair with the same version is a change", repairIsAChange},
		{"an edit is local and not sealed", editIsLocal},
		{"an edit stays local after a new site", editStaysLocal},
		{"the sites of the copy", ownSites},
		{"an edit after a seal keeps the old checksum", editKeepsSum},
		{"a seal of a version that is gone", sealIsLate},
		{"an edit on a remote version", editOnRemote},
		{"an edit on a later version from the same site", editOnOwnLater},
		{"a row that does not exist", missingRow},
		{"a key that is an integer or a real", numericKey},
		{"what the copy knows", knows},
		{"a put of an unknown row fails", putUnknown},
		{"changes come in the order of the counter", changesInOrder},
		{"changes stop when asked", changesStop},
		{"changes allow writes", changesAllowWrites},
		{"the leaf lists the sealed rows", leafLists},
		{"doubtful rows are counted", doubtfulRows},
		{"the same contents end the doubt", sameContentsAreAnEdit},
		{"state", stateKeepsSeq},
		{"a new site between two writes", newSiteInUpdate},
		{"a failed update changes nothing", updateRollsBack},
		{"a view cannot write", viewCannotWrite},
		{"an update sees its own writes", updateSeesItself},
		{"lost records", lostRecords},
		{"a lost record of an unknown table", lostUnknown},
		{"lost days", lostDays},
		{"the marker of a lost record", lostMarker},
	} {
		t.Run(c.name, func(t *testing.T) { c.run(fixture{t, newCopy(t)}) })
	}
}

func (f fixture) same(got, want replica.Row) {
	f.Helper()
	if g, w := string(got.Append(nil)), string(want.Append(nil)); g != w {
		f.Errorf("got the row\n%+v\nwant\n%+v", got, want)
	}
}

func putReadsBack(f fixture) {
	for _, r := range []replica.Row{
		remote(keyA("one"), 5, 1, x("hello")),
		remote(keyA("one"), 6, 2, []replica.Column{{Name: "x", Value: text("a\x00b\xff")}, {Name: "y", Value: integer(-1 << 63)}}),
		remote(keyA("one"), 7, 3, nil),
		remote(keyA(""), 7, 3, []replica.Column{{Name: "x", Value: text("")}}),
		remote(replica.Key{Table: "b", Values: []replica.Value{integer(-5), {Type: replica.Blob, Bytes: []byte{0, 1}}}}, 9, 4,
			[]replica.Column{{Name: "z", Value: replica.Value{Type: replica.Real, Real: 1.5}}}),
	} {
		f.put(r)
		got, _ := f.row(r.Key)
		f.same(got.Row, r)
		if got.Sum != r.Sum() {
			f.Errorf("the stored checksum is not the one of the row %+v", r)
		}
	}
}

func putDeleted(f fixture) {
	dead := remote(keyA("one"), 6, 2, nil)
	dead.Version.Dead = true
	f.put(remote(keyA("one"), 5, 1, x("hello")), dead)
	got, found := f.row(keyA("one"))
	if !found {
		f.Fatal("the deleted row has no version")
	}
	f.same(got.Row, dead)
}

func putCounts(f fixture) {
	before := f.state().Seq
	r := remote(keyA("one"), 5, 1, x("hello"))
	f.put(r, r)
	if got := f.state().Seq; got != before+2 {
		f.Errorf("the counter went from %d to %d", before, got)
	}
	if got, _ := f.row(r.Key); got.Seq != before+2 {
		f.Errorf("the row has the counter %d, want %d", got.Seq, before+2)
	}
}

func putIsSealed(f fixture) {
	// The counter of the sender can be the same number as the copy's own.
	f.put(remote(keyA("one"), 5, f.state().Seq+1, nil))
	if got, _ := f.row(keyA("one")); !got.Sealed || got.Local {
		f.Errorf("sealed %t, local %t", got.Sealed, got.Local)
	}
}

func repairIsAChange(f fixture) {
	r := remote(keyA("one"), 5, 1, x("hello"))
	f.put(r)
	before := f.state().Seq
	f.put(r)
	got := f.changes(before)
	if len(got) != 1 || got[0].Seq != before+1 {
		f.Fatalf("after the repair, a reader at the counter %d finds %+v", before, got)
	}
	f.same(got[0].Row, r)
}

func editIsLocal(f fixture) {
	f.Edit(keyA("one"), false, x("mine"))
	got, _ := f.row(keyA("one"))
	if got.Sealed || !got.Local || got.Sum != (replica.Sum{}) {
		f.Errorf("sealed %t, local %t, checksum %x", got.Sealed, got.Local, got.Sum)
	}
	if s := f.state(); got.Version.Site != s.Site || got.Version.N != s.Seq || got.Seq != s.Seq || got.Version.From != s.Seq {
		f.Errorf("got the version %+v at %d, and the state %+v", got.Version, got.Seq, s)
	}
	if n := len(f.sums()); n != 0 {
		f.Errorf("a row that was never sealed has %d checksums", n)
	}
}

func editStaysLocal(f fixture) {
	f.Edit(keyA("one"), false, x("mine"))
	s := f.state()
	s.Site = 77
	f.update(func(tx replica.Tx) error { return tx.SetState(s) })
	if got, _ := f.row(keyA("one")); !got.Local {
		f.Error("the edit under the earlier site is not local")
	}
}

func ownSites(f fixture) {
	first := f.state()
	next := first
	next.Site = 77
	f.update(func(tx replica.Tx) error { return tx.SetState(next) })
	f.put(remote(keyA("one"), 5, 1, nil))
	f.view(func(tx replica.Tx) error {
		for _, c := range []struct {
			name string
			site int64
			want bool
		}{{"the present site", 77, true}, {"the earlier site", first.Site, true}, {"the site of a merged row", 1000, false}, {"a site in its history", 900, false}} {
			if got, err := tx.Own(c.site); got != c.want || err != nil {
				f.Errorf("%s: got %t and the error %v", c.name, got, err)
			}
		}
		return nil
	})
}

func editKeepsSum(f fixture) {
	key := keyA("one")
	f.Edit(key, false, x("first"))
	sum := f.seal(key)
	if got, _ := f.row(key); !got.Sealed || got.Sum != sum {
		f.Errorf("after the seal: sealed %t, checksum %x, want %x", got.Sealed, got.Sum, sum)
	}
	f.Edit(key, false, x("second"))
	if got, _ := f.row(key); got.Sealed || got.Sum != sum {
		f.Errorf("after the edit: sealed %t, checksum %x, want %x", got.Sealed, got.Sum, sum)
	}
	if got := f.sums(); len(got) != 1 || got[0] != sum {
		f.Errorf("the checksums are %x, want only %x", got, sum)
	}
	if got := f.leaf(key.Leaf()); len(got) != 1 || got[0].Sealed || got[0].Sum != sum {
		f.Errorf("the leaf has %+v", got)
	}
	f.Edit(key, true, nil)
	if got, _ := f.row(key); got.Sealed || got.Sum != sum || !got.Version.Dead {
		f.Errorf("after the delete: %+v", got)
	}
}

// The checksum of an earlier version on a later one would make the later one
// look damaged.
func sealIsLate(f fixture) {
	key := keyA("one")
	f.Edit(key, false, x("first"))
	read, _ := f.row(key)
	f.Edit(key, false, x("second"))
	if err := f.Store.Update(func(tx replica.Tx) error { return tx.Seal(key, read.Seq, read.Row.Sum()) }); err == nil {
		f.Error("the late seal gave no error")
	}
	if got, _ := f.row(key); got.Sealed || got.Sum != (replica.Sum{}) {
		f.Errorf("after the late seal: sealed %t, checksum %x", got.Sealed, got.Sum)
	}
}

// The file went back in time, a peer sent back this site's own later edit,
// and a program edits the row before the copy has its new site.
func editOnOwnLater(f fixture) {
	r := remote(keyA("one"), 5, 8, x("later"))
	r.Version.Site = f.state().Site
	f.put(r)
	f.Edit(r.Key, false, x("mine"))
	s := f.state()
	got, _ := f.row(r.Key)
	f.same(got.Row, replica.Row{Key: r.Key, Version: replica.Next(&r.Version, got.Version.At, s.Site, s.Seq, false, x("mine"))})
	if v := got.Version; v.From != v.N || len(v.Past) != 2 {
		f.Errorf("got the run %d to %d after %v", v.From, v.N, v.Past)
	}
}

func editOnRemote(f fixture) {
	r := remote(keyA("one"), 1<<50, 9, x("theirs"))
	f.put(r)
	f.Edit(r.Key, false, x("mine"))
	s := f.state()
	got, _ := f.row(r.Key)
	f.same(got.Row, replica.Row{Key: r.Key, Version: replica.Next(&r.Version, 0, s.Site, s.Seq, false, x("mine"))})
}

func missingRow(f fixture) {
	for _, key := range []replica.Key{keyA("none"), {Table: "none", Values: []replica.Value{text("k")}}} {
		if got, found := f.row(key); found {
			f.Errorf("%+v is %+v", key, got)
		}
	}
}

func numericKey(f fixture) {
	key := func(site replica.Value) replica.Key {
		return replica.Key{Table: "b", Values: []replica.Value{site, {Type: replica.Real, Real: 2}}}
	}
	f.put(remote(key(integer(1)), 5, 1, nil))
	got, found := f.row(key(replica.Value{Type: replica.Real, Real: 1}))
	if !found || got.Key.Values[1].Type != replica.Integer {
		f.Errorf("got %+v, found %t", got.Key, found)
	}
}

func knows(f fixture) {
	f.view(func(tx replica.Tx) error {
		for _, c := range []struct {
			name string
			row  replica.Row
			want bool
		}{
			{"a row", remote(keyA("k"), 1, 1, x("v")), true},
			{"a row of defaults", remote(keyA("k"), 1, 1, nil), true},
			{"another table", remote(replica.Key{Table: "c", Values: []replica.Value{text("k")}}, 1, 1, nil), false},
			{"another column", remote(keyA("k"), 1, 1, []replica.Column{{Name: "w", Value: text("v")}}), false},
			{"a key with a null", remote(replica.Key{Table: "a", Values: []replica.Value{{}}}, 1, 1, nil), false},
			{"another key", remote(replica.Key{Table: "a", Values: []replica.Value{text("k"), text("l")}}, 1, 1, nil), false},
		} {
			if got := tx.Knows(c.row); got != c.want {
				f.Errorf("%s: got %t", c.name, got)
			}
		}
		return nil
	})
}

func putUnknown(f fixture) {
	err := f.Store.Update(func(tx replica.Tx) error {
		return tx.Put(remote(replica.Key{Table: "c", Values: []replica.Value{text("k")}}, 1, 1, nil))
	})
	if err == nil {
		f.Error("the row was written")
	}
	c := replica.Key{Table: "c", Values: []replica.Value{text("k")}}
	if err := f.Store.Update(func(tx replica.Tx) error { return tx.Seal(c, 1, replica.Sum{}) }); err == nil {
		f.Error("the row was sealed")
	}
	f.view(func(tx replica.Tx) error {
		_, found, err := tx.Stray(c)
		if found {
			f.Error("the copy has a row of a table that it does not have")
		}
		return err
	})
}

func changesInOrder(f fixture) {
	b := replica.Key{Table: "b", Values: []replica.Value{integer(1), integer(2)}}
	f.put(remote(keyA("1"), 1, 1, nil), remote(b, 1, 2, nil), remote(keyA("2"), 1, 3, nil), remote(keyA("1"), 2, 4, nil))
	var tables []string
	last := int64(0)
	for _, c := range f.changes(0) {
		if c.Seq <= last {
			f.Errorf("the counter %d follows %d", c.Seq, last)
		}
		last = c.Seq
		tables = append(tables, c.Key.Table)
	}
	if !slices.Equal(tables, []string{"b", "a", "a"}) {
		f.Errorf("got the changes of %q", tables)
	}
	if got := f.changes(last - 1); len(got) != 1 || got[0].Version.N != 4 {
		f.Errorf("after the counter %d: %+v", last-1, got)
	}
}

func changesStop(f fixture) {
	f.put(remote(keyA("1"), 1, 1, nil), remote(keyA("2"), 1, 2, nil))
	calls := 0
	f.view(func(tx replica.Tx) error {
		return tx.Changes(0, func(replica.Change) bool { calls++; return false })
	})
	if calls != 1 {
		f.Errorf("got %d calls", calls)
	}
}

func changesAllowWrites(f fixture) {
	for _, k := range []string{"1", "2", "3"} {
		f.Edit(keyA(k), false, x(k))
	}
	sealed := 0
	f.update(func(tx replica.Tx) (err error) {
		walk := tx.Changes(0, func(c replica.Change) bool {
			sealed++
			err = tx.Seal(c.Key, c.Seq, c.Row.Sum())
			return err == nil
		})
		return cmp.Or(err, walk)
	})
	if n := len(f.sums()); sealed != 3 || n != 3 {
		f.Errorf("sealed %d rows, and %d have a checksum", sealed, n)
	}
}

func leafLists(f fixture) {
	r := remote(keyA("one"), 5, 1, x("hello"))
	f.put(r)
	f.Edit(keyA("two"), false, nil)
	got := f.leaf(r.Key.Leaf())
	if len(got) != 1 || got[0].Stamp != r.Version.Stamp || got[0].Sum != r.Sum() || !got[0].Sealed ||
		string(got[0].Key.Append(nil)) != string(r.Key.Append(nil)) {
		f.Errorf("got %+v", got)
	}
	f.view(func(tx replica.Tx) error {
		calls := 0
		err := tx.Leaf(r.Key.Leaf(), func(replica.Listed) bool { calls++; return false })
		if calls != 1 {
			f.Errorf("the list went on for %d rows", calls)
		}
		return err
	})
	if got := f.leaf(keyA("two").Leaf()); len(got) != 0 {
		f.Errorf("the leaf of a row that was never sealed has %+v", got)
	}
}

func stateKeepsSeq(f fixture) {
	f.Edit(keyA("one"), false, nil)
	before := f.state()
	if before.Whole {
		f.Error("a new copy says that it is whole")
	}
	for _, whole := range []bool{true, false} {
		want := replica.State{Site: 5, Seq: before.Seq, SealedThrough: 1, HeldThrough: 1, Whole: whole}
		f.update(func(tx replica.Tx) error {
			return tx.SetState(replica.State{Site: 5, Seq: 99, SealedThrough: 1, HeldThrough: 1, Whole: whole})
		})
		if got := f.state(); got != want {
			f.Errorf("got %+v, want %+v", got, want)
		}
	}
}

// doubtful is a row whose contents nobody knows to be true.
func doubtful(key replica.Key, n int64, columns []replica.Column) replica.Row {
	return replica.Row{Key: key, Version: replica.Version{Stamp: replica.Stamp{At: -1000, Site: 1000, N: n}, From: n, Columns: columns}}
}

func (f fixture) doubtful(want map[string]int64) {
	f.Helper()
	f.view(func(tx replica.Tx) error {
		got, err := tx.Doubtful()
		if !maps.Equal(got, want) {
			f.Errorf("got the doubtful rows %v, want %v", got, want)
		}
		return err
	})
}

func doubtfulRows(f fixture) {
	b := replica.Key{Table: "b", Values: []replica.Value{integer(1), integer(2)}}
	f.put(remote(keyA("one"), 5, 1, x("a")), remote(b, 5, 2, nil))
	f.doubtful(nil)
	dead := doubtful(keyA("dead"), 5, nil)
	dead.Version.Dead = true
	f.put(doubtful(keyA("one"), 3, x("a")), doubtful(keyA("two"), 4, x("b")), dead, doubtful(b, 6, nil))
	f.doubtful(map[string]int64{"a": 3, "b": 1})
	f.put(remote(keyA("one"), 5, 7, x("a")), remote(b, 5, 8, nil))
	f.doubtful(map[string]int64{"a": 2})
}

func sameContentsAreAnEdit(f fixture) {
	b := replica.Key{Table: "b", Values: []replica.Value{integer(1), integer(2)}}
	for _, r := range []replica.Row{doubtful(keyA("one"), 3, x("a")), doubtful(b, 4, nil)} {
		f.put(r)
		seq := f.state().Seq
		f.Edit(r.Key, false, r.Version.Columns)
		got, _ := f.row(r.Key)
		if got.Seq != seq+1 || got.Sealed || !got.Local || got.Version.At < 1 {
			f.Errorf("the edit gave %+v after the counter %d", got, seq)
		}
		f.same(got.Row, replica.Row{Key: r.Key, Version: replica.Next(&r.Version, got.Version.At, f.state().Site, seq+1, false, r.Version.Columns)})
		f.Edit(r.Key, false, r.Version.Columns)
		if again := f.state().Seq; again != seq+1 {
			f.Errorf("the same contents again raised the counter from %d to %d", seq+1, again)
		}
	}
	f.doubtful(nil)
}

// A repair can give the copy a new site while it stores rows.
func newSiteInUpdate(f fixture) {
	old := f.state().Site
	f.update(func(tx replica.Tx) error {
		first := tx.Put(remote(keyA("one"), 5, 1, x("a")))
		state, err := tx.State()
		state.Site = 77
		if err := errors.Join(first, err, tx.SetState(state), tx.Put(doubtful(keyA("two"), 4, x("b")))); err != nil {
			return err
		}
		for _, site := range []int64{old, 77} {
			if own, err := tx.Own(site); !own || err != nil {
				f.Errorf("in the same update, the site %d is not of this copy: %v", site, err)
			}
		}
		return nil
	})
	f.Edit(keyA("two"), false, x("c"))
	if got, _ := f.row(keyA("two")); got.Version.Site != 77 || got.Version.N != 3 || !got.Local {
		f.Errorf("the next edit is %+v", got)
	}
}

type failure struct{}

func (failure) Error() string { return "failure" }

func lostMarker(f fixture) {
	r := replica.LostRecord{Row: remote(keyA("one"), 5, 1, x("lost")), Day: 20, Reason: replica.LostToLaterEdit}
	m := replica.LostMarker{Sum: r.Row.Sum(), Table: "a", Day: 10, Through: 7}
	checked := func() (all []replica.CheckedRecord) {
		f.view(func(tx replica.Tx) error {
			_, _, err := tx.CheckLost(nil, 10, func(c replica.CheckedRecord) { all = append(all, c) })
			return err
		})
		return all
	}
	f.addLost(r)
	f.update(func(tx replica.Tx) error { return tx.MarkLost(m) })
	got := checked()
	if len(got) != 1 || !got[0].Marker || got[0].Sum != m.Sum || got[0].Day != 10 || got[0].Table != "a" || got[0].Through != 7 || got[0].Damaged || got[0].Whole {
		f.Errorf("got %+v, want the marker", got)
	}
	if len(f.lost(10))+len(f.lost(20)) != 0 {
		f.Errorf("a day has the marker as a record")
	}
	f.addLost(r)
	if got := checked(); len(got) != 1 || !got[0].Whole || got[0].Marker || got[0].Day != 20 {
		f.Errorf("got %+v, want the record", got)
	}
	f.update(func(tx replica.Tx) error { return tx.MarkLost(m) })
	f.update(func(tx replica.Tx) error { return tx.DropLost(11) })
	if got := checked(); len(got) != 0 {
		f.Errorf("after its day the marker is still there: %+v", got)
	}
}

func updateRollsBack(f fixture) {
	before := f.state()
	err := f.Store.Update(func(tx replica.Tx) error {
		if err := tx.Put(remote(keyA("one"), 5, 1, nil)); err != nil {
			return err
		}
		return failure{}
	})
	if _, found := f.row(keyA("one")); found || !errors.Is(err, failure{}) || f.state() != before {
		f.Errorf("the row exists: %t, the error is %v, the state is %+v", found, err, f.state())
	}
}

func viewCannotWrite(f fixture) {
	f.view(func(tx replica.Tx) error {
		for name, err := range map[string]error{
			"Put":             tx.Put(remote(keyA("one"), 5, 1, nil)),
			"Seal":            tx.Seal(keyA("one"), 1, replica.Sum{}),
			"SetState":        tx.SetState(replica.State{}),
			"AddLost":         tx.AddLost(replica.LostRecord{}),
			"DropLost":        tx.DropLost(1),
			"MarkLost":        tx.MarkLost(replica.LostMarker{}),
			"DropDamagedLost": tx.DropDamagedLost(replica.Sum{}),
		} {
			if err == nil {
				f.Errorf("%s gave no error", name)
			}
		}
		return nil
	})
}

func updateSeesItself(f fixture) {
	r := remote(keyA("one"), 5, 1, x("hello"))
	f.update(func(tx replica.Tx) error {
		if err := tx.Put(r); err != nil {
			return err
		}
		got, _, err := tx.Row(r.Key)
		f.same(got.Row, r)
		return err
	})
}

func lostRecords(f fixture) {
	r := remote(keyA("one"), 5, 1, x("lost"))
	damaged := remote(keyA("one"), 5, 1, x("damaged"))
	f.addLost(
		replica.LostRecord{Row: r, Day: 20, Reason: replica.LostToLaterEdit},
		replica.LostRecord{Row: r, Day: 10, Reason: replica.LostToLaterEdit},
		replica.LostRecord{Row: r, Day: 30, Reason: replica.LostToLaterEdit},
		replica.LostRecord{Row: damaged, Day: 20, Reason: replica.LostDamaged},
	)
	first, second := f.lost(10), f.lost(20)
	if len(first) != 1 || len(second) != 1 || len(f.lost(30)) != 0 {
		f.Fatalf("got %+v and %+v", first, second)
	}
	f.same(first[0].Row, r)
	f.same(second[0].Row, damaged)
	if first[0].Day != 10 || second[0].Reason != replica.LostDamaged {
		f.Errorf("got %+v and %+v", first[0], second[0])
	}
}

func lostUnknown(f fixture) {
	r := remote(replica.Key{Table: "later", Values: []replica.Value{text("k")}}, 5, 1, x("lost"))
	f.addLost(replica.LostRecord{Row: r, Day: 10, Reason: replica.LostToLaterEdit})
	got := f.lost(10)
	if len(got) != 1 {
		f.Fatalf("got %d records", len(got))
	}
	f.same(got[0].Row, r)
}

func lostDays(f fixture) {
	for i, day := range []int64{12, 10, 11, 10} {
		f.addLost(replica.LostRecord{Row: remote(keyA("one"), int64(i), 1, nil), Day: day, Reason: replica.LostToLaterEdit})
	}
	days := func() (days []int64) {
		f.view(func(tx replica.Tx) (err error) { days, err = tx.LostDays(); return err })
		slices.Sort(days)
		return days
	}
	if got := days(); !slices.Equal(got, []int64{10, 11, 12}) {
		f.Errorf("got the days %v", got)
	}
	f.update(func(tx replica.Tx) error { return tx.DropLost(11) })
	if got := days(); !slices.Equal(got, []int64{11, 12}) {
		f.Errorf("after the drop: got the days %v", got)
	}
}
