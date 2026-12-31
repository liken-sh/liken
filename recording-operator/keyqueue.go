package main

// The keys by their codes, and the queue between the reader of the keyboard and
// the loop of control.

import (
	"slices"
	"sync"
	"time"
)

const (
	spaceBar   = 57
	leftShift  = 42
	rightShift = 54
)

// keyCodes has the code of each letter's key. A code is a place on the
// keyboard and not a letter: a keyboard with another layout sends the code that
// a US keyboard has at that place.
var keyCodes = map[string]uint16{
	"q": 16, "w": 17, "e": 18, "r": 19, "t": 20, "y": 21, "u": 22, "i": 23, "o": 24, "p": 25,
	"a": 30, "s": 31, "d": 32, "f": 33, "g": 34, "h": 35, "j": 36, "k": 37, "l": 38,
	"z": 44, "x": 45, "c": 46, "v": 47, "b": 48, "n": 49, "m": 50,
}

// keyNames has the name of each key that a page can use. The digits 1 to 0 are
// one name, because they all do the same to another row.
var keyNames = map[uint16]string{
	1: "esc", 12: "-", 13: "=", 14: "backspace", 28: "enter", 53: "/", spaceBar: "space",
	102: "home", 103: "up", 105: "left", 106: "right", 108: "down", 111: "delete",
	2: "digit", 3: "digit", 4: "digit", 5: "digit", 6: "digit", 7: "digit", 8: "digit", 9: "digit", 10: "digit", 11: "digit",
	26: "[", 27: "]", 36: "j", 38: "l",
	19: "r", 20: "t", 23: "i", 31: "s", 33: "f", 34: "g", 37: "k", 45: "x", 46: "c", 48: "b", 49: "n", 50: "m",
}

// repeatingKeys has the keys of a page that go on while somebody holds them. In an
// open field, only backspace does. On every other page it is a key of a take, which
// has to stay one press.
var repeatingKeys = map[uint16]bool{12: true, 13: true, 103: true, 105: true, 106: true, 108: true}

// firstDigit is the code of the key 1. The other digits follow it, and 0 is the
// last.
const firstDigit = 2

// row returns the row that a digit stands for, from 0. With shift, the digits go
// on at the eleventh.
func (k keyPress) row() int {
	row := int(k.code) - firstDigit
	if k.shift {
		row += 10
	}
	return row
}

// keyRoom is how many keys can wait for the loop. The loop never waits for
// anything, so it takes one within milliseconds.
const keyRoom = 16

// keyQueue has the keys in the order of the presses. The reader of the keyboard
// never waits for it. A key is dropped when it is full, and the space bar never
// is, because a session depends on it.
type keyQueue struct {
	// changed wakes the reader, which tells the kernel, and ready wakes the
	// loop.
	changed, ready chan struct{}

	mu   sync.Mutex
	page string
	// before has the pages of the last second, each with the time until it was open.
	before  []pageUntil
	wanted  []uint16
	waiting []keyPress
}

type pageUntil struct {
	page  string
	until time.Time
}

func newKeyQueue() *keyQueue {
	return &keyQueue{changed: make(chan struct{}, 1), ready: make(chan struct{}, 1), page: pageMain}
}

// want says which page is open, and which keys do something on it.
func (q *keyQueue) want(page string, codes []uint16) {
	codes = slices.Sorted(slices.Values(codes))
	q.mu.Lock()
	same := slices.Equal(codes, q.wanted)
	if page != q.page {
		now := time.Now()
		q.before = slices.DeleteFunc(q.before, func(p pageUntil) bool { return now.Sub(p.until) > freshHit })
		q.before = append(q.before, pageUntil{q.page, now})
	}
	q.page, q.wanted = page, codes
	q.mu.Unlock()
	if !same {
		wakeUp(q.changed)
	}
}

// codes returns the keys that do something, in order.
func (q *keyQueue) codes() []uint16 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.wanted
}

// add takes a key from the keyboard. A kernel that refused the mask sends every
// key, and the ones that nobody wants end here. A pad takes longer than a key to get
// here, so the page can have changed since somebody hit it.
func (q *keyQueue) add(k keyPress) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if k.code != spaceBar && (len(q.waiting) >= keyRoom || !slices.Contains(q.wanted, k.code)) {
		return
	}
	k.page = q.page
	if k.pad {
		if at := slices.IndexFunc(q.before, func(p pageUntil) bool { return k.at.Before(p.until) }); at >= 0 {
			k.page = q.before[at].page
		}
	}
	q.waiting = append(q.waiting, k)
	wakeUp(q.ready)
}

// next returns the oldest key, and false when none waits. ready has another
// signal when more of them wait.
func (q *keyQueue) next() (keyPress, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) == 0 {
		return keyPress{}, false
	}
	first := q.waiting[0]
	q.waiting = q.waiting[1:]
	if len(q.waiting) > 0 {
		wakeUp(q.ready)
	}
	return first, true
}

func wakeUp(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}
