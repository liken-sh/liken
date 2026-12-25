package simulate

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Memory is a Disk in memory. Each commit has a list of what undoes it, so a
// power cut can take back the commits that were not synced.
type Memory struct {
	data    data
	commits [][]func(*data) // since the last sync, oldest first
	undo    []func(*data)   // of the open transaction
	writing bool
	lies    bool
	life    int
}

type data struct {
	schema int
	state  replica.State
	sites  []int64 // every site that this copy had
	rows   []record
	index  map[string]int32
	leaves map[uint16][]int32
	// misplaced has the rows whose stored leaf was damaged at some time.
	misplaced []int32
	order     []int32 // order[seq-1] is the row that took the number, if it is still the last
	lost      []lostRow
	strays    []replica.Row // in the table, and without a version
}

// lostRow is a record with the checksum that it was stored with.
type lostRow struct {
	replica.LostRecord
	sum    replica.Sum
	marker *replica.LostMarker // in the place of the record
	broken bool                // the marker does not match its checksum
}

func (l lostRow) whole() bool { return l.marker == nil && l.Row.Sum() == l.sum && l.Possible() }

type record struct {
	replica.Change
	leaf    uint16
	present bool
	entry   entry
}

// entry is what the index of the leaves has for a row.
type entry struct {
	leaf uint16
	sum  replica.Sum
}

var errMalformed = errors.New("the index has no entry for a row of the table")

// inTable is the entry that belongs to a row of the table.
func (r *record) inTable() entry {
	if !r.present || r.Sum == (replica.Sum{}) {
		return entry{}
	}
	return entry{r.Leaf, r.Sum}
}

var errDead = errors.New("the node that opened this store was stopped")

// NewMemory is an empty disk.
func NewMemory() (Disk, error) {
	return &Memory{data: data{index: map[string]int32{}, leaves: map[uint16][]int32{}}}, nil
}

func (m *Memory) Open(site int64) (replica.Store, error) {
	if m.data.state.Site == 0 {
		m.data.state.Site = site
		m.data.sites = []int64{site}
		m.commits = nil
	}
	return &memoryStore{disk: m, life: m.life}, nil
}

func (m *Memory) Edit(now int64, key replica.Key, dead bool, columns []replica.Column) (bool, error) {
	d := &m.data
	if !d.knows(key.Table, columns) {
		return false, nil
	}
	i, ok := d.find(key)
	var old *replica.Version
	if ok {
		old = &d.rows[i].Version
	}
	// The same contents are an edit when nobody knew that they are true.
	if ok && !old.Doubtful() && old.Dead == dead && slices.EqualFunc(old.Columns, columns, sameColumn) || !ok && dead {
		return false, nil
	}
	v := replica.Next(old, now, d.state.Site, d.state.Seq+1, dead, columns)
	ch := replica.Change{Row: replica.Row{Key: key, Version: v}, Local: true}
	if ok {
		ch.Sum, ch.Leaf = d.rows[i].Sum, d.rows[i].Leaf
	}
	m.write(ch)
	m.commit()
	return true, nil
}

func sameColumn(a, b replica.Column) bool { return a.Name == b.Name && a.Value.Equal(b.Value) }

func (m *Memory) Migrate(schema int) error {
	old := m.data.schema
	m.data.schema = max(old, schema)
	m.undo = append(m.undo, func(d *data) { d.schema = old })
	m.commit()
	return nil
}

func (m *Memory) Kill() error {
	m.life++
	return nil
}

func (m *Memory) PowerCut(keep int) error {
	m.life++
	for len(m.commits) > keep {
		m.rollback(m.commits[len(m.commits)-1])
		m.commits = m.commits[:len(m.commits)-1]
	}
	m.data.strays = slices.DeleteFunc(slices.Clone(m.data.strays), func(r replica.Row) bool {
		_, ok := m.data.find(r.Key)
		return ok // the older page has its version again
	})
	m.commits = nil
	return nil
}

func (m *Memory) Image() (any, error) { return m.data.clone(), nil }

func (m *Memory) Restore(image any) error {
	m.life++
	old := image.(data)
	m.data = old.clone()
	m.commits = nil
	return nil
}

