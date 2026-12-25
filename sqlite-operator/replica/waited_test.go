package replica_test

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

const imported = 10_000 // the first key of the import

// behindAnImport is a lab in which the stream of a does not end: it has an import to
// send, and the first pushes of that, a whole window, got lost. Every copy has to have a row.
func behindAnImport(t *testing.T, names ...string) *lab {
	l := newMixedLab(t, len(names), names, names...)
	for id := range int64(30) {
		l.write("a", imported+id, blob(60_000))
	}
	l.wake("a")
	l.sent = nil
	return l
}

// press commits rows of a program on a and waits for them.
func (l *lab) press(id uint64, columns []replica.Column, rows ...int64) {
	l.t.Helper()
	before := l.state("a").Seq
	for _, row := range rows {
		_, err := l.nodes["a"].disk.Edit(l.now, play(row), false, columns)
		l.must(err)
	}
	l.wait("a", id, before)
}

func at(v replica.Value) []replica.Column { return []replica.Column{{Name: "position", Value: v}} }

// extras brings the peers what a sent only for its programs, and brings a the receipts.
// Every other message is lost.
func (l *lab) extras(peers ...string) {
	l.t.Helper()
	all := l.sent
	l.sent = nil
	for _, m := range all {
		p, ok := m.Body.(replica.Push)
		if !ok || !slices.Contains(peers, m.to) || slices.ContainsFunc(p.Rows, func(r replica.Row) bool { return r.Key.Values[0].Integer >= imported }) {
			continue
		}
		next := l.sent
		l.sent = []sent{m}
		l.deliverOne()
		l.sent = slices.DeleteFunc(l.sent, func(m sent) bool { _, ok := m.Body.(replica.Receipt); return !ok || m.to != "a" })
		l.deliverOne()
		l.sent = append(next, l.sent...)
	}
}

// answered checks which waits have an answer, and that each says yes.
func (l *lab) answered(want ...uint64) {
	l.t.Helper()
	got := []uint64{}
	for _, a := range l.nodes["a"].answers {
		got = append(got, a.ID)
		if a.Err != nil || len(a.Overwritten) > 0 || a.Unnamed > 0 {
			l.t.Errorf("got the answer %+v, want yes", a)
		}
	}
	if slices.Sort(got); !slices.Equal(got, want) {
		l.t.Errorf("the waits %v have an answer, want %v", got, want)
	}
}

func TestTheReceiptsOfItsRowsProveAWaitAndNothingElse(t *testing.T) {
	l := behindAnImport(t, "a", "b", "c")
	before := l.state("a").HeldThrough
	l.press(1, at(value(1)), 1, 2)
	l.press(2, at(value(1)), 3)
	l.extras("b", "c")
	l.answered(1)
	l.want(2, 1, "b", "c")
	l.extras("b", "c")
	l.answered(1, 2)
	if l.tick(2_000); l.state("a").HeldThrough != before {
		t.Errorf("the peers have the edits through %d, want %d as before", l.state("a").HeldThrough, before)
	}
}

func TestAProofEndsWithTheDiskOfThePeer(t *testing.T) {
	l := behindAnImport(t, "a", "b", "c")
	l.press(1, at(value(1)), 1)
	forC := slices.Clone(l.sent)
	l.extras("b")
	l.nodes["b"].disk = newDisk(t)
	l.must(l.nodes["b"].disk.Migrate(len(simulate.Schemas) - 1))
	l.cut("a", "b")
	l.start("b")
	l.sent = nil
	l.join("b", "a")
	l.sent = slices.DeleteFunc(l.sent, func(m sent) bool { _, hello := m.Body.(replica.Hello); return !hello })
	l.deliverOne()
	l.deliverOne()
	l.sent = forC
	l.extras("c")
	l.answered()
	l.join("a", "b")
	l.deliver()
	l.answered(1)
	l.want(1, 1, "b", "c")
}

