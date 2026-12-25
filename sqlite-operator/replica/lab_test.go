package replica_test

import (
	"cmp"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

const (
	day  = 24 * 60 * 60 * 1000
	noon = 20_000*day + day/2
)

// lab is some copies on disks in memory. A test sends each event itself, so
// there is no thread and no clock.
type lab struct {
	t       *testing.T
	now     int64
	nodes   map[string]*node
	names   []string
	session uint64
	sent    []sent
	largest int // the size of the largest message
	bytes   int // of all the messages
}

type node struct {
	disk     simulate.Disk
	store    replica.Store
	copy     *replica.Copy
	answers  []replica.Answer
	compared []replica.Compared
	alerts   []replica.AlertKind
	lost     int                // Output.Lost
	locked   bool               // a program keeps the write lock
	unsealed []replica.Unsealed // the list that the agent has on its disk
	refuses  error              // of the disk, for every write
	listLost bool               // the agent finds that its file with the list is damaged
	notWhole bool               // Output.NotWhole of the last event
}

type lockable struct {
	replica.Store
	node *node
}

func (s lockable) Update(f func(replica.Tx) error) error {
	if s.node.refuses != nil {
		return s.node.refuses
	}
	return s.Store.Update(f)
}

func (s lockable) TryUpdate(f func(replica.Tx) error) (bool, error) {
	if s.node.refuses != nil {
		return false, s.node.refuses
	}
	if s.node.locked {
		return false, nil
	}
	return s.Store.TryUpdate(f)
}

type sent struct {
	from, to string
	replica.Message
	bulk bool
}

// newLab connects durable copies with the names, and lets them compare.
func newLab(t *testing.T, names ...string) *lab {
	l := &lab{t: t, now: noon, nodes: map[string]*node{}, names: names}
	for _, name := range names {
		disk, err := simulate.NewMemory()
		l.must(err)
		l.must(disk.Migrate(len(simulate.Schemas) - 1))
		l.nodes[name] = &node{disk: disk}
		l.start(name)
	}
	l.connectAll()
	l.deliver()
	return l
}

func (l *lab) newSite() int64 { l.session++; return int64(5000 + l.session) }

func (l *lab) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

// boot starts a node again. As in the agent, the store has the new site before the copy
// opens it.
func (l *lab) boot(name string) {
	l.t.Helper()
	store, err := l.nodes[name].disk.Open(1)
	l.must(err)
	l.must(store.Update(func(tx replica.Tx) error { return replica.Renew(tx, l.newSite(), false) }))
	l.start(name)
}

// start opens the copy of a node, for the first time or again.
func (l *lab) start(name string) {
	n := l.nodes[name]
	l.session++
	var err error
	n.store, err = n.disk.Open(int64(1000 + l.session))
	l.must(err)
	n.store = lockable{n.store, n}
	n.copy, err = replica.Open(n.store, l.session<<32, replica.Config{Unsealed: n.unsealed, UnsealedLost: n.listLost, Copies: 2, Durable: true, Registered: true, NewSite: l.newSite})
	l.must(err)
	var peers []replica.Peer
	for _, other := range l.names {
		if other != name {
			peers = append(peers, replica.Peer{Name: other, Durable: true})
		}
	}
	l.take(name)(n.copy.SetPeers(l.now, peers))
}

func (l *lab) connectAll() {
	for _, a := range l.names {
		for _, b := range l.names {
			if a != b {
				l.take(a)(l.nodes[a].copy.Connected(l.now, b))
			}
		}
	}
}

// take does what the output of a node says.
func (l *lab) take(name string) func(replica.Output, error) {
	return func(out replica.Output, err error) {
		l.t.Helper()
		l.must(err)
		n := l.nodes[name]
		if n.notWhole = out.NotWhole; out.Unsealed != nil {
			n.unsealed = *out.Unsealed
		}
		for _, s := range out.Sends {
			l.sent = append(l.sent, sent{name, s.Peer, s.Message, s.Bulk})
		}
		n.answers = append(n.answers, out.Answers...)
		n.compared = append(n.compared, out.Compared...)
		for _, a := range out.Alerts {
			n.alerts = append(n.alerts, a.Kind)
		}
		for _, count := range out.Lost {
			n.lost += count
		}
	}
}

// deliver passes the messages on until there are none.
func (l *lab) deliver() {
	l.t.Helper()
	for len(l.sent) > 0 {
		l.deliverOne()
	}
}

func (l *lab) deliverOne() {
	l.t.Helper()
	s := l.sent[0]
	l.sent = l.sent[1:]
	b := s.Encode()
	l.largest = max(l.largest, len(b))
	l.bytes += len(b)
	m, err := replica.Decode(b)
	l.must(err)
	l.take(s.to)(l.nodes[s.to].copy.Receive(l.now, s.from, m))
}

func value(v int64) replica.Value { return replica.Value{Type: replica.Integer, Integer: v} }

func blob(size int) replica.Value {
	return replica.Value{Type: replica.Blob, Bytes: make([]byte, size)}
}

func play(id int64) replica.Key {
	return replica.Key{Table: "plays", Values: []replica.Value{value(id)}}
}

// write commits an edit of a program and does not wake the copy.
func (l *lab) write(name string, id int64, v replica.Value) {
	l.t.Helper()
	changed, err := l.nodes[name].disk.Edit(l.now, play(id), false, []replica.Column{{Name: "position", Value: v}})
	l.must(err)
	if !changed {
		l.t.Fatalf("the edit of row %d on %s changed nothing", id, name)
	}
}

func (l *lab) wake(name string) {
	l.t.Helper()
	l.take(name)(l.nodes[name].copy.Wake(l.now))
}

func (l *lab) compare(name, peer string) {
	l.t.Helper()
	l.take(name)(l.nodes[name].copy.Compare(l.now, peer))
}

func (l *lab) scrub(name string) {
	l.t.Helper()
	out, _, err := l.nodes[name].copy.Scrub(l.now, 1000)
	l.take(name)(out, err)
}

// tick lets time pass on every node.
func (l *lab) tick(milliseconds int64) {
	l.t.Helper()
	l.now += milliseconds
	for _, name := range l.names {
		l.take(name)(l.nodes[name].copy.Tick(l.now))
	}
}

func (l *lab) state(name string) (st replica.State) {
	l.t.Helper()
	l.must(l.nodes[name].store.View(func(tx replica.Tx) (err error) { st, err = tx.State(); return err }))
	return st
}

// wait asks for the edits of a node after the counter from.
func (l *lab) wait(name string, id uint64, from int64) {
	l.t.Helper()
	st := l.state(name)
	l.take(name)(l.nodes[name].copy.Wait(l.now, id, st.Site, from, st.Seq))
}

// position reads a row, or -1 when there is none.
func (l *lab) position(name string, id int64) (got int64) {
	l.t.Helper()
	l.must(l.nodes[name].store.View(func(tx replica.Tx) error {
		ch, ok, err := tx.Row(play(id))
		switch {
		case !ok:
			got = -1
		case len(ch.Version.Columns) > 0:
			got = cmp.Or(ch.Version.Columns[0].Value.Integer, int64(len(ch.Version.Columns[0].Value.Bytes)))
		}
		return err
	}))
	return got
}

// want checks that each node has the position for a row.
func (l *lab) want(id, position int64, names ...string) {
	l.t.Helper()
	for _, name := range names {
		if got := l.position(name, id); got != position {
			l.t.Errorf("row %d on %s: got position %d, want %d", id, name, got, position)
		}
	}
}

func (l *lab) lostRecords(name string) (count int) {
	l.t.Helper()
	l.must(l.nodes[name].store.View(func(tx replica.Tx) error {
		days, err := tx.LostDays()
		for _, d := range days {
			l.must(tx.Lost(d, func(replica.LostRecord) bool { count++; return true }))
		}
		return err
	}))
	return count
}