func (m *Memory) Flip(key replica.Key, what Flipped, bit int) (bool, error) {
	i, ok := m.data.find(key)
	if !ok {
		return false, nil
	}
	r := &m.data.rows[i]
	if !r.Sealed && what != EntrySum && what != Entry && (what == Checksum || what >= Leaf) {
		return false, nil // the next seal writes both
	}
	if what == Checksum || what == Leaf {
		same := r.entry == r.inTable()
		defer func() {
			if same {
				r.entry = r.inTable()
			}
		}()
	}
	switch what {
	case Checksum, TableSum:
		r.Sum[bit/8%len(r.Sum)] ^= 1 << (bit % 8)
		return true, nil
	case EntrySum, Entry:
		if r.entry == (entry{}) {
			return false, nil
		}
		if r.entry.sum[bit/8%len(r.Sum)] ^= 1 << (bit % 8); what == Entry {
			r.entry = entry{}
		}
		return true, nil
	case Leaf, TableLeaf:
		wrong := r.Leaf ^ 1<<(bit%16)
		if wrong == r.leaf {
			return false, nil // no disk takes its own damage back
		}
		if r.Leaf == r.leaf {
			m.data.misplaced = append(slices.Clone(m.data.misplaced), i)
		}
		r.Leaf = wrong
		return true, nil
	}
	if what != Contents {
		return FlipVersion(&r.Version, what, bit), nil
	}
	if len(r.Version.Columns) == 0 {
		return false, nil
	}
	r.Version.Columns = slices.Clone(r.Version.Columns)
	v := &r.Version.Columns[bit%len(r.Version.Columns)].Value
	if v.Type == replica.Blob {
		v.Bytes = slices.Clone(v.Bytes)
		v.Bytes[bit%len(v.Bytes)] ^= 1
	} else {
		v.Integer ^= 1 << (3 + bit%40)
	}
	return true, nil
}

// Lose takes a part of a row away. In SQL, the row and its version are in two
// tables. A row that is gone while its version is there reads as a deleted one.
func (m *Memory) Lose(key replica.Key, what Lost) (bool, error) {
	d := &m.data
	i, ok := d.find(key)
	if !ok {
		return false, nil
	}
	old := d.rows[i]
	if what == LostRow {
		if !old.Sealed || old.Version.Dead {
			return false, nil
		}
		return FlipVersion(&d.rows[i].Version, Tombstone, 0), nil
	}
	if what == LostVersion {
		if old.Version.Dead {
			return false, nil
		}
		d.strays = append(slices.Clone(d.strays), replica.Row{Key: key, Version: replica.Version{Columns: old.Version.Columns}})
	}
	d.rows[i] = record{leaf: old.leaf}
	return true, nil
}

func (m *Memory) FlipLost(record, bit int) (bool, error) {
	if len(m.data.lost) == 0 {
		return false, nil
	}
	m.data.lost = slices.Clone(m.data.lost)
	l := &m.data.lost[record%len(m.data.lost)]
	if bit%128 >= 64 {
		l.sum[0] ^= 1 << (bit % 8)
		l.broken = l.marker != nil
		if l.whole() {
			l.sum[0] ^= 1 << (bit % 8) // no disk takes its own damage back
			return false, nil
		}
		return true, nil
	}
	if l.marker != nil {
		l.broken = true
		return true, nil
	}
	l.Row.Version.At ^= 1 << (bit % 64)
	if l.whole() {
		l.Row.Version.At ^= 1 << (bit % 64)
		return false, nil
	}
	return true, nil
}

func (m *Memory) FlipSite(bit int) error {
	m.data.state.Site ^= 1 << bit
	return nil
}

func (m *Memory) Stray(key replica.Key, columns []replica.Column) (bool, error) {
	d := &m.data
	if _, ok := d.find(key); ok || !d.knows(key.Table, columns) {
		return false, nil
	}
	d.strays = append(slices.Clone(d.strays), replica.Row{Key: key, Version: replica.Version{Columns: columns}})
	return true, nil
}

func (m *Memory) Lie() { m.lies = true }

func (m *Memory) commit() {
	if len(m.undo) > 0 {
		m.commits = append(m.commits, m.undo)
		m.undo = nil
	}
}

func (m *Memory) rollback(undo []func(*data)) {
	for _, f := range slices.Backward(undo) {
		f(&m.data)
	}
}

