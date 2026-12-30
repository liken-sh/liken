package main

// The Recording of a song. The first take of an evening asks for it, and esc or
// an empty room ends it. The space bar of the live view has its own way
// (keypress.go), and no song is needed for that.

import (
	"context"
	"fmt"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// roomRetry is the wait before the next request after one that got no answer.
const roomRetry = time.Second

// roomWish is a startRecording that has no result yet.
type roomWish struct {
	startRecording
	sending bool
	next    time.Time
	// why is what is in the way.
	why string
}

// roomAnswer is what became of one request about a Recording.
type roomAnswer struct {
	// started is the name of the one that a song asked for, and stopped the UID
	// of the one that has to end.
	started, stopped string
	// complaint is why it failed, and later means that another request can work.
	complaint string
	later     bool
}

// startRoom sends the request of a take that waits, until its time is over. The
// last session can still have the interface for a moment, and a Recording that
// waits for it would start by itself when nobody expects it any more.
func (c *control) startRoom(ctx context.Context, f facts) {
	wish := c.roomWish
	switch {
	case wish == nil || wish.sending:
	case c.pages.unwanted == wish.Name:
		c.roomWish = nil
	case !f.now.Before(wish.Until):
		c.roomWish = nil
		c.pages.recordingFailed(f, wish.why)
	case c.reachable && f.room.shown != nil && !f.room.shown.Active():
		wish.why = "Take canceled: the last session is still finishing"
	case !f.now.Before(wish.next):
		wish.sending = true
		asked := wish.startRecording
		c.requests.Go(func() {
			answer := c.presser.recordFor(ctx, asked)
			select {
			case c.roomAnswers <- answer:
			case <-ctx.Done():
			}
		})
	}
}

// stopRoom ends a Recording beside the loop.
func (c *control) stopRoom(ctx context.Context, do stopRecording) {
	c.requests.Go(func() {
		ending := &recording.Recording{Metadata: recording.Metadata{Name: do.Name, UID: do.UID}}
		limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), pressTimeout)
		result := c.presser.disarm(c.presser.client.WithContext(limited), ending)
		cancel()
		select {
		case c.roomAnswers <- roomAnswer{stopped: do.UID, complaint: result.complaint}:
		case <-ctx.Done():
		}
	})
}

// hearRoom takes the answer of a request.
func (c *control) hearRoom(f facts, answer roomAnswer) {
	if answer.stopped != "" {
		if answer.complaint != "" {
			c.pages.stoppingFailed(f, answer.stopped, answer.complaint)
		}
		return
	}
	if c.roomWish == nil || c.roomWish.Name != answer.started {
		return
	}
	if answer.later {
		c.roomWish.sending, c.roomWish.next, c.roomWish.why = false, f.now.Add(roomRetry), answer.complaint
		return
	}
	c.roomWish = nil
	if answer.complaint != "" {
		c.pages.recordingFailed(f, answer.complaint)
	}
}

// recordFor creates the Recording of a song. As a press does, it reads the API
// server first. A session that somebody else started in the meantime would hold
// the interface, and this one would wait for it and start by itself.
func (p presser) recordFor(ctx context.Context, do startRecording) roomAnswer {
	result := roomAnswer{started: do.Name}
	until := time.Now().Add(pressTimeout)
	if do.Until.Before(until) {
		until = do.Until
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	client := p.client.WithContext(ctx)
	held, err := readObjects(client, p.namespace)
	if err != nil {
		p.log(fmt.Sprintf("reading the studio for a take of a song: %v", err))
		result.complaint, result.later = complain(err), true
		return result
	}
	now := see(p.namespace, p.recorder, held)
	switch {
	case now.shown != nil && now.shown.Metadata.Name == do.Name:
		// Only the answer of the last request got lost.
		return result
	case now.active() != nil:
		result.complaint = "Take canceled: something else is recording"
		return result
	case now.shown != nil:
		result.complaint, result.later = "Take canceled: the last session is still finishing", true
		return result
	case now.recorder == nil:
		result.complaint = "This screen's Recorder was deleted"
		return result
	case now.blocked != "":
		result.complaint = "Take canceled. " + now.blocked
		return result
	}
	wanted := now.recorder.NewRecording(do.Name)
	// A take follows the click of its song, and the clock doesn't run.
	wanted.Spec.Song, wanted.Spec.Clock = do.Song, nil
	created := p.send(client, wanted)
	result.complaint = created.complaint
	// The next request finds the Recording if only the answer got lost.
	result.later = created.complaint != "" && created.created != ""
	return result
}
