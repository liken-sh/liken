package replica_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// damagedUnsent is a copy with three edits of one row that nobody else has, and
// a program that waits for the first one. Then a bit of the row flips.
func damagedUnsent(t *testing.T, part simulate.Flipped, bit int) *lab {
	l := newLab(t, "a", "b")
	for _, link := range [][2]string{{"a", "b"}, {"b", "a"}} {
		l.take(link[0])(l.nodes[link[0]].copy.Disconnected(l.now, link[1]))
	}
	for v := range int64(3) {
		l.write("a", 1, value(v+1))
	}
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, l.state("a").Site, 0, 1))
	l.tick(1_000)
	if flipped, err := l.nodes["a"].disk.Flip(play(1), part, bit); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	return l
}

func (l *lab) wantTold(name string, id int64) {
	l.t.Helper()
	answers := l.nodes[name].answers
	if len(answers) != 1 || answers[0].Err != nil || len(answers[0].Overwritten) != 1 || answers[0].Overwritten[0].Values[0].Integer != id {
		l.t.Errorf("got the answers %+v, want one that names the row %d", answers, id)
	}
}

// Whatever part of the row is damaged, the program hears that its edit can be
// gone, also when it was not the last one in the row, and also when it asks an
// agent that started since.
func TestAProgramHearsOfADamagedRowThatNobodyHas(t *testing.T) {
	for name, part := range map[string]simulate.Flipped{
		"contents": simulate.Contents, "time": simulate.At, "site": simulate.Site, "number": simulate.N, "start": simulate.From,
	} {
		for _, bit := range []int{0, 1, 2, 40} {
			for _, restarted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, bit %d, restarted %v", name, bit, restarted), func(t *testing.T) {
					l := damagedUnsent(t, part, bit)
					site := l.state("a").Site
					l.scrub("a")
					if restarted {
						l.nodes["a"].answers = nil
						l.start("a")
						l.take("a")(l.nodes["a"].copy.Wait(l.now, 2, site, 0, 1))
					}
					l.connectAll()
					l.deliver()
					l.wantSiteChanged("a")
				})
			}
		}
	}
}

// A program writes on top of a damaged version. The first seal then finds a version
// that is not possible, in the transaction that also writes the state.
func TestDamageBeforeTheFirstSealTakesANewSite(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.tick(2_000)
	site := l.state("a").Site
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.From, 40); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.write("a", 1, value(2))
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "b")) // seals before it compares
	if !l.version("a", 1).Doubtful() {
		t.Fatalf("got the version %+v, want a doubtful one", l.version("a", 1))
	}
	l.start("a")
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, site, 0, 2))
	l.wantSiteChanged("a")
}

func (l *lab) wantSiteChanged(name string) {
	l.t.Helper()
	if answers := l.nodes[name].answers; len(answers) != 1 || !errors.Is(answers[0].Err, replica.ErrSiteChanged) {
		l.t.Errorf("got the answers %+v, want one with the error %v", answers, replica.ErrSiteChanged)
	}
}

// A new site for each of many damaged rows would end the waits of every program
// again and again.
func TestManyDamagedRowsTakeOneNewSite(t *testing.T) {
	const rows = 100
	l := newLab(t, "a", "b")
	for id := range int64(rows) {
		l.write("a", id, value(id+1))
	}
	l.tick(2_000)
	l.connectAll()
	l.deliver()
	sites := map[int64]bool{l.state("a").Site: true}
	for id := range int64(rows) {
		l.damage("a", id)
	}
	l.scrub("a")
	sites[l.state("a").Site] = true
	l.deliver()
	sites[l.state("a").Site] = true
	for id := range int64(rows) {
		l.want(id, id+1, "a", "b")
	}
	if len(sites) != 2 {
		t.Errorf("the copy had %d sites, want the first one and one more", len(sites))
	}
}

// A peer has the lost record of the true edit, and the copy of it here is
// damaged. A later edit of a program then hides the damage.
func TestAProgramHearsOfALossWhileItsRowIsDamaged(t *testing.T) {
	l := damagedUnsent(t, simulate.Contents, 0)
	lost := replica.Row{Key: play(1), Version: l.version("a", 1)}
	lost.Version.Columns = []replica.Column{{Name: "position", Value: value(3)}}
	push := replica.Push{Chunk: 1, Lost: []replica.LostRecord{{Row: lost, Day: l.now / 86_400_000, Reason: replica.LostToLaterEdit}}}
	l.nodes["a"].copy.Cancel(1)
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 2, l.state("a").Site, 0, 3))
	l.take("a")(l.nodes["a"].copy.Receive(l.now, "b", replica.Message{Session: 9, Body: push}))
	l.write("a", 1, value(4))
	l.connectAll()
	l.deliver()
	l.wantTold("a", 1)
}
