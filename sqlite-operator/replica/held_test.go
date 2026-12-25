package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// A peer can have a damaged row although nothing here says so. The copy asks each
// peer before it makes an edit of the contents that are there, because that edit
// would replace the true ones everywhere.
func TestNoSignOfARowAtAPeerIsNotTheAnswerOfThePeer(t *testing.T) {
	state := func(change func(*replica.State)) func(*lab) {
		return func(l *lab) {
			l.must(l.nodes["a"].store.Update(func(tx replica.Tx) error {
				st, err := tx.State()
				if err != nil {
					return err
				}
				change(&st)
				return tx.SetState(st)
			}))
			l.start("a")
		}
	}
	for _, test := range []struct {
		name string
		lose func(*lab)
	}{
		{"the store repaired its counter", func(l *lab) {
			state(func(st *replica.State) { st.SealedThrough, st.HeldThrough = 0, 0 })(l)
			l.take("a")(l.nodes["a"].copy.NewSite(l.now, 77))
		}},
		{"the number of the confirmed edits is damaged", state(func(st *replica.State) { st.HeldThrough = 1 << 40 })},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			l.wake("a")
			l.deliver()
			l.tick(2_000) // the row gets its checksum
			l.deliver()
			l.damage("a", 1)
			test.lose(l)
			l.connectAll()
			l.scrub("a")
			l.deliver()
			l.want(1, 1, "a", "b", "c")
		})
	}
	t.Run("the receipt is on its way", func(t *testing.T) {
		l := newLab(t, "a", "b", "c")
		l.write("a", 1, value(1))
		l.wake("a")
		l.deliverBut(func(s sent) bool { return s.to == "a" })
		l.now += 2_000
		l.take("a")(l.nodes["a"].copy.Tick(l.now))
		l.damage("a", 1)
		l.scrub("a")
		l.connectAll()
		l.deliver()
		l.want(1, 1, "a", "b", "c")
	})
}

func (l *lab) damage(name string, id int64) {
	l.t.Helper()
	if flipped, err := l.nodes[name].disk.Flip(play(id), simulate.Contents, 0); err != nil || !flipped {
		l.t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
}

// The edit was damaged before anybody else had it. The peers have the version
// before it, which is whole.
func TestAnOlderVersionReplacesADamagedEditThatNobodyElseHas(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("b", 1, value(1))
	l.wake("b")
	l.deliver()
	l.cut("a", "b")
	l.cut("a", "c")
	l.write("a", 1, value(2))
	l.wake("a")
	l.sent = nil
	l.tick(2_000)
	l.sent = nil
	l.damage("a", 1)
	l.scrub("a")
	l.want(1, 10, "a") // the damaged contents
	l.connectAll()
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}

// The copy started again and knows nothing of its peers. It has the only record of
// a lost edit, and no comparison has come to the records yet. An announcement with the same rows and
// other records proves the rows only.
func TestALostRecordFromBeforeTheStartIsProvedToo(t *testing.T) {
	for _, test := range []struct {
		name string
		rows int64
	}{{"with no row", 0}, {"with a row", 1}} {
		t.Run(test.name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			for id := range test.rows {
				l.write("a", id+1, value(1))
				l.wake("a")
				l.deliver()
			}
			row := replica.Row{Key: play(9), Version: replica.Next(nil, l.now, 5, 1, false, nil)}
			l.must(l.nodes["a"].store.Update(func(tx replica.Tx) error {
				return tx.AddLost(replica.LostRecord{Day: l.now / 86_400_000, Reason: replica.LostToLaterEdit, Row: row})
			}))
			l.start("a")
			l.connectAll()
			held := l.deliverBut(func(s sent) bool {
				_, lost := s.Body.(replica.TellLost)
				return lost || s.from == "a" && (is[replica.TellLost](s) || is[replica.Push](s))
			})
			// The peers have the same rows and another lost record.
			for _, s := range held {
				if s.to == "a" {
					s.Body = replica.Announce{Root: l.nodes[s.from].copy.Root(), Lost: replica.Sum{1}}
					l.sent = append(l.sent, s)
				}
			}
			l.deliverBut(func(s sent) bool { return !is[replica.Announce](s) })
			safe, err := l.nodes["a"].copy.SafeToRemove(false)
			l.must(err)
			if safe || len(held) == 0 {
				t.Errorf("the copy says %v for its removal and has the only record, and %d messages are on their way", safe, len(held))
			}
		})
	}
}

func is[T replica.Body](s sent) bool { _, ok := s.Body.(T); return ok }

// The copy opened and nobody has told it the peers yet. No peer in the list does
// not mean that every peer has answered.
func TestNoRowIsRenewedBeforeTheListOfPeersIsHere(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.damage("a", 1)
	n := l.nodes["a"]
	l.session++
	var err error
	n.store, err = n.disk.Open(int64(1000 + l.session))
	l.must(err)
	n.copy, err = replica.Open(n.store, l.session<<32, replica.Config{Copies: 2, Durable: true, Registered: true, NewSite: l.newSite})
	l.must(err)
	l.scrub("a")
	l.take("a")(n.copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "c", Durable: true}}))
	l.connectAll()
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}

// The question for a damaged row overtakes the push that has the row. The peers
// do not have it when they answer, and they get it a moment later.
func TestAQuestionForARowWaitsForThePushOfIt(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	pushes := l.deliverBut(func(s sent) bool { return is[replica.Push](s) && s.from == "a" })
	l.now += 2_000
	l.take("a")(l.nodes["a"].copy.Tick(l.now))
	l.damage("a", 1)
	l.scrub("a")
	pushes = append(pushes, l.deliverBut(func(s sent) bool { return is[replica.Push](s) && s.from == "a" })...)
	l.sent = pushes
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}

// The copy of a peer starts again and the connection stays, so the push of its
// earlier life is still on its way. The new life answers before the push comes.
func TestAQuestionForARowWaitsForThePushBeforeThePeerRestarted(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	push := func(s sent) bool { return s.from == "a" && is[replica.Push](s) && !s.bulk }
	pushes := l.deliverBut(push)
	l.now += 2_000
	l.take("a")(l.nodes["a"].copy.Tick(l.now))
	pushes = append(pushes, l.deliverBut(push)...)
	l.damage("a", 1)
	for _, name := range []string{"b", "c"} {
		l.start(name)
		l.take(name)(l.nodes[name].copy.Connected(l.now, "a"))
	}
	l.scrub("a")
	// The two lanes from a: the pushes are first in theirs, and the other one is
	// faster.
	later := l.deliverBut(func(s sent) bool { return s.from == "a" && !s.bulk })
	l.sent = append(pushes, later...)
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}

// The contents and the checksum are damaged, so no version of a peer is the very
// one that this copy sealed. The copy finds the damage before the receipt.
func TestAReceiptAfterTheDamageCounts(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	receipts := l.deliverBut(func(s sent) bool { return s.to == "a" })
	l.now += 2_000
	l.take("a")(l.nodes["a"].copy.Tick(l.now))
	l.damage("a", 1)
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Checksum, 3); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.scrub("a")
	l.sent = append(receipts, l.sent...)
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}