// write gives a row the next number.
func (m *Memory) write(ch replica.Change) {
	d := &m.data
	d.state.Seq++
	ch.Seq = d.state.Seq
	strays := d.strays
	d.strays = slices.DeleteFunc(slices.Clone(strays), func(r replica.Row) bool {
		return bytes.Equal(r.Key.Append(nil), ch.Key.Append(nil))
	})
	i, ok := d.find(ch.Key)
	if !ok {
		encoded := string(ch.Key.Append(nil))
		if i, ok = d.index[encoded]; !ok {
			i = int32(len(d.rows))
			d.rows = append(d.rows, record{leaf: ch.Key.Leaf()})
			d.index[encoded] = i
			d.leaves[d.rows[i].leaf] = append(d.leaves[d.rows[i].leaf], i)
		}
	}
	old := d.rows[i]
	d.rows[i] = record{Change: ch, leaf: old.leaf, present: true, entry: old.entry}
	d.order = append(d.order, i)
	m.undo = append(m.undo, func(d *data) {
		d.rows[i], d.strays = old, strays
		d.state.Seq--
		d.order = d.order[:len(d.order)-1]
	})
}

func (d *data) find(key replica.Key) (int32, bool) {
	i, ok := d.index[string(key.Append(nil))]
	return i, ok && d.rows[i].present
}

func (d *data) knows(table string, columns []replica.Column) bool {
	return knows(d.schema, table, "") && !slices.ContainsFunc(columns, func(c replica.Column) bool {
		return !knows(d.schema, table, c.Name)
	})
}

func (d *data) clone() data {
	c := *d
	c.sites = slices.Clone(d.sites)
	c.rows = slices.Clone(d.rows)
	c.order = slices.Clone(d.order)
	c.lost = slices.Clone(d.lost)
	c.index = make(map[string]int32, len(d.index))
	for k, v := range d.index {
		c.index[k] = v
	}
	c.leaves = make(map[uint16][]int32, len(d.leaves))
	for k, v := range d.leaves {
		c.leaves[k] = slices.Clone(v)
	}
	return c
}

// memoryStore is one life of a node's store.
type memoryStore struct {
	disk *Memory
	life int
}

func (s *memoryStore) View(f func(replica.Tx) error) error {
	if s.life != s.disk.life {
		return errDead
	}
	return f(memoryTx{s.disk})
}

func (s *memoryStore) Update(f func(replica.Tx) error) error {
	if s.life != s.disk.life {
		return errDead
	}
	m := s.disk
	m.writing = true
	defer func() { m.writing = false }()
	if err := f(memoryTx{m}); err != nil {
		m.rollback(m.undo)
		m.undo = nil
		return err
	}
	m.commit()
	return nil
}

func (s *memoryStore) TryUpdate(f func(replica.Tx) error) (bool, error) { return true, s.Update(f) }

func (s *memoryStore) Sync() error {
	if s.life != s.disk.life {
		return errDead
	}
	if !s.disk.lies {
		s.disk.commits = nil
	}
	return nil
}

type memoryTx struct{ m *Memory }

var errReadOnly = errors.New("a write in a read transaction")

func (t memoryTx) State() (replica.State, error) { return t.m.data.state, nil }

func (t memoryTx) Doubtful() (map[string]int64, error) {
	counts := map[string]int64{}
	for _, r := range t.m.data.rows {
		if r.present && r.Version.Doubtful() {
			counts[r.Key.Table]++
		}
	}
	return counts, nil
}

func (t memoryTx) DoubtfulRows(limit int, f func(replica.Key) bool) error {
	for _, r := range t.m.data.rows {
		if !r.present || !r.Version.Doubtful() {
			continue
		}
		if limit--; limit < 0 || !f(r.Key) {
			return nil
		}
	}
	return nil
}

func (t memoryTx) SetState(st replica.State) error {
	if !t.m.writing {
		return errReadOnly
	}
	d := &t.m.data
	old, sites := d.state, d.sites
	st.Seq = old.Seq
	if st == old && slices.Contains(sites, st.Site) {
		return nil
	}
	d.state = st
	if !slices.Contains(sites, st.Site) {
		d.sites = append(slices.Clone(sites), st.Site)
	}
	t.m.undo = append(t.m.undo, func(d *data) {
		seq := d.state.Seq
		d.state, d.sites = old, sites
		d.state.Seq = seq
	})
	return nil
}