func TestARefusedRowProvesNothingForItsWaitAlone(t *testing.T) {
	l := behindAnImport(t, "a", "b")
	l.nodes["b"].disk = newDisk(t)
	l.must(l.nodes["b"].disk.Migrate(0))
	l.start("b")
	l.join("a", "b")
	l.deliver()
	l.press(1, at(value(1)), 1)
	l.press(2, []replica.Column{{Name: "rating", Value: value(5)}}, 2)
	l.press(3, at(value(1)), 3)
	l.extras("b")
	l.extras("b")
	l.answered(1, 3)
}

func TestARowThatWasReplacedBeforeItsPush(t *testing.T) {
	for name, tt := range map[string]struct {
		node string // that replaces it
		want []uint64
	}{
		"by a later edit of this node":          {"a", []uint64{1, 2}},
		"by an edit that never saw the program": {"c", []uint64{1}},
	} {
		t.Run(name, func(t *testing.T) {
			l := behindAnImport(t, "a", "b", "c")
			l.press(1, at(value(1)), 1)
			l.press(2, at(value(1)), 2)
			under := l.sent
			l.sent = nil
			l.now += 10
			l.write(tt.node, 2, value(9))
			l.wake(tt.node)
			l.sent = slices.DeleteFunc(l.sent, func(m sent) bool { return m.to != "a" })
			if len(l.sent) > 0 {
				l.deliverOne()
			}
			l.want(2, 9, "a")
			l.sent = under
			l.extras("b", "c")
			l.extras("b", "c")
			l.answered(tt.want...)
		})
	}
}

func TestAWaitThatNoPushCanProveWaitsForTheStream(t *testing.T) {
	for name, rows := range map[string]struct{ count, size int }{
		"too many rows":  {300, 10},
		"too many bytes": {5, 60_000},
	} {
		t.Run(name, func(t *testing.T) {
			l := behindAnImport(t, "a", "b")
			keys := []int64{}
			for id := range rows.count {
				keys = append(keys, int64(id))
			}
			l.press(1, at(blob(rows.size)), keys...)
			l.press(2, at(value(1)), 1000)
			l.extras("b")
			l.answered(2)
			l.tick(70_000)
			l.join("a", "b")
			l.deliver()
			l.answered(1, 2)
		})
	}
}

func TestANewLinkBringsTheWaitedRowsAgain(t *testing.T) {
	l := behindAnImport(t, "a", "b")
	l.press(1, at(value(1)), 1)
	l.cut("a", "b")
	l.sent = nil
	l.join("a", "b")
	l.extras("b")
	l.answered(1)
}

// A run of a version names numbers of its own row only, and the ones between them can be
// edits of other rows. So a number without its key proves nothing.
func TestARunSaysNothingAboutTheEditOfAnotherRow(t *testing.T) {
	for name, tt := range map[string]struct{ program, other []int64 }{
		"another program wrote a row again": {[]int64{2, 1}, []int64{2}},
		"the program wrote a row twice":     {[]int64{2, 1, 2}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := behindAnImport(t, "a", "b")
			l.write("a", 1, value(1))
			from := l.state("a").Seq
			for i, id := range tt.program {
				l.write("a", id, value(int64(5+i)))
			}
			through := l.state("a")
			for _, id := range tt.other {
				l.write("a", id, value(9))
			}
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, through.Site, from, through.Seq))
			l.extras("b")
			l.answered()
			l.tick(70_000)
			l.join("a", "b")
			l.deliver()
			l.answered(1)
		})
	}
}

// The link stays, and the peer answers what a sends after the push that was lost. Without a
// look at the order, a would wait for that receipt as long as the import goes on.
func TestALostExtraPushGoesAgain(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b")
	l.write("a", imported, blob(60_000))
	l.wake("a")
	l.press(1, at(value(1)), 1)
	l.sent = slices.DeleteFunc(l.sent, func(m sent) bool {
		p, ok := m.Body.(replica.Push)
		return ok && slices.ContainsFunc(p.Rows, func(r replica.Row) bool { return r.Key.Values[0].Integer == 1 })
	})
	l.answered()
	l.write("a", imported+1, blob(60_000))
	l.wake("a")
	l.deliver()
	l.answered(1)
}
