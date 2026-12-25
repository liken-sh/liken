package replica_test

import (
	"errors"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func TestAWaitEndsWhenEnoughDurableCopiesHaveTheEdit(t *testing.T) {
	for name, tt := range map[string]struct {
		self  bool
		peers []replica.Peer
		want  int
	}{
		"the writer and one peer":             {true, []replica.Peer{{Name: "b", Durable: true}, {Name: "c"}}, 1},
		"the writer and a peer with no claim": {true, []replica.Peer{{Name: "b"}, {Name: "c"}}, 0},
		"two peers":                           {false, []replica.Peer{{Name: "b", Durable: true}, {Name: "c", Durable: true}}, 1},
		"one peer only":                       {false, []replica.Peer{{Name: "b", Durable: true}, {Name: "c"}}, 0},
		"one node that is listed twice":       {false, []replica.Peer{{Name: "b", Durable: true}, {Name: "b", Durable: true}}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			a := l.nodes["a"]
			var err error
			a.copy, err = replica.Open(a.store, 99, replica.Config{Copies: 2, Durable: tt.self, Registered: true, NewSite: l.newSite})
			l.must(err)
			l.take("a")(a.copy.SetPeers(l.now, tt.peers))
			for _, p := range tt.peers {
				l.take("a")(a.copy.Connected(l.now, p.Name))
			}
			l.write("a", 1, value(1))
			l.wait("a", 1, 0)
			l.deliver()
			if len(a.answers) != tt.want {
				t.Errorf("got the answers %+v, want %d", a.answers, tt.want)
			}
		})
	}
}

func TestAWaitThatCannotBeAnsweredIsRefused(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	st := l.state("a")
	for name, tt := range map[string]struct {
		site, from, through int64
		want                string
	}{
		"another site":            {5, 0, 1, "waiting for changes of the site 5: the copy has another site, 1001"},
		"a counter ahead":         {st.Site, 0, 2, "waiting for the changes 0 to 2: want two values of the change counter, the smaller one first and none over 1"},
		"the counters backwards":  {st.Site, 1, 0, "waiting for the changes 1 to 0: want two values of the change counter, the smaller one first and none over 1"},
		"a counter under nothing": {st.Site, -1, 0, "waiting for the changes -1 to 0: want two values of the change counter, the smaller one first and none over 1"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := l.nodes["a"].copy.Wait(l.now, 1, tt.site, tt.from, tt.through)
			l.must(err)
			if len(out.Answers) != 1 || out.Answers[0].Err == nil || out.Answers[0].Err.Error() != tt.want {
				t.Errorf("got %+v, want the error %q", out.Answers, tt.want)
			}
		})
	}
}

func TestANewSiteEndsTheWaits(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wait("a", 1, 0)
	l.take("a")(l.nodes["a"].copy.NewSite(l.now, 77))
	if got := l.nodes["a"].answers; len(got) != 1 || !errors.Is(got[0].Err, replica.ErrSiteChanged) {
		t.Errorf("got %+v, want %v", got, replica.ErrSiteChanged)
	}
}

func TestAnAnswerNamesTheRowThatLostToAnEditThatNeverSawIt(t *testing.T) {
	for name, ask := range map[string]func(*lab){
		"the program asks first":           func(l *lab) { l.wait("a", 1, 0); l.deliver() },
		"the program asks after the merge": func(l *lab) { l.wake("a"); l.deliver(); l.wait("a", 1, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			l.write("a", 2, value(1))
			l.now++
			l.write("b", 1, value(2))
			ask(l)
			got := l.nodes["a"].answers
			if len(got) != 1 || len(got[0].Overwritten) != 1 || !got[0].Overwritten[0].Values[0].Equal(value(1)) {
				t.Errorf("got the answers %+v, want one with row 1 as overwritten", got)
			}
		})
	}
}

func TestACanceledWaitGetsNoAnswer(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wait("a", 1, 0)
	l.nodes["a"].copy.Cancel(1)
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 0 {
		t.Errorf("got the answers %+v, want none", got)
	}
}

// Nobody else knows that a copy without an object is durable. Its object
// answers the wait at once, and the links stay.
func TestACopyCountsItselfWhenItsObjectComes(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.take("c")(l.nodes["c"].copy.Disconnected(l.now, "a"))
	l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "c"))
	l.take("a")(l.nodes["a"].copy.SetRegistered(l.now, false))
	l.write("a", 1, value(1))
	l.wait("a", 1, 0)
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 0 {
		t.Errorf("got the answers %+v, and only one copy that others know has the edit", got)
	}
	l.take("a")(l.nodes["a"].copy.SetRegistered(l.now, true))
	if got := l.nodes["a"].answers; len(got) != 1 || got[0].Err != nil {
		t.Errorf("got the answers %+v, want one", got)
	}
	if len(l.sent) != 0 {
		t.Errorf("the copy sent %d messages, and it lost no link", len(l.sent))
	}
}
