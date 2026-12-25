package replica_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// restart cuts the power of a node, damages a row, and starts the node again.
func (l *lab) restart(name string, damaged replica.Key, what simulate.Flipped, bit int) {
	l.t.Helper()
	n := l.nodes[name]
	for _, other := range l.names {
		if other != name {
			l.take(other)(l.nodes[other].copy.Disconnected(l.now, name))
		}
	}
	l.must(n.disk.PowerCut(0))
	if flipped, err := n.disk.Flip(damaged, what, bit); err != nil || !flipped {
		l.t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	n.locked = false
	l.boot(name)
}

func (l *lab) settle() {
	l.t.Helper()
	l.connectAll()
	l.scrub("a")
	for range 5 {
		l.deliver()
		l.tick(5_000)
	}
	l.deliver()
}

func (l *lab) wantNoAlert(kind replica.AlertKind) {
	l.t.Helper()
	for _, name := range l.names {
		if slices.Contains(l.nodes[name].alerts, kind) {
			l.t.Errorf("%s has the alerts %v", name, l.nodes[name].alerts)
		}
	}
}

// The power goes right after a row left the node, and the disk damages the row. The
// other nodes have the right contents, and these come back.
func TestDamageToARowThatJustLeftIsFound(t *testing.T) {
	edit := func(l *lab) { l.write("a", 1, value(2)) }
	remove := func(l *lab) {
		_, err := l.nodes["a"].disk.Edit(l.now, play(1), true, nil)
		l.must(err)
	}
	push := func(l *lab, write func(*lab)) {
		write(l)
		l.wake("a")
	}
	compared := func(l *lab, write func(*lab)) {
		l.cut("a", "b", "c")
		write(l)
		l.connectAll()
	}
	filled := func(l *lab, write func(*lab)) {
		l.cut("a", "b", "c")
		write(l)
		l.cut("c", "b")
		disk, err := simulate.NewMemory()
		l.must(err)
		l.must(disk.Migrate(len(simulate.Schemas) - 1))
		l.nodes["c"] = &node{disk: disk}
		l.start("c")
		l.join("a", "c")
	}
	for _, tt := range []struct {
		name  string
		leave func(*lab, func(*lab))
		write func(*lab)
		what  simulate.Flipped
		want  int64
	}{
		{"an edit in a push", push, edit, simulate.Contents, 2},
		{"a deletion in a push", push, remove, simulate.At, 0},
		{"an edit in a comparison", compared, edit, simulate.Contents, 2},
		{"a deletion in a comparison", compared, remove, simulate.At, 0},
		{"an edit in the first fill of a peer", filled, edit, simulate.Contents, 2},
	} {
		for _, locked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, lock held %v", tt.name, locked), func(t *testing.T) {
				l := newLab(t, "a", "b", "c")
				l.write("a", 1, value(1))
				l.wake("a")
				l.deliver()
				l.tick(5_000)
				l.deliver()
				l.nodes["a"].locked = locked
				tt.leave(l, tt.write)
				l.deliver()
				l.restart("a", play(1), tt.what, 0)
				l.settle()
				l.want(1, tt.want, "a", "b", "c")
				l.wantNoAlert(replica.AlertSameStamp)
			})
		}
	}
}

func TestDamageToARowWhoseMessageWasLostIsFound(t *testing.T) {
	for _, locked := range []bool{false, true} {
		t.Run(fmt.Sprintf("lock held %v", locked), func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.nodes["a"].locked = locked
			l.write("a", 1, value(2))
			l.wake("a")
			l.sent = nil
			l.restart("a", play(1), simulate.Contents, 0)
			l.scrub("a")
			if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertDoubtful}) {
				t.Errorf("got the alerts %v, want one %s", got, replica.AlertDoubtful)
			}
		})
	}
}

// checksums returns the entries for one edit on the list of an agent.
func (l *lab) checksums(name string) []replica.Unsealed {
	return slices.DeleteFunc(slices.Clone(l.nodes[name].unsealed), func(u replica.Unsealed) bool { return u.Sum == replica.Sum{} })
}

func TestAPowerCutWhileAProgramKeepsTheLockGivesNoAlert(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 2, value(3))
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.wake("a")
	l.deliver()
	if got := l.checksums("a"); len(got) != 2 {
		t.Fatalf("the agent has the list %v, want the two rows", got)
	}
	l.must(l.nodes["a"].disk.PowerCut(0))
	l.take("b")(l.nodes["b"].copy.Disconnected(l.now, "a"))
	l.nodes["a"].locked = false
	l.boot("a")
	l.settle()
	l.want(1, 2, "a", "b")
	if got := l.nodes["a"].alerts; len(got) > 0 {
		t.Errorf("got the alerts %v", got)
	}
	if got := l.checksums("a"); len(got) > 0 {
		t.Errorf("the agent still has the list %v", got)
	}
}

