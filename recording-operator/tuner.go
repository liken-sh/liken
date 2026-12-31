package main

// The part of control's loop that is about the tuner. It knows which sound the
// tuner has to hear, follows the program that hears it (tunerfeed.go), and
// adds the pitch of each channel to a picture. A tuner that fails or is gone has
// no other effect on a picture than its own message.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// pitchContact is the age at which a pitch says nothing about now. The
	// tuner sends one every 50 ms.
	pitchContact = 300 * time.Millisecond

	// noteMargin is how far in cents a pitch goes beyond the middle between
	// two notes before the next one gets its name.
	noteMargin = 5.0

	// tunerPatience is how long the tuner says that it starts when the Studio
	// isn't ready, or the access or the tuner's pod isn't there. All of them take a
	// moment after somebody turned the mixer on.
	tunerPatience = 10 * time.Second

	// tunerStartPatience is the same when the mixer comes back. The tuner's pod ends
	// with the mixer, because it has a claim for its Sink. So a new one has to find
	// its node and start.
	tunerStartPatience = time.Minute

	messageNoTuner    = "Its pod doesn't answer"
	messageCantListen = "The tuner isn't working. "
)

// picturedTuner is absent for a Recorder without a tuner.
type picturedTuner struct {
	State string `json:"state"`
	// Reference is the pitch of A4 in hertz.
	Reference int    `json:"reference"`
	Message   string `json:"message,omitempty"`
}

// picturedPitch is the pitch of a channel. Note is the MIDI number of the
// nearest note, and Cents is how far the pitch is above it, from -50 to 50.
type picturedPitch struct {
	Note  int     `json:"note"`
	Cents float64 `json:"cents"`
	Hertz float64 `json:"hertz"`
}

// lookTuner starts and stops the connection to the tuner. The tuner hears the
// sound only while it is open.
func (c *control) lookTuner(ctx context.Context) {
	wish, from, why, keep := c.wishedSound()
	returns := why == "" && !c.unheardSince.IsZero()
	if why == "" {
		c.unheardSince = time.Time{}
	} else if c.unheardSince.IsZero() {
		c.unheardSince = time.Now()
	}
	c.unheardWhy = why
	if keep {
		wish = c.tuner.wish
	} else {
		c.tunedFrom = from
	}
	address := ""
	if len(wish.channels) > 0 && wish.source != "" {
		address = c.seen.recorder.Status.TunerAddress
		if c.tunerSince.IsZero() {
			c.tunerSince, c.tunerStarts = time.Now(), returns
		}
	} else {
		c.tunerSince = time.Time{}
	}
	if c.tuner != nil && (c.tuner.address != address || !c.tuner.wish.equal(wish)) {
		c.tuner.stop()
		c.tuner = nil
	}
	if c.tuner == nil && address != "" {
		c.tuner = startTuner(ctx, &c.live, c.transport, address, wish, c.tell)
	}
}

// wishedSound returns what the tuner has to hear now, or that it goes on as
// it is. from is what a person calls the interface, and why says what is missing
// when there is something to hear and no way to get it.
func (c *control) wishedSound() (wish tunerWish, from, why string, keep bool) {
	if c.seen.recorder == nil || c.seen.recorder.Spec.Tunes() == nil {
		return tunerWish{}, "", "", false
	}
	room := c.wired()
	if room == nil {
		return tunerWish{}, "", c.seen.blocked, false
	}
	channels, _, err := tunedChannels(room, c.seen.recorder)
	if err != nil {
		return tunerWish{}, "", sentence(err.Error()), false
	}
	if len(channels) == 0 {
		return tunerWish{}, "", "", false
	}
	source, err := room.ReadySource(channels[0].Source)
	if err != nil {
		// Without a reason, studio-operator hasn't read the last edit yet. And
		// a Studio also isn't ready when another interface of it is away.
		var fault *studio.NotReadyError
		unread := errors.As(err, &fault) && fault.Reason == ""
		if c.tuner != nil && (unread || c.tuner.take().state == tunerListening) {
			return tunerWish{}, "", "", true
		}
		return tunerWish{}, "", notReady(*room, err), false
	}
	from = "the audio interface"
	if slices.ContainsFunc(room.Spec.Sources, func(e studio.SourceEntry) bool { return e.Mixer == channels[0].Source }) {
		from = "the mixer"
	}
	return newTunerWish(source.Source, channels), from, "", false
}

