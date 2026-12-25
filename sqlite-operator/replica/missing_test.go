package replica_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

func (l *lab) takeAway(name string, id int64, what simulate.Lost) {
	l.t.Helper()
	if lost, err := l.nodes[name].disk.(simulate.Loser).Lose(play(id), what); err != nil || !lost {
		l.t.Fatalf("taking a part of the row %d away: %v, %v", id, lost, err)
	}
}

// cutOff has the value 1 everywhere. Then a is alone, and a program writes 2 there.
func cutOff(t *testing.T) *lab {
	l := newLab(t, "a", "b", "c")
	l.write("b", 1, value(1))
	l.write("b", 2, value(1))
	l.wake("b")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.cut("a", "b", "c")
	l.write("a", 1, value(2))
	l.wake("a")
	l.tick(2_000)
	return l
}

func TestAProgramHearsThatTheDiskLostAPartOfItsRow(t *testing.T) {
	for name, what := range map[string]simulate.Lost{"the row": simulate.LostRow, "its version": simulate.LostVersion} {
		for asks, open := range map[string]bool{"before": true, "after": false} {
			t.Run(name+", asked "+asks, func(t *testing.T) {
				l := cutOff(t)
				st := l.state("a")
				wait := func() { l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, st.Seq-1, st.Seq)) }
				if open {
					wait()
				}
				l.takeAway("a", 1, what)
				l.scrub("a")
				if !open {
					wait()
				}
				l.wantSiteChanged("a")
				if l.state("a").Whole {
					t.Error("the copy lost an edit and says that it is whole")
				}
				l.connectAll()
				l.deliver()
				l.want(1, 1, "a", "b", "c")
			})
		}
	}
}

// No row is left to say that something is gone. The number of the edit does.
func TestAnAnswerCountsAnEditThatLeftNoTrace(t *testing.T) {
	for name, gone := range map[string]int64{"no row": 0, "the row 1": 1, "the row 2": 2} {
		t.Run("the disk lost "+name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			from := l.state("a").Seq
			l.write("a", 1, value(2))
			l.write("a", 2, value(2))
			l.write("a", 1, value(3)) // the same transaction writes a row again
			st := l.state("a")
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, from, st.Seq))
			l.write("a", 1, value(4)) // and a later one too, so its run has every number
			if gone > 0 {
				l.takeAway("a", gone, simulate.LostBoth)
			}
			l.connectAll()
			l.deliver()
			answers := l.nodes["a"].answers
			if len(answers) != 1 || answers[0].Err != nil || (answers[0].Unnamed > 0) != (gone > 0) {
				t.Errorf("got the answers %+v", answers)
			}
		})
	}
}

// The edits of a program are in the history of a later version, or in a lost
// record, so nothing is missing.
func TestAnAnswerCountsNoEditThatALaterOneReplaced(t *testing.T) {
	for name, loses := range map[string]bool{"a later edit saw it": false, "a later edit did not": true} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			st := l.state("a")
			if !loses {
				l.connectAll()
				l.deliver()
			}
			l.now += 10
			l.write("b", 1, value(2))
			l.wake("b")
			l.connectAll()
			l.deliver()
			l.want(1, 2, "a", "b", "c")
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, 0, 1))
			answers := l.nodes["a"].answers
			if len(answers) != 1 || answers[0].Unnamed > 0 || (len(answers[0].Overwritten) == 1) != loses {
				t.Errorf("got the answers %+v", answers)
			}
		})
	}
}

// Each page of a pass that finds a row without a version ends Whole, also when the
// copy caught up after the first page. The pass has one new site.
func TestEachPageOfStraysEndsWhole(t *testing.T) {
	l := newLab(t, "a", "b")
	stray := func(id int64) {
		t.Helper()
		added, err := l.nodes["a"].disk.Stray(play(id), []replica.Column{{Name: "position", Value: value(1)}})
		if l.must(err); !added {
			t.Fatalf("the row %d is not new", id)
		}
	}
	stray(1)
	stray(6) // so the pass goes on after the first page
	until := func(doubtful int64) {
		t.Helper()
		for range 20 {
			if l.nodes["a"].copy.Doubtful()["plays"] < doubtful {
				out, _, err := l.nodes["a"].copy.Scrub(l.now, 1)
				l.take("a")(out, err)
			}
		}
		l.wantDoubtful(doubtful, "a")
	}
	until(1)
	site := l.state("a").Site
	l.take("a")(l.nodes["a"].copy.SetWhole(l.now))
	stray(5)
	until(2)
	if st := l.state("a"); st.Whole || st.Site != site {
		t.Errorf("got the state %+v, want the site %d and a copy that is not whole", st, site)
	}
}

