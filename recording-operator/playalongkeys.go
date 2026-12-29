package main

// The letters that take a part of a song out and bring it back. A letter
// changes playAlong.without of the Recorder, and everything else follows from
// there: the splitter gets the new list, and the screen shows it. So a letter
// and kubectl do the same.
//
// The space bar comes first. A letter is dropped when too many keys wait
// (keyqueue.go), and its requests run beside the loop.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// partsFieldManager owns playAlong.without after a key changed it. It is
	// not the manager of the manifest that a person applied, so an apply of a
	// manifest without the field leaves the choice alone.
	partsFieldManager = "recording-operator-keys"
)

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

// flipPart takes a part out or brings it back.
func (c *control) flipPart(ctx context.Context, name string) {
	if !c.reachable {
		// The screen can be out of date.
		return
	}
	c.keysOfParts.waiting = append(c.keysOfParts.waiting, name)
	c.sendLetters(ctx)
}

// parts returns the part of each letter while there is one that can be taken
// out. While people hear the phone itself, there is none.
func (c *control) parts() map[uint16]string {
	names := map[uint16]string{}
	if c.backing == nil {
		return names
	}
	state, _, _ := c.backing.take()
	if state == nil || state.State == backingDirect {
		return names
	}
	for _, part := range state.Parts {
		if code, known := codeOfPart(part.Key); known && names[code] == "" {
			names[code] = part.Name
		}
	}
	return names
}

// codeOfPart returns the key of a part, and false for a part that has none. The
// model chooses the letters, and a key of the main page keeps its meaning.
func codeOfPart(letter string) (uint16, bool) {
	code, known := keyCodes[letter]
	return code, known && !slices.Contains(mainKeys, keyNames[code])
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