// The list is still needed until the checksums are on the disk, and no message
// makes the sync here.
func TestTheListStaysUntilTheChecksumsAreOnTheDisk(t *testing.T) {
	l := newLab(t, "a", "b")
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.wake("a")
	l.cut("a", "b")
	l.sent = nil
	l.nodes["a"].locked = false
	l.tick(2_000)
	if got := l.checksums("a"); len(got) > 0 {
		t.Fatalf("the agent still has the list %v", got)
	}
	l.restart("a", play(1), simulate.Contents, 0)
	l.scrub("a")
	if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertDoubtful}) {
		t.Errorf("got the alerts %v, want one %s", got, replica.AlertDoubtful)
	}
}

// One peer has the row already, and then it is damaged. The other peer is slower,
// and gets it later in the time in which a program keeps the lock.
func TestARowOnTheListIsCheckedBeforeItLeavesAgain(t *testing.T) {
	const rows = 40
	l := newLab(t, "a", "b", "c")
	l.nodes["a"].locked = true
	for i := range int64(rows) {
		l.write("a", i, blob(100_000))
	}
	l.wake("a")
	to := func(m sent) bool { return m.from == "c" || m.to == "c" }
	var slow []sent
	for len(l.sent) > 0 {
		if to(l.sent[0]) {
			slow = append(slow, l.sent[0])
			l.sent = l.sent[1:]
			continue
		}
		l.deliverOne()
	}
	if got := len(l.nodes["a"].unsealed); got != rows {
		t.Fatalf("the list has %d rows, want %d", got, rows)
	}
	if flipped, err := l.nodes["a"].disk.Flip(play(rows-1), simulate.Contents, 0); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.sent = slow
	l.deliver()
	l.nodes["a"].locked = false
	l.settle()
	l.wantNoAlert(replica.AlertSameStamp)
	if got := l.nodes["c"].copy.Doubtful(); len(got) > 0 {
		t.Errorf("c has the doubtful rows %v", got)
	}
}

func TestTheListSurvivesDamageToTheSite(t *testing.T) {
	l := newLab(t, "a", "b")
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.wake("a")
	l.deliver()
	l.must(l.nodes["a"].disk.FlipSite(3))
	l.restart("a", play(1), simulate.Contents, 0)
	l.settle()
	l.want(1, 2, "a", "b")
	l.wantNoAlert(replica.AlertSameStamp)
}

// A program at a low speed writes after the boot, and its edit gets a number that is on
// the list. That can only be when the file came back older than the list.
func TestAnEntryIsNotForAnEditOfALaterSite(t *testing.T) {
	l := newLab(t, "a", "b")
	image, err := l.nodes["a"].disk.Image()
	l.must(err)
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.wake("a")
	l.deliver()
	l.cut("a", "b")
	l.must(l.nodes["a"].disk.Restore(image))
	l.nodes["a"].locked = false
	l.boot("a")
	l.write("a", 2, value(3))
	l.settle()
	l.want(1, 2, "a", "b")
	l.want(2, 3, "a", "b")
	if got := l.nodes["a"].alerts; slices.Contains(got, replica.AlertDoubtful) {
		t.Errorf("got the alerts %v", got)
	}
}

// An older file came back, and nobody noticed. Then the next edit has the number and the
// site of the one on the list. That looks like damage, so the copy takes the edit for
// doubtful, and must tell somebody. An older edit of the row can win, with a record.
func TestAnEditWithANumberOnTheListIsTold(t *testing.T) {
	for _, tt := range []struct {
		name                string
		row, position, lost int64
	}{{"of another row", 2, 3, 0}, {"of the same row", 1, 2, 1}} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			image, err := l.nodes["a"].disk.Image()
			l.must(err)
			l.nodes["a"].locked = true
			l.write("a", 1, value(2))
			l.wake("a")
			l.cut("a", "b")
			l.must(l.nodes["a"].disk.Restore(image))
			l.nodes["a"].locked = false
			l.now++
			l.write("a", tt.row, value(3))
			l.start("a")
			l.scrub("a")
			l.connectAll()
			l.settle()
			l.want(tt.row, tt.position, "a", "b")
			if got := l.lostRecords("b"); got != int(tt.lost) {
				t.Errorf("got %d lost records, want %d", got, tt.lost)
			}
			if got := l.nodes["a"].alerts; !slices.Contains(got, replica.AlertDoubtful) {
				t.Errorf("got the alerts %v", got)
			}
		})
	}
}

func TestALostListIsTold(t *testing.T) {
	l := newLab(t, "a", "b")
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.write("a", 2, value(3))
	l.wake("a")
	l.cut("a", "b")
	l.sent = nil
	l.must(l.nodes["a"].disk.PowerCut(0))
	l.nodes["a"].locked, l.nodes["a"].unsealed, l.nodes["a"].listLost = false, nil, true
	l.boot("a")
	l.settle()
	if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertUnchecked}) {
		t.Errorf("got the alerts %v, want one %s", got, replica.AlertUnchecked)
	}
	l.want(1, 2, "a", "b")
	l.want(2, 3, "a", "b")
}