// The disk damages only the version. The program finds its row as it wrote it and
// waits for everything, as the manual says. No answer may call the row durable
// while it is doubtful, or after the version of a peer took its place.
func TestAProgramThatWaitsAgainHearsOfADoubtfulRow(t *testing.T) {
	for name, replaced := range map[string]bool{"the row is doubtful": false, "a peer had an older one": true} {
		t.Run(name, func(t *testing.T) {
			l := cutOff(t)
			if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.At, 1); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.scrub("a")
			l.want(1, 2, "a")
			st := l.state("a")
			if replaced {
				l.connectAll()
				l.deliver()
				l.want(1, 1, "a", "b", "c")
			}
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, st.Seq, st.Seq))
			l.connectAll()
			l.deliver()
			answers := l.nodes["a"].answers
			if len(answers) != 1 || answers[0].Err != nil || answers[0].Replaced != replaced || (len(answers[0].Overwritten) == 0) != replaced {
				t.Errorf("got the answers %+v, want one that names the row or says that it was replaced", answers)
			}
		})
	}
}

// The program writes the same contents again, and that is an edit like any other.
func TestWritingADoubtfulRowAgainMakesItDurable(t *testing.T) {
	l := cutOff(t)
	l.nodes["a"].disk.Flip(play(1), simulate.At, 1)
	l.scrub("a")
	from := l.state("a").Seq
	l.write("a", 1, value(2))
	st := l.state("a")
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, from, st.Seq))
	l.connectAll()
	l.deliver()
	l.want(1, 2, "a", "b", "c")
	answers := l.nodes["a"].answers
	if len(answers) != 1 || answers[0].Err != nil || len(answers[0].Overwritten)+answers[0].Unnamed > 0 || answers[0].Replaced {
		t.Errorf("got the answers %+v, want one that names nothing", answers)
	}
}

// A bit flipped in the number of the leaf of a row, and then the disk lost the
// version with that number. Nothing on the disk says any more which leaf the
// fingerprints still count the row in, so the comparison that meets the leaf reads
// all of them again.
func TestAMisplacedRowThatLosesItsVersionLeavesItsOldLeaf(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.connectAll()
	l.compare("a", "b") // which gives the row its checksum
	l.deliver()
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Leaf, 3); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.start("a") // it counts the row in the wrong leaf
	l.takeAway("a", 1, simulate.LostVersion)
	l.connectAll()
	l.scrub("a")
	l.deliver()
	l.compare("a", "b")
	l.deliver()
	l.wantTheTreeOfTheRows("a", "b", "c")
	l.want(1, 1, "a", "b", "c")
}

// misplacedAtThePeer is a lab in which b has nothing yet, and a has a row of c with a bit
// flipped in the number of its leaf. The list of the right leaf does not have the row then,
// and only a can notice that.
func misplacedAtThePeer(t *testing.T) *lab {
	l := newLab(t, "a", "b", "c")
	l.cut("b", "a", "c")
	l.write("c", 1, value(1)) // so a does not push it
	l.wake("c")
	l.deliver()
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Leaf, 3); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.nodes["b"].compared = nil
	return l
}

func TestAPeerRepairsTheMisplacedRowThatItLeftOut(t *testing.T) {
	l := misplacedAtThePeer(t)
	l.join("b", "a")
	l.deliver()
	for range 3 {
		l.tick(10_000)
		l.compare("b", "a") // as the agent does after one that is not complete
		l.deliver()
	}
	var complete []bool
	for _, r := range l.nodes["b"].compared {
		complete = append(complete, r.Complete)
	}
	if want := []bool{false, true}; !slices.Equal(complete[:min(2, len(complete))], want) {
		t.Errorf("got comparisons with Complete %v, want %v first", complete, want)
	}
	l.want(1, 1, "a", "b", "c")
	l.must(l.nodes["a"].store.View(func(tx replica.Tx) error {
		row, _, err := tx.Row(play(1))
		if row.Leaf != play(1).Leaf() {
			t.Errorf("a has the row in leaf %d, want %d", row.Leaf, play(1).Leaf())
		}
		return err
	}))
	if got := l.nodes["a"].alerts; !slices.Equal(got, []replica.AlertKind{replica.AlertDamaged}) {
		t.Errorf("got the alerts %v, want one %s", got, replica.AlertDamaged)
	}
}

