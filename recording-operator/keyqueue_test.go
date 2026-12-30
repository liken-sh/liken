package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
)

func TestWhichPressesTheKeyboardSends(t *testing.T) {
	t.Parallel()
	press := func(code uint16) []byte { return keyRecord(keyEvent, code, keyPressed) }
	hold := func(code uint16) []byte { return keyRecord(keyEvent, code, keyRepeated) }
	letGo := func(code uint16) []byte { return keyRecord(keyEvent, code, keyReleased) }
	const right, f = 106, 33
	cases := []struct {
		name    string
		records [][]byte
		want    []keyPress
	}{
		{"a key", [][]byte{press(f), letGo(f)}, []keyPress{{code: f}}},
		{"an arrow that somebody holds", [][]byte{press(right), hold(right), hold(right)}, []keyPress{{code: right}, {code: right, repeat: true}, {code: right, repeat: true}}},
		{"another key that somebody holds", [][]byte{press(f), hold(f), hold(f)}, []keyPress{{code: f}}},
		{"the space bar that somebody holds", [][]byte{press(spaceBar), hold(spaceBar)}, []keyPress{{code: spaceBar}}},
		{"shift alone", [][]byte{press(leftShift), letGo(leftShift)}, nil},
		{"a key with the left shift", [][]byte{press(leftShift), press(right), letGo(leftShift), press(right)}, []keyPress{{code: right, shift: true}, {code: right}}},
		{"a key with one shift of two", [][]byte{press(leftShift), press(rightShift), letGo(leftShift), press(right)}, []keyPress{{code: right, shift: true}}},
		{"a shift whose release is lost", [][]byte{press(leftShift), keyRecord(0, eventsDropped, 0), press(right)}, []keyPress{{code: right}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []keyPress
			if err := readKeys(bytes.NewReader(bytes.Join(c.records, nil)), func(k keyPress) { got = append(got, k) }); !errors.Is(err, io.EOF) {
				t.Errorf("the reader ended with %v, want the error of the node", err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got the presses %+v, want %+v", got, c.want)
			}
		})
	}
}

func all(q *keyQueue) []keyPress {
	var out []keyPress
	for {
		next, found := q.next()
		if !found {
			return out
		}
		out = append(out, next)
	}
}

func TestTheKeysStayInOrderWithThePageThatWasOpen(t *testing.T) {
	t.Parallel()
	q := newKeyQueue()
	q.want("main", []uint16{28})
	q.add(keyPress{code: 28})
	q.add(keyPress{code: spaceBar})
	q.want("songs", []uint16{108})
	q.add(keyPress{code: 108})
	q.add(keyPress{code: 28})
	want := []keyPress{{code: 28, page: "main"}, {code: spaceBar, page: "main"}, {code: 108, page: "songs"}}
	if got := all(q); !slices.Equal(got, want) {
		t.Errorf("got the keys %+v, want %+v", got, want)
	}
}

func TestTheSpaceBarAlwaysHasRoom(t *testing.T) {
	t.Parallel()
	q := newKeyQueue()
	q.want("main", []uint16{28})
	for range 3 * keyRoom {
		q.add(keyPress{code: 28})
	}
	q.add(keyPress{code: spaceBar})
	got := all(q)
	if len(got) != keyRoom+1 || got[keyRoom].code != spaceBar {
		t.Errorf("%d keys wait, want %d and the space bar", len(got), keyRoom)
	}
}

func TestTheQueueTellsTheReaderOnlyAboutOtherKeys(t *testing.T) {
	t.Parallel()
	q := newKeyQueue()
	q.want("main", []uint16{28, 12})
	<-q.changed
	q.want("songs", []uint16{12, 28})
	if len(q.changed) != 0 {
		t.Error("the reader wakes up for the same keys")
	}
}

func TestTheKeyboardFillsTheQueue(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake, q := &fakeKeyboard{}, newKeyQueue()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			keyboard{open: fake.open, keys: q, found: func(bool) {}, log: func(string) {}}.run(ctx)
		}()
		synctest.Wait()
		fake.typeLetter("f")
		q.want("song", []uint16{keyCodes["f"]})
		synctest.Wait()
		fake.typeLetter("f")
		fake.typeLetter("q")
		fake.tap()
		want := []keyPress{{code: keyCodes["f"], page: "song"}, {code: spaceBar, page: "song"}}
		if got := all(q); !slices.Equal(got, want) {
			t.Errorf("got the keys %+v, want %+v", got, want)
		}
		cancel()
		fake.setAbsent(true)
		<-done
	})
}

func TestAPartNeverTakesAKeyOfTheMainPage(t *testing.T) {
	t.Parallel()
	_, taken := codeOfPart("m")
	code, free := codeOfPart("b")
	if taken || !free || code != keyCodes["b"] {
		t.Errorf("m is free: %v, and b is %d, %v. Want only b, with its code", taken, code, free)
	}
}
