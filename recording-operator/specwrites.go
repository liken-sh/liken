package main

// The keys that write fields of the Recorder's clock and of a Sequencer. A new
// value is on the screen at once, and until the watch shows what became of it.
// Each value is absolute, so a write that arrives twice changes nothing the second
// time, and of two values only the last one is sent.
//
// The requests run beside the loop of control, at most one for each object, so a
// slow API server never holds up the space bar.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// watchPatience is how long a written value stays on the screen when the watch
// doesn't show it.
const watchPatience = 5 * time.Second

// specWrites has the writes of each object by its path. Only the loop of control
// uses it.
type specWrites map[string]*specWrite

type specWrite struct {
	uid string
	// section is the field of the spec that the fields are in, or empty for the
	// spec itself.
	section string

	// waiting has the fields that no request has yet, and due is when they go out.
	waiting map[string]any
	due     time.Time
	// sent has the fields of the last request. written is the generation that the
	// API server answered, and until ends the wait for the watch.
	sent map[string]any
	// asked has only the fields that this request changes.
	asked   map[string]any
	sending bool
	written int64
	until   time.Time
}

// specAnswer is the result of one request. It is an error when nothing was
// written, as far as anybody knows.
type specAnswer struct {
	path       string
	generation int64
	err        error
}

// add takes new values for an object. They replace the ones that wait.
func (w specWrites) add(path, uid, section string, fields map[string]any, due time.Time) {
	held := w[path]
	if held == nil || held.uid != uid {
		held = &specWrite{uid: uid, section: section}
		w[path] = held
	}
	next := map[string]any{}
	maps.Copy(next, held.waiting)
	maps.Copy(next, fields)
	held.waiting, held.due = next, due
}

// withKeys returns the values of an object with what the keys changed. spec is
// the section.
func withKeys[T any](w specWrites, path, uid string, spec T) T {
	held := w[path]
	if held == nil || held.uid != uid {
		return spec
	}
	body, _ := json.Marshal(spec)
	fields := map[string]any{}
	_ = json.Unmarshal(body, &fields)
	for _, changes := range []map[string]any{held.sent, held.waiting} {
		for name, value := range changes {
			fields[name] = value
			if value == nil {
				delete(fields, name)
			}
		}
	}
	body, _ = json.Marshal(fields)
	var next T
	if err := json.Unmarshal(body, &next); err != nil {
		return spec
	}
	return next
}

// seen drops what the watch shows by now, and what is about an object that is
// gone. generation is 0 for that one.
func (w specWrites) seen(path string, uid string, generation int64, now time.Time) {
	held := w[path]
	switch {
	case held == nil:
	case held.uid != uid:
		delete(w, path)
	case held.sending || held.sent == nil:
	case generation >= held.written || !now.Before(held.until):
		held.sent = nil
		if held.waiting == nil {
			delete(w, path)
		}
	}
}

// next returns when a write has to go out, and false when none waits for a time.
func (w specWrites) next(now time.Time) (time.Duration, bool) {
	least, waits := time.Duration(0), false
	for _, held := range w {
		if held.waiting == nil || held.sending {
			continue
		}
		if left := max(held.due.Sub(now), time.Millisecond); !waits || left < least {
			least, waits = left, true
		}
	}
	return least, waits
}

// sendSpecs sends what is due.
func (c *control) sendSpecs(ctx context.Context, now time.Time) {
	for path, held := range c.specs {
		if held.sending || held.waiting == nil || now.Before(held.due) {
			continue
		}
		fields := map[string]any{}
		maps.Copy(fields, held.sent)
		maps.Copy(fields, held.waiting)
		uid, section, changes := held.uid, held.section, held.waiting
		held.sent, held.asked, held.waiting, held.sending, held.written = fields, changes, nil, true, 0
		c.requests.Go(func() {
			select {
			case c.specAnswers <- c.presser.changeSpec(ctx, path, uid, section, changes):
			case <-ctx.Done():
			}
		})
	}
}

// receiveSpec takes the result of a request. After a failure, what the keys
// changed since then is dropped too, because somebody chose it for a state that
// isn't there.
func (c *control) receiveSpec(result specAnswer) {
	now := time.Now()
	held := c.specs[result.path]
	if held == nil {
		return
	}
	if result.err != nil {
		delete(c.specs, result.path)
		if result.path != recording.RecorderPath(c.namespace, c.recorder) {
			c.pages.complain(c.facts(now), complain(result.err))
			return
		}
		lost := maps.Clone(held.asked)
		maps.Copy(lost, held.waiting)
		c.pages.clockUnwritten(c.facts(now), complain(result.err), lost)
		return
	}
	if result.path == recording.RecorderPath(c.namespace, c.recorder) {
		c.pages.clockWritten()
	}
	held.sending, held.written, held.until = false, result.generation, now.Add(watchPatience)
}

// changeSpec writes the fields. The UID makes the API server refuse the patch when
// another object has the name by now. The log doesn't say what somebody chose,
// because no key is logged.
func (p presser) changeSpec(ctx context.Context, path, uid, section string, fields map[string]any) specAnswer {
	ctx, cancel := context.WithTimeout(ctx, pressTimeout)
	defer cancel()
	spec := fields
	if section != "" {
		spec = map[string]any{section: fields}
	}
	body, _ := json.Marshal(map[string]any{"metadata": map[string]any{"uid": uid}, "spec": spec})
	var written struct {
		Metadata recording.Metadata `json:"metadata"`
	}
	err := p.client.WithContext(ctx).Request(http.MethodPatch, path+"?fieldManager="+partsFieldManager, "application/merge-patch+json", body, &written)
	if err != nil {
		p.log(fmt.Sprintf("changing the clock or a Sequencer: %s", apiMessage(err)))
	}
	return specAnswer{path: path, generation: written.Metadata.Generation, err: err}
}