func (t memoryTx) Own(site int64) (bool, error) {
	return slices.Contains(t.m.data.sites, site), nil
}

func (t memoryTx) Row(key replica.Key) (replica.Change, bool, error) {
	i, ok := t.m.data.find(key)
	if !ok {
		return replica.Change{}, false, nil
	}
	return t.m.data.rows[i].Change, true, nil
}

func (t memoryTx) Knows(r replica.Row) bool {
	return t.m.data.knows(r.Key.Table, r.Version.Columns)
}

func (t memoryTx) Put(r replica.Row) error {
	if !t.m.writing {
		return errReadOnly
	}
	if !t.Knows(r) {
		return errors.New("a row that the schema does not know")
	}
	if i, ok := t.m.data.find(r.Key); ok && t.m.data.rows[i].entry != t.m.data.rows[i].inTable() {
		return errMalformed
	}
	t.m.write(replica.Change{Row: r, Sum: r.Sum(), Leaf: r.Key.Leaf(), Sealed: true, Local: slices.Contains(t.m.data.sites, r.Version.Site)})
	row := &t.m.data.rows[t.m.data.order[t.m.data.state.Seq-1]]
	row.entry = row.inTable()
	return nil
}

func (t memoryTx) Seal(key replica.Key, seq int64, sum replica.Sum) error {
	if !t.m.writing {
		return errReadOnly
	}
	i, ok := t.m.data.find(key)
	if !ok {
		return errors.New("no such row to seal")
	}
	r := &t.m.data.rows[i]
	if r.Seq != seq {
		return fmt.Errorf("sealing the change %d of a row that is at %d", seq, r.Seq)
	}
	// A power cut that takes the seal back also takes back a bit that flipped
	// after it, because the older page returns.
	old := *r
	if r.entry != r.inTable() {
		return errMalformed
	}
	r.Sum, r.Leaf, r.Sealed = sum, key.Leaf(), true
	r.entry = r.inTable()
	t.m.undo = append(t.m.undo, func(d *data) { d.rows[i] = old })
	return nil
}

func (t memoryTx) Changes(after int64, f func(replica.Change) bool) error {
	d := &t.m.data
	for seq := after + 1; seq <= int64(len(d.order)); seq++ {
		if r := &d.rows[d.order[seq-1]]; r.present && r.Seq == seq && !f(r.Change) {
			return nil
		}
	}
	return nil
}

func (t memoryTx) Sums(f func(uint16, replica.Sum)) error {
	for i := range t.m.data.rows {
		if r := &t.m.data.rows[i]; r.present && r.Sum != (replica.Sum{}) {
			f(r.Leaf, r.Sum)
		}
	}
	return nil
}

func (t memoryTx) Leaf(leaf uint16, f func(replica.Listed) bool) error {
	for r := range t.m.data.inIndex(leaf) {
		if r.Sum != (replica.Sum{}) && !f(replica.Listed{Key: r.Key, Stamp: r.Version.Stamp, Sum: r.Sum, Sealed: r.Sealed}) {
			return nil
		}
	}
	return nil
}

func (t memoryTx) LeafSums(leaf uint16, f func(replica.Sum)) error {
	for r := range t.m.data.inIndex(leaf) {
		f(r.entry.sum)
	}
	return nil
}

func (t memoryTx) RepairLeaves() error {
	if !t.m.writing {
		return errReadOnly
	}
	d := &t.m.data
	for i := range d.rows {
		r := &d.rows[i]
		if was, is := r.entry, r.inTable(); was != is {
			r.entry = is
			t.m.undo = append(t.m.undo, func(d *data) { d.rows[i].entry = was })
		}
	}
	return nil
}

// inIndex gives the rows of a leaf that the index has.
func (d *data) inIndex(leaf uint16) iter.Seq[*record] {
	return func(yield func(*record) bool) {
		rows := d.leaves[leaf]
		for x, i := range d.misplaced {
			if d.rows[i].leaf != leaf && !slices.Contains(d.misplaced[:x], i) {
				rows = append(rows[:len(rows):len(rows)], i)
			}
		}
		for _, i := range rows {
			if r := &d.rows[i]; r.present && r.entry.leaf == leaf && r.entry.sum != (replica.Sum{}) && !yield(r) {
				return
			}
		}
	}
}