// tunerless returns why no tuner answers. The operator knows it when the pod
// can't start.
func (c *control) tunerless() string {
	if ready, found := conditions.Find(c.seen.recorder.Status.Conditions, conditionTunerReady); found && ready.Status == conditions.False {
		return ready.Message
	}
	return messageNoTuner
}

// patience is how long a tuner that doesn't answer is one that starts. A fault that only a
// person can end shows as early as ever.
func (c *control) patience() time.Duration {
	ready, found := conditions.Find(c.seen.recorder.Status.Conditions, conditionTunerReady)
	passes := !found || ready.Status == conditions.True || slices.Contains([]string{
		reasonTunerStarting, reasonUnschedulable, reasonStudioNotReady, reasonPlaybackNotReady, reasonSourceNotReady,
	}, ready.Reason)
	if c.tunerStarts && passes {
		return tunerStartPatience
	}
	return tunerPatience
}

// drawTuner adds the state of the tuner and the pitches to a picture. Nobody
// knows what an unknown picture is about, so it has neither.
func (c *control) drawTuner(p *picture, now time.Time) {
	if c.seen.recorder == nil || c.seen.recorder.Spec.Tunes() == nil || p.State == stateUnknown {
		return
	}
	reference := c.seen.recorder.Spec.Tunes().Reference()
	p.Tuner = &picturedTuner{State: tunerStarting, Reference: reference}
	if c.tuner != nil {
		if at := c.tuner.take().answeredAt; at.After(c.tunerSince) {
			c.tunerSince, c.tunerStarts = at, false
		}
	}
	if !c.tunerSince.IsZero() && now.Sub(c.tunerSince) >= c.patience() {
		p.Tuner.State, p.Tuner.Message = tunerFailed, messageCantListen+c.tunerless()
		return
	}
	if c.tuner == nil {
		if from := c.wired(); from != nil {
			if channels, wrong, err := tunedChannels(from, c.seen.recorder); err == nil && len(channels) == 0 && wrong != nil {
				p.Tuner.State, p.Tuner.Message = tunerFailed, wrong.message
			}
		}
		if c.unheardWhy != "" && now.Sub(c.unheardSince) >= tunerPatience {
			p.Tuner.State, p.Tuner.Message = tunerFailed, messageCantListen+c.unheardWhy
		}
		return
	}
	heard := c.tuner.take()
	p.Tuner.State = heard.state
	if heard.state == tunerFailed {
		p.Tuner.Message = fmt.Sprintf("The tuner can't hear %s, because %s", c.tunedFrom, heard.message)
	}
	if now.Sub(heard.at) > pitchContact {
		heard.pitches = nil
	}
	noted := map[string]int{}
	for index, hertz := range heard.pitches {
		name := c.tuner.wish.channels[index].Name
		at := slices.IndexFunc(p.Tracks, func(t picturedTrack) bool { return t.Name == name })
		if hertz == 0 || at < 0 {
			continue
		}
		pitch := pitchOf(hertz, float64(reference), c.noted[name])
		p.Tracks[at].Pitch, noted[name] = &pitch, pitch.Note
	}
	c.noted = noted
}

// pitchesNow returns the notes of the tuner in hertz, by the channel.
func (c *control) pitchesNow(now time.Time) map[string]float64 {
	pitches := map[string]float64{}
	if c.tuner == nil {
		return pitches
	}
	heard := c.tuner.take()
	if now.Sub(heard.at) > pitchContact {
		return pitches
	}
	for index, hertz := range heard.pitches {
		if hertz > 0 {
			pitches[c.tuner.wish.channels[index].Name] = hertz
		}
	}
	return pitches
}

// pitchOf names a pitch. before is the last note of the channel, or zero.
func pitchOf(hertz, reference float64, before int) picturedPitch {
	exact := 69 + 12*math.Log2(hertz/reference)
	note := math.Round(exact)
	if before != 0 && math.Abs(exact-float64(before))*100 <= 50+noteMargin {
		note = float64(before)
	}
	cents := max(-50, min(50, tenth((exact-note)*100)))
	// The sum turns a negative zero into zero.
	return picturedPitch{Note: int(note), Cents: cents + 0, Hertz: math.Round(hertz*100) / 100}
}
