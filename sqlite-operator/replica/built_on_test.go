package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// builtOn makes a chain of edits of one row, each by the next one of the writers and
// on top of the one before. A clock that is ahead gives c the edit that wins, and it
// saw the first edits of the chain only.
func builtOn(t *testing.T, seen int, writers ...string) *lab {
	l := newLab(t, "a", "b", "c")
	write := func(name string, v int64) {
		l.now += 10
		if changed, err := l.nodes[name].disk.Edit(l.now, play(1), false, []replica.Column{{Name: "position", Value: value(v)}}); err != nil || !changed {
			t.Fatalf("writing the row: %v, %v", changed, err)
		}
		l.wake(name)
		l.deliver()
	}
	for i, name := range writers {
		if i == seen {
			l.cut("c", "a", "b")
		}
		write(name, int64(100+i))
	}
	l.now += 10
	write("c", 7)
	return l
}

func (l *lab) lostToC() {
	l.join("c", "a", "b")
	l.deliver()
	l.want(1, 7, "a", "b", "c")
}

// ask is the answer to a program on a that waits for an edit of a and asks now.
func (l *lab) ask(from, through int64) replica.Answer {
	l.t.Helper()
	out, err := l.nodes["a"].copy.Wait(l.now, 1, l.state("a").Site, from, through)
	l.take("a")(out, err)
	l.deliver()
	answers := l.nodes["a"].answers
	if len(answers) != 1 || answers[0].Err != nil {
		l.t.Fatalf("got the answers %+v, want one", answers)
	}
	return answers[0]
}

// The value of the first program is gone with the edit on top of it, whoever made
// that one, and whether the copy started again since.
func TestAnEditIsNamedWhenTheOneOnTopOfItLost(t *testing.T) {
	for _, test := range []struct {
		name    string
		writers []string
	}{
		{"by the same node", []string{"a", "a"}},
		{"by another node", []string{"a", "b"}},
		{"by both", []string{"a", "b", "a", "b"}},
		{"by so many that the first is forgotten", []string{"a", "b", "c", "b", "c", "b", "c", "b", "c", "b"}},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(test.name, func(t *testing.T) {
				l := newChain(t, test.writers)
				l.lostToC()
				if restart {
					l.start("a")
					l.connectAll()
					l.deliver()
				}
				if got := l.ask(0, 1); len(got.Overwritten) != 1 {
					t.Errorf("restarted %v: the answer is %+v, want one that names the row", restart, got)
				}
			})
		}
	}
}

// newChain ends with an edit that saw none of the last one.
func newChain(t *testing.T, writers []string) *lab {
	if len(writers) > 4 {
		return builtOn(t, len(writers)-1, writers...)
	}
	return builtOn(t, 0, writers...)
}

// The winner saw the edit of a and not the one of b, so what a wrote is not gone.
func TestAnEditThatTheWinnerSawIsNotNamed(t *testing.T) {
	l := builtOn(t, 1, "a", "b")
	l.lostToC()
	if got := l.ask(0, 1); len(got.Overwritten) != 0 || got.Unnamed != 0 {
		t.Errorf("the answer is %+v, want nothing overwritten", got)
	}
}

// Nobody can read the record any more, so the program reads every row again.
func TestAnEditUnderADamagedRecordIsCounted(t *testing.T) {
	l := builtOn(t, 0, "a", "b")
	l.lostToC()
	l.now += 60_000
	for _, name := range l.names {
		if flipped, err := l.nodes[name].disk.FlipLost(0, 3); err != nil || !flipped {
			t.Fatalf("damaging the record: %v, %v", flipped, err)
		}
		l.start(name)
	}
	l.connectAll()
	l.deliver()
	if got := l.ask(0, 1); got.Unnamed == 0 {
		t.Errorf("the answer is %+v, want a count of what has no name", got)
	}
}

// A program that wrote nothing has nothing to read again.
func TestAWaitForNothingIsNotNamed(t *testing.T) {
	l := builtOn(t, 0, "a", "a")
	l.lostToC()
	if got := l.ask(1, 1); len(got.Overwritten) != 0 {
		t.Errorf("the answer is %+v, want nothing overwritten", got)
	}
}