// The disk of the peer takes no writes, so it cannot repair the row. Its event fails, the
// answer never leaves, and the agent closes the copy. So nobody has a complete comparison
// with it, and nobody compares with it without end.
func TestAPeerThatCannotRepairItsRowGivesNoAnswer(t *testing.T) {
	l := misplacedAtThePeer(t)
	a, b := l.nodes["a"], l.nodes["b"]
	l.join("b", "a")
	a.refuses = errors.New("the disk takes no writes")
	var err error
	for err == nil && len(l.sent) > 0 {
		s := l.sent[0]
		l.sent = l.sent[1:]
		var out replica.Output
		if out, err = l.nodes[s.to].copy.Receive(l.now, s.from, s.Message); err == nil {
			l.take(s.to)(out, nil)
		}
	}
	if !errors.Is(err, a.refuses) {
		t.Fatalf("got the error %v, want the one of the disk", err)
	}
	if len(b.compared) > 0 {
		t.Errorf("got the comparisons %+v, want none", b.compared)
	}
	l.sent, a.refuses = nil, nil
	l.take("b")(b.copy.Disconnected(l.now, "a"))
	l.start("a")
	l.join("b", "a")
	l.deliver()
	if len(b.compared) == 0 || !b.compared[0].Complete {
		t.Errorf("got the comparisons %+v, want one that is complete first", b.compared)
	}
	l.want(1, 1, "a", "b")
}

// The disk loses the version of an unsent edit, and a peer sends an older row before
// a scrub sees that. The program asks after both, so only the new site tells it.
func TestAProgramHearsThatAPeerReplacedARowWithNoVersion(t *testing.T) {
	l := cutOff(t)
	st := l.state("a")
	l.takeAway("a", 1, simulate.LostVersion)
	l.connectAll()
	l.compare("b", "a")
	l.compare("a", "b")
	l.deliver()
	l.want(1, 1, "a", "b", "c")
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, st.Seq-1, st.Seq))
	l.wantSiteChanged("a")
}

// a is cut off with x=2, which nobody else has. The disk loses the row and its
// version. a connects, and the comparison sees that its fingerprints are not those
// of the disk. Then the program asks after its edit.
func TestAComparisonNoticesThatTheDiskLostARow(t *testing.T) {
	l := cutOff(t)
	l.take("a")(l.nodes["a"].copy.SetWhole(l.now))
	st := l.state("a")
	l.takeAway("a", 1, simulate.LostBoth)
	l.connectAll()
	l.deliver()
	l.want(1, 1, "a", "b", "c")
	if l.state("a").Whole {
		t.Error("the copy saw that it lost a row, and it still says that it is whole")
	}
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, st.Seq-1, st.Seq))
	l.deliver()
	for _, a := range l.nodes["a"].answers {
		if a.Err == nil && a.Unnamed == 0 && len(a.Overwritten) == 0 {
			t.Error("the program hears that its edit is durable, and nobody has it")
		}
	}
}

// onlyAtA is a lab in which b lacks the rows that a got from c, and nobody compares. While
// c is linked with a, no other node has to bring its rows to b.
func onlyAtA(t *testing.T, rows int64) *lab {
	l := newLab(t, "a", "b", "c")
	l.cut("b", "c")
	for i := range rows {
		l.write("c", i, value(i+1))
	}
	l.wake("c")
	l.deliver()
	l.tick(2_000) // so that a has their checksums
	l.deliver()
	l.nodes["a"].compared, l.nodes["b"].compared = nil, nil
	l.want(0, -1, "b")
	return l
}

