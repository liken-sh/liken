package main

// The letters that take a part of a song out and bring it back. A letter
// changes playAlong.without of the Recorder, and everything else follows from
// there: the splitter gets the new list, and the screen shows it. So a letter
// and kubectl do the same.
//
// The space bar comes first. A letter goes to the loop of control through a
// channel of its own, and is dropped when that is full, so no letter can hold
// up the reader of the keyboard. The requests run beside the loop.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// partsFieldManager owns playAlong.without after a key changed it. It is
	// not the manager of the manifest that a person applied, so an apply of a
	// manifest without the field leaves the choice alone.
	partsFieldManager = "recording-operator-keys"

	// letterRoom is how many letters can wait for the loop. The loop never
	// waits for anything, so it takes one within milliseconds.
	letterRoom = 16
)

// keyCodes has the code of each letter's key. A code is a place on the
// keyboard and not a letter: a keyboard with another layout sends the code that
// a US keyboard has at that place.
var keyCodes = map[string]uint16{
	"q": 16, "w": 17, "e": 18, "r": 19, "t": 20, "y": 21, "u": 22, "i": 23, "o": 24, "p": 25,
	"a": 30, "s": 31, "d": 32, "f": 33, "g": 34, "h": 35, "j": 36, "k": 37, "l": 38,
	"z": 44, "x": 45, "c": 46, "v": 47, "b": 48, "n": 49, "m": 50,
}

// letters are the keys, beside the space bar, that control reads now, and what
// they do. The loop sets them, and the reader of the keyboard uses them.
type letters struct {
	allowed atomic.Pointer[[]uint16]
	// changed wakes the reader, which tells the kernel.
	changed chan struct{}
	pressed chan uint16
}

func newLetters() *letters {
	l := &letters{changed: make(chan struct{}, 1), pressed: make(chan uint16, letterRoom)}
	l.allowed.Store(new([]uint16))
	return l
}

// codes returns the keys in order, without the space bar.
func (l *letters) codes() []uint16 { return *l.allowed.Load() }

// allow sets the keys. It returns at once.
func (l *letters) allow(codes []uint16) {
	slices.Sort(codes)
	if slices.Equal(codes, l.codes()) {
		return
	}
	l.allowed.Store(&codes)
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// press hands a key to the loop, unless it isn't one of the letters. It returns
// at once.
func (l *letters) press(code uint16) {
	if !slices.Contains(l.codes(), code) {
		return
	}
	select {
	case l.pressed <- code:
	default:
	}
}

// partChoice is the parts that are out in one version of a Recorder.
type partChoice struct {
	uid        string
	generation int64
	without    []string
}

func choiceOf(r *recording.Recorder) partChoice {
	choice := partChoice{uid: r.Metadata.UID, generation: r.Metadata.Generation}
	if r.Spec.PlayAlong != nil {
		choice.without = r.Spec.PlayAlong.Without
	}
	return choice
}

// flipped returns the parts that are out after a press for each of the names.
func (p partChoice) flipped(names []string) []string {
	out := append([]string{}, p.without...)
	for _, name := range names {
		if slices.Contains(out, name) {
			out = slices.DeleteFunc(out, func(held string) bool { return held == name })
		} else {
			out = append(out, name)
		}
	}
	return out
}

// partKeys has the presses that the watch doesn't show yet. Only the loop of
// control uses it.
type partKeys struct {
	// waiting has the part of each press that no request has yet. One request
	// runs at a time, so that they arrive in order.
	waiting []string
	sending bool
	// written is what the API server answered last. It is newer than the watch
	// for a moment.
	written partChoice
}

// partAnswer is the result of one request, and nil when it failed.
type partAnswer struct{ written *partChoice }

// pressLetter takes a part out or brings it back.
func (c *control) pressLetter(ctx context.Context, code uint16) {
	name := c.parts()[code]
	if name == "" || !c.reachable {
		// The screen shows no letters, or can be out of date.
		return
	}
	c.dark.lightUp()
	c.keysOfParts.waiting = append(c.keysOfParts.waiting, name)
	c.sendLetters(ctx)
}

// parts returns the part of each letter while there is one that can be taken
// out.
func (c *control) parts() map[uint16]string {
	names := map[uint16]string{}
	if c.backing == nil {
		return names
	}
	state, _, _ := c.backing.take()
	if state == nil {
		return names
	}
	for _, part := range state.Parts {
		if code, known := keyCodes[part.Key]; known && names[code] == "" {
			names[code] = part.Name
		}
	}
	return names
}

// sendLetters sends the presses that wait, unless a request runs.
func (c *control) sendLetters(ctx context.Context) {
	k := &c.keysOfParts
	if k.sending || len(k.waiting) == 0 {
		return
	}
	if c.seen.recorder == nil {
		k.waiting = nil
		return
	}
	base := choiceOf(c.seen.recorder)
	if k.written.uid == base.uid && k.written.generation > base.generation {
		base = k.written
	}
	wanted := base.flipped(k.waiting)
	k.sending, k.waiting = true, nil
	c.requests.Go(func() { c.partAnswers <- partAnswer{c.presser.leaveOut(ctx, base.uid, wanted)} })
}

// receiveLetters takes the result of a request, and sends what waited for it.
func (c *control) receiveLetters(ctx context.Context, result partAnswer) {
	c.keysOfParts.sending = false
	if result.written == nil {
		// The presses after it were made for a list that isn't there. A press
		// acts now or not at all.
		c.keysOfParts.waiting = nil
		return
	}
	c.keysOfParts.written = *result.written
	c.sendLetters(ctx)
}

// leaveOut writes the parts that are out. The UID makes the API server refuse
// the patch when another Recorder has the name by now. The log doesn't say
// which part it was, because no key is logged.
func (p presser) leaveOut(ctx context.Context, uid string, without []string) *partChoice {
	ctx, cancel := context.WithTimeout(ctx, pressTimeout)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{"uid": uid},
		"spec":     map[string]any{"playAlong": map[string]any{"without": without}},
	})
	var written recording.Recorder
	path := recording.RecorderPath(p.namespace, p.recorder) + "?fieldManager=" + partsFieldManager
	if err := p.client.WithContext(ctx).Request(http.MethodPatch, path, "application/merge-patch+json", body, &written); err != nil {
		p.log(fmt.Sprintf("changing the parts of the song that are out: %s", apiMessage(err)))
		return nil
	}
	choice := choiceOf(&written)
	return &choice
}