func (t memoryTx) AddLost(l replica.LostRecord) error {
	if !t.m.writing {
		return errReadOnly
	}
	d := &t.m.data
	old, sum := d.lost, l.Row.Sum()
	t.m.undo = append(t.m.undo, func(d *data) { d.lost = old })
	for i := range d.lost {
		if d.lost[i].sum == sum {
			d.lost = slices.Clone(d.lost)
			if d.lost[i].whole() {
				l.Day = min(d.lost[i].Day, l.Day)
			}
			d.lost[i].LostRecord, d.lost[i].marker, d.lost[i].broken = l, nil, false
			return nil
		}
	}
	d.lost = append(d.lost[:len(d.lost):len(d.lost)], lostRow{LostRecord: l, sum: sum})
	return nil
}

func (t memoryTx) Lost(day int64, f func(replica.LostRecord) bool) error {
	for _, l := range t.m.data.lost {
		if l.Day == day && l.whole() && !f(l.LostRecord) {
			return nil
		}
	}
	return nil
}

func (t memoryTx) CheckLost(after []byte, limit int, f func(replica.CheckedRecord)) (last []byte, whole bool, err error) {
	all := slices.Clone(t.m.data.lost)
	slices.SortFunc(all, func(a, b lostRow) int { return bytes.Compare(a.sum[:], b.sum[:]) })
	for _, l := range all {
		if bytes.Compare(l.sum[:], after) <= 0 {
			continue
		}
		if limit--; limit < 0 {
			return last, false, nil
		}
		last = l.sum[:]
		if m := l.marker; m != nil && !l.broken {
			f(replica.CheckedRecord{Sum: l.sum, Day: m.Day, Table: m.Table, Marker: true, Through: m.Through})
			continue
		}
		f(replica.CheckedRecord{Sum: l.sum, Day: l.Day, Table: l.Row.Key.Table, Damaged: !l.whole(), Whole: l.whole(), Record: l.LostRecord})
	}
	return last, true, nil
}

func (t memoryTx) DropDamagedLost(sum replica.Sum) error {
	if !t.m.writing {
		return errReadOnly
	}
	t.keepLost(func(l lostRow) bool { return l.sum != sum })
	return nil
}

func (t memoryTx) MarkLost(m replica.LostMarker) error {
	if err := t.DropDamagedLost(m.Sum); err != nil {
		return err
	}
	d := &t.m.data
	d.lost = append(d.lost, lostRow{LostRecord: replica.LostRecord{Day: m.Day}, sum: m.Sum, marker: &m})
	return nil
}

func (t memoryTx) keepLost(keep func(lostRow) bool) {
	d := &t.m.data
	old := d.lost
	d.lost = nil
	for _, l := range old {
		if keep(l) {
			d.lost = append(d.lost, l)
		}
	}
	t.m.undo = append(t.m.undo, func(d *data) { d.lost = old })
}

func (t memoryTx) Strays(after replica.Key, limit int, f func(replica.Row) bool) (replica.Key, bool, error) {
	rows := slices.Clone(t.m.data.strays)
	slices.SortFunc(rows, func(a, b replica.Row) int { return bytes.Compare(a.Key.Append(nil), b.Key.Append(nil)) })
	for _, r := range rows {
		if after.Table != "" && bytes.Compare(r.Key.Append(nil), after.Append(nil)) <= 0 {
			continue
		}
		if limit--; limit < 0 {
			return after, false, nil
		}
		after = r.Key
		if !f(r) {
			return after, false, nil
		}
	}
	return after, true, nil
}

func (t memoryTx) Stray(key replica.Key) (replica.Row, bool, error) {
	for _, r := range t.m.data.strays {
		if bytes.Equal(r.Key.Append(nil), key.Append(nil)) {
			return r, true, nil
		}
	}
	return replica.Row{}, false, nil
}

func (t memoryTx) LostDays() (days []int64, err error) {
	for _, l := range t.m.data.lost {
		if !slices.Contains(days, l.Day) {
			days = append(days, l.Day)
		}
	}
	slices.Sort(days)
	return days, nil
}

func (t memoryTx) DropLost(day int64) error {
	if !t.m.writing {
		return errReadOnly
	}
	t.keepLost(func(l lostRow) bool { return l.Day >= day })
	return nil
}