// move flips one bit in the number of the leaf of each row on a.
func (l *lab) move(rows int64, bit int) {
	l.t.Helper()
	for i := range rows {
		if flipped, err := l.nodes["a"].disk.Flip(play(i), simulate.Leaf, bit); err != nil || !flipped {
			l.t.Fatalf("flipping a bit: %v, %v", flipped, err)
		}
	}
}

// Bits of the number of a leaf.
const (
	toALeafOfTheBranch = 3
	toAnotherBranch    = 15
)

// deliverUntil delivers messages up to the first one to a node that is what holds asks for.
func (l *lab) deliverUntil(to string, holds func(sent) bool) {
	l.t.Helper()
	for told := false; !told; {
		if len(l.sent) == 0 {
			l.t.Fatalf("%s did not get the message", to)
		}
		told = l.sent[0].to == to && holds(l.sent[0])
		l.deliverOne()
	}
}

// wantNoFalseEnd wants another node to have every row at the end of the first complete
// comparison.
func (l *lab) wantNoFalseEnd(name, peer string, rows int64) {
	l.t.Helper()
	n := l.nodes[name]
	for range 4 {
		if last := len(n.compared) - 1; last >= 0 && n.compared[last].Complete {
			for i := range rows {
				l.want(i, i+1, "b")
			}
			return
		}
		l.tick(1_000)
		l.compare(name, peer) // as the agent does after one that is not complete
		l.deliver()
	}
	l.t.Errorf("no comparison was complete: %+v", n.compared)
}

func TestAPeerListsALeafWithoutItsRow(t *testing.T) {
	l := onlyAtA(t, 1)
	l.move(1, toALeafOfTheBranch)
	l.compare("b", "a")
	l.deliver()
	l.wantNoFalseEnd("b", "a", 1)
}

// Its first answer has the fingerprints from before, and it finds the damage at the second.
// With two rows in other branches, it leaves the repair to the scrub.
func TestAPeerAtRestFindsThatItsRowsMoved(t *testing.T) {
	l := onlyAtA(t, 2)
	l.move(2, toAnotherBranch)
	l.nodes["a"].copy.Rest()
	l.compare("b", "a")
	// It then compares too, and that would bring the rows sooner.
	l.sent = l.deliverBut(func(s sent) bool { return s.from == "a" && is[replica.AskRoot](s) })
	l.wantNoFalseEnd("b", "a", 2)
}

// The rows are in more branches than one question of a comparison has.
func TestAPeerMovesItsRowsBackBetweenTwoAnswers(t *testing.T) {
	l := onlyAtA(t, 60)
	l.move(60, toAnotherBranch)
	l.start("a") // its tree has the rows where they are
	l.join("a", "c")
	l.join("b", "a")
	l.deliverUntil("b", is[replica.TellVersions])
	l.scrub("a")
	l.deliver()
	l.wantNoFalseEnd("b", "a", 60)
}

// Nobody asks for another comparison. Until one is complete, no push to the peer proves
// anything, and b never says that it can be away.
func TestACopyComparesAgainWhenItsPeerMovedRows(t *testing.T) {
	l := onlyAtA(t, 60)
	l.move(60, toAnotherBranch)
	l.start("a")
	l.join("a", "c")
	l.join("b", "a")
	l.deliverUntil("b", is[replica.TellVersions])
	l.scrub("a")
	l.nodes["b"].compared = nil
	l.deliver()
	l.join("b", "c")
	for i := range int64(15) {
		l.write("c", 100, value(i+1)) // else b compares because nobody writes
		l.wake("c")
		l.tick(1_000)
		l.deliver()
	}
	complete := func(c replica.Compared) bool { return c.Peer == "a" && c.Complete }
	if n := l.nodes["b"]; n.compared[0].Complete || !slices.ContainsFunc(n.compared, complete) {
		t.Errorf("got the comparisons %+v, want an incomplete one and then a complete one", n.compared)
	}
}

// The row moves inside its branch, so the fingerprint of the branch stays the same.
func TestAPeerRestsBetweenTwoAnswers(t *testing.T) {
	l := onlyAtA(t, 1)
	l.compare("b", "a")
	l.deliverUntil("b", is[replica.TellLeaves])
	l.move(1, toALeafOfTheBranch)
	l.nodes["a"].copy.Rest()
	l.deliver()
	l.wantNoFalseEnd("b", "a", 1)
}

