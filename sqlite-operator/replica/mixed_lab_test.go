package replica_test

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// newMixedLab is newLab with some copies that are not durable.
func newMixedLab(t *testing.T, copies int, durable []string, names ...string) *lab {
	l := &lab{t: t, now: noon, nodes: map[string]*node{}, names: names}
	for _, name := range names {
		disk, err := simulate.NewMemory()
		l.must(err)
		l.must(disk.Migrate(len(simulate.Schemas) - 1))
		l.session++
		n := &node{disk: disk}
		n.store, err = disk.Open(int64(1000 + l.session))
		l.must(err)
		n.store = lockable{n.store, n}
		n.copy, err = replica.Open(n.store, l.session<<32, replica.Config{Copies: copies, Durable: slices.Contains(durable, name), Registered: true, NewSite: l.newSite})
		l.must(err)
		l.nodes[name] = n
		var peers []replica.Peer
		for _, other := range names {
			if other != name {
				peers = append(peers, replica.Peer{Name: other, Durable: slices.Contains(durable, other)})
			}
		}
		l.take(name)(n.copy.SetPeers(l.now, peers))
	}
	l.connectAll()
	l.deliver()
	return l
}

// cut ends the links between a node and others.
func (l *lab) cut(name string, others ...string) {
	for _, o := range others {
		l.take(name)(l.nodes[name].copy.Disconnected(l.now, o))
		l.take(o)(l.nodes[o].copy.Disconnected(l.now, name))
	}
}

// join makes the links between a node and others.
func (l *lab) join(name string, others ...string) {
	for _, o := range others {
		l.take(name)(l.nodes[name].copy.Connected(l.now, o))
		l.take(o)(l.nodes[o].copy.Connected(l.now, name))
	}
}