// The file comes back as it was before the seals, and nobody noticed. The list is empty
// by then, but it still says how far the seals were.
func TestARowThatLostItsChecksumIsTold(t *testing.T) {
	l := newLab(t, "a", "b")
	l.nodes["a"].locked = true
	l.write("a", 1, value(2))
	l.wake("a")
	image, err := l.nodes["a"].disk.Image()
	l.must(err)
	l.nodes["a"].locked = false
	l.settle()
	l.cut("a", "b")
	l.must(l.nodes["a"].disk.Restore(image))
	l.start("a")
	l.settle()
	l.wake("a")
	if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertUnchecked}) {
		t.Errorf("got the alerts %v, want one %s", got, replica.AlertUnchecked)
	}
	l.want(1, 2, "a", "b")
}

// The agent stops with an error after the rows have their checksums, and before anybody
// has the alert. The list is still damaged at the next start.
func TestALostListIsToldWithNoRow(t *testing.T) {
	l := newLab(t, "a", "b")
	l.cut("a", "b")
	l.nodes["a"].listLost = true
	l.start("a")
	l.wake("a")
	if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertUnchecked}) {
		t.Errorf("got the alerts %v, want one %s", got, replica.AlertUnchecked)
	}
}

// Past the limit, the push waits for the lock.
func TestTheListOfChecksumsHasALimit(t *testing.T) {
	for _, tt := range []struct{ rows, listed int }{{4096, 4096}, {4097, 0}} {
		t.Run(fmt.Sprint(tt.rows, " rows"), func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.nodes["a"].locked = true
			for i := range tt.rows {
				l.write("a", int64(i), value(int64(i)+1))
			}
			l.wake("a")
			if got := len(l.nodes["a"].unsealed); got != tt.listed {
				t.Errorf("the list has %d checksums, want %d", got, tt.listed)
			}
			l.deliver()
			l.want(int64(tt.rows)-1, int64(tt.rows), "a", "b", "c")
		})
	}
}

// older puts an image of a back and starts the node on it. The agent noticed that.
func (l *lab) older(image any) {
	l.t.Helper()
	n := l.nodes["a"]
	l.must(n.disk.Restore(image))
	n.unsealed, n.alerts = nil, nil
}

// A doubtful version loses to every whole one, also to an older one. So the rows of
// an older file must not become doubtful just because they have no checksum. This edit
// is in no other place, and nothing damaged it.
func TestAHealthyEditFromJustBeforeABackupStays(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(5_000)
	l.deliver()
	l.cut("a", "b", "c")
	l.write("a", 1, value(2))
	image, err := l.nodes["a"].disk.Image()
	l.must(err)
	l.older(image)
	l.boot("a")
	l.settle()
	l.want(1, 2, "a", "b", "c")
	if got := l.nodes["a"].alerts; len(got) > 0 {
		t.Errorf("got the alerts %v", got)
	}
}

// Damage in a backup from before the checksum, of a row that the newer file sent, can
// win. The loser is in a lost record then, and an alert says it.
func TestDamageFromJustBeforeABackupLeavesARecord(t *testing.T) {
	for bit := range 40 {
		t.Run(fmt.Sprint("bit ", bit), func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(2))
			image, err := l.nodes["a"].disk.Image()
			l.must(err)
			l.wake("a")
			l.deliver()
			l.older(image)
			l.restart("a", play(1), simulate.Contents, bit)
			l.settle()
			won := l.position("a", 1)
			l.want(1, won, "b", "c")
			for _, name := range l.names {
				if l.lostRecords(name) == 0 {
					t.Errorf("%s has no lost record, and shows %d", name, won)
				}
			}
			if got := l.nodes["b"].alerts; !slices.Contains(got, replica.AlertSameStamp) {
				t.Errorf("b has the alerts %v", got)
			}
		})
	}
}

func TestSealGivesEveryRowItsChecksum(t *testing.T) {
	l := newLab(t, "a", "b")
	seal := func() bool {
		out, whole, err := l.nodes["a"].copy.Seal(l.now)
		l.take("a")(out, err)
		return whole
	}
	l.write("a", 1, value(1))
	l.nodes["a"].locked = true
	if seal() {
		t.Error("every row has its checksum, and a program keeps the lock")
	}
	if got := l.nodes["a"].copy.Deadline(); got != l.now {
		t.Errorf("the next deadline is in %d ms, want now", got-l.now)
	}
	l.nodes["a"].locked = false
	if !seal() {
		t.Error("not every row has its checksum")
	}
	if st := l.state("a"); st.SealedThrough != st.Seq {
		t.Errorf("the state is %+v", st)
	}
}