// Its next edits need so many branches that it reads every checksum at once.
func TestAPeerRestsAndThenAProgramWritesManyRows(t *testing.T) {
	l := onlyAtA(t, 1)
	l.compare("b", "a")
	l.deliverUntil("b", is[replica.TellLeaves])
	l.move(1, toALeafOfTheBranch)
	l.nodes["a"].copy.Rest()
	for i := range int64(40) {
		l.write("a", 100+i, value(1))
	}
	l.wake("a")
	l.tick(2_000)
	l.deliver()
	l.wantNoFalseEnd("b", "a", 1)
}

func TestACopyRestsInItsComparison(t *testing.T) {
	l := onlyAtA(t, 1)
	l.compare("a", "b")
	l.deliverUntil("a", is[replica.TellLeaves])
	l.move(1, toALeafOfTheBranch)
	l.nodes["a"].copy.Rest()
	l.deliver()
	l.wantNoFalseEnd("a", "b", 1)
}

// The other node is slow, so the peer rests before each of its questions.
func TestAComparisonEndsWithAPeerThatRestsAgainAndAgain(t *testing.T) {
	l := onlyAtA(t, 60)
	l.compare("b", "a")
	for len(l.sent) > 0 {
		l.nodes["a"].copy.Rest()
		l.deliverOne()
	}
	if got := l.nodes["b"].compared; len(got) != 1 || !got[0].Complete {
		t.Errorf("got the comparisons %+v, want one that is complete", got)
	}
	l.wantNoFalseEnd("b", "a", 60)
}

// The time of a row is damaged at the peer, and no list has the row.
func TestAnImpossibleVersionOfThePeerIsMissing(t *testing.T) {
	l := onlyAtA(t, 1)
	if flipped, err := l.nodes["a"].disk.Flip(play(0), simulate.At, 62); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.compare("b", "a")
	l.deliver()
	b := l.nodes["b"]
	if len(b.compared) == 0 || b.compared[0].Complete {
		t.Errorf("b lacks a row, and got the comparisons %+v, want one that is not complete first", b.compared)
	}
}

// Two edits of one row did not know each other, and b has the later one. So it sends its
// own and does not ask for the other, and that push is slower than every answer.
func TestACompleteComparisonHasTheRecordOfTheEditThatLost(t *testing.T) {
	l := onlyAtA(t, 1)
	l.write("b", 0, value(100))
	l.compare("b", "a")
	slow := l.deliverBut(func(s sent) bool { return s.from == "b" && is[replica.Push](s) })
	b := l.nodes["b"]
	for len(b.compared) == 0 {
		if l.sent = append(l.sent, slow...); len(l.sent) == 0 {
			t.Fatal("the comparison did not end")
		}
		slow = nil
		l.deliverOne()
	}
	if got := l.lostRecords("b"); !b.compared[0].Complete || got != 1 {
		t.Errorf("got the comparison %+v and %d lost records, want a complete one and the record of c's edit", b.compared[0], got)
	}
}

// hiding is a store whose lists have a row that it does not give.
type hiding struct {
	replica.Store
	key replica.Key
}

type hidingTx struct {
	replica.Tx
	key replica.Key
}

func (s hiding) View(f func(replica.Tx) error) error {
	return s.Store.View(func(tx replica.Tx) error { return f(hidingTx{tx, s.key}) })
}

func (tx hidingTx) Row(key replica.Key) (replica.Change, bool, error) {
	if string(key.Append(nil)) == string(tx.key.Append(nil)) {
		return replica.Change{}, false, nil
	}
	return tx.Tx.Row(key)
}

func TestARowThatIsGoneBeforeItsPushIsMissing(t *testing.T) {
	l := onlyAtA(t, 1)
	a := l.nodes["a"]
	a.copy = l.openOn("a", hiding{a.store, play(0)})
	l.take("a")(a.copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "c", Durable: true}}))
	l.join("a", "b")
	l.deliver()
	if len(a.compared) == 0 || a.compared[0].Complete {
		t.Errorf("a did not send its row, and got the comparisons %+v, want one that is not complete first", a.compared)
	}
}
