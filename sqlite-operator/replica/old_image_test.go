package replica_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// TestAnEditOnAnOldImageIsNamedWhenItLoses writes on an image that nobody
// noticed yet, with a clock that went back. The peers have another edit with
// the same number, and a later one, which wins.
func TestAnEditOnAnOldImageIsNamedWhenItLoses(t *testing.T) {
	for name, noticed := range map[string]bool{"nobody notices": false, "the agent notices after the edit": true} {
		for _, confirmed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, confirmed %t", name, confirmed), func(t *testing.T) {
				l := newLab(t, "a", "b", "c")
				l.write("a", 1, value(1))
				l.wake("a")
				l.connectAll()
				l.deliver()
				image, err := l.nodes["a"].disk.Image()
				l.must(err)
				l.now += 1000
				l.write("a", 1, value(2))
				l.write("a", 1, value(3))
				l.wake("a")
				l.deliver()

				l.must(l.nodes["a"].disk.Restore(image))
				l.now -= 500
				l.write("a", 1, value(4))
				if noticed {
					l.boot("a")
				} else {
					l.start("a")
				}
				if confirmed {
					l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
					l.take("b")(l.nodes["b"].copy.Connected(l.now, "a"))
					l.deliver()
				}
				l.connectAll()
				l.deliver()

				l.want(1, 3, "a", "b", "c")
				for _, name := range l.names {
					if n := l.lostRecords(name); n != 1 {
						t.Errorf("%s has %d lost records, want 1", name, n)
					}
				}
			})
		}
	}
}

// The peer confirms the edit on the old image, and its own row comes after that.
func TestAConfirmedEditOnAnOldImageIsNamedWhenItLoses(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.connectAll()
	l.deliver()
	image, err := l.nodes["a"].disk.Image()
	l.must(err)
	l.now += 1000
	l.write("a", 1, value(2))
	l.write("a", 1, value(3))
	l.wake("a")
	l.deliver()

	l.must(l.nodes["a"].disk.Restore(image))
	l.now -= 500
	l.write("a", 1, value(4))
	l.boot("a")
	for _, held := range []int64{0, 9} {
		// What a confirmation by b and the next seal write.
		l.must(l.nodes["a"].store.Update(func(tx replica.Tx) error {
			st, err := tx.State()
			st.HeldThrough = min(held, st.Seq)
			return errors.Join(err, tx.SetState(st))
		}))
	}
	l.start("a")
	l.connectAll()
	l.deliver()
	l.want(1, 3, "a", "b", "c")
	if n := l.lostRecords("a"); n != 1 {
		t.Errorf("a has %d lost records, want 1", n)
	}
}
