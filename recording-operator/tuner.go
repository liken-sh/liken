package main

// The part of control's loop that is about the tuner. It says which sound the
// tuner needs, and adds the pitch of each channel to a picture. A tuner that
// fails has no other effect on a picture than its own message.

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// pitchContact is the age at which a pitch says nothing about now. The
	// feed sends one every 50 ms.
	pitchContact = 300 * time.Millisecond

	// noteMargin is how far in cents a pitch goes beyond the middle between
	// two notes before the next one gets its name.
	noteMargin = 5.0

	// tunerPatience is how long the tuner says that it starts when the Studio
	// isn't ready or the access isn't there. Both take a moment after somebody
	// turned the mixer on.
	tunerPatience = 10 * time.Second

	messageCantListen    = "The tuner can't listen. "
	messageNothingToTune = "The tuner has nothing to follow, because every channel of the session carries an instrument or a backing track of the Studio"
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

// lookTuner starts and stops the tuner.
func (c *control) lookTuner(ctx context.Context) {
	wish, why, keep := c.wishedSound()
	if why == "" {
		c.unheardSince = time.Time{}
	} else if c.unheardSince.IsZero() {
		c.unheardSince = time.Now()
	}
	c.unheardWhy = why
	if keep || c.tuner != nil && c.tuner.wish.equal(wish) {
		return
	}
	if c.tuner != nil {
		c.tuner.stop()
		c.tuner = nil
	}
	if len(wish.channels) > 0 && wish.source != "" {
		c.tuner = startTuner(ctx, &c.live, c.audio, wish, c.tell, c.log)
	}
}

// wishedSound returns what the tuner has to hear now, or that it goes on as
// it is. why says what is missing when there is something to hear and no way
// to get it.
func (c *control) wishedSound() (wish tunerWish, why string, keep bool) {
	if c.seen.recorder == nil || c.seen.recorder.Spec.Tunes() == nil {
		return tunerWish{}, "", false
	}
	from := c.wired()
	if from == nil {
		return tunerWish{}, c.seen.blocked, false
	}
	channels, err := tunedChannels(from, c.seen.recorder)
	if err != nil {
		return tunerWish{}, sentence(err.Error()), false
	}
	if len(channels) == 0 {
		return tunerWish{}, "", false
	}
	source, err := from.ReadySource(channels[0].Source)
	if err != nil {
		// Without a reason, studio-operator hasn't read the last edit yet. And
		// a Studio also isn't ready when another interface of it is away.
		var fault *studio.NotReadyError
		unread := errors.As(err, &fault) && fault.Reason == ""
		if c.tuner != nil && (unread || c.tuner.take().state == tunerListening) {
			return tunerWish{}, "", true
		}
		return tunerWish{}, notReady(*from, err), false
	}
	wish = tunerWish{source: source.Source, from: "the audio interface", channels: channels}
	if slices.ContainsFunc(from.Spec.Sources, func(e studio.SourceEntry) bool { return e.Mixer == channels[0].Source }) {
		wish.from = "the mixer"
	}
	return wish, "", false
}

// tunedChannels returns the channels of a session that can have a pitch, or
// an error for a Recorder or a Studio that no session can start with. The
// returns of an instrument are left out, because a synthesizer has a tuning of
// its own, and so are the channels of a backing track, because nobody tunes to
// a finished song. A session records one interface, so all of them are on one.
func tunedChannels(from *studio.Studio, r *recording.Recorder) ([]studio.WiredChannel, error) {
	wiring, err := studio.Resolve(from.Spec)
	if err != nil {
		return nil, err
	}
	channels, err := wiring.Select(r.Spec.Channels.Include, r.Spec.Channels.Exclude)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(channels, func(w studio.WiredChannel) bool { return w.Source != channels[0].Source }) {
		return nil, errors.New("the channels are on several interfaces")
	}
	backing := from.Spec.BackingChannelNames()
	channels = slices.DeleteFunc(channels, func(w studio.WiredChannel) bool { return slices.Contains(backing, w.Name) })
	for _, instrument := range from.Spec.Instruments {
		for _, name := range instrument.Returns {
			// A wrong name is a fault of the Studio, and takes nothing away.
			returns, _ := wiring.Select([]string{name}, nil)
			channels = slices.DeleteFunc(channels, func(w studio.WiredChannel) bool { return slices.Contains(returns, w) })
		}
	}
	return channels, nil
}

// drawTuner adds the state of the tuner and the pitches to a picture. Nobody
// knows what an unknown picture is about, so it has neither.
func (c *control) drawTuner(p *picture, now time.Time) {
	if c.seen.recorder == nil || c.seen.recorder.Spec.Tunes() == nil || p.State == stateUnknown {
		return
	}
	reference := c.seen.recorder.Spec.Tunes().Reference()
	p.Tuner = &picturedTuner{State: tunerStarting, Reference: reference}
	if c.tuner == nil {
		if from := c.wired(); from != nil {
			if channels, err := tunedChannels(from, c.seen.recorder); err == nil && len(channels) == 0 {
				p.Tuner.State, p.Tuner.Message = tunerFailed, messageNothingToTune
			}
		}
		if c.unheardWhy != "" && now.Sub(c.unheardSince) >= tunerPatience {
			p.Tuner.State, p.Tuner.Message = tunerFailed, messageCantListen+c.unheardWhy
		}
		return
	}
	heard := c.tuner.take()
	p.Tuner.State, p.Tuner.Message = heard.state, heard.message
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
