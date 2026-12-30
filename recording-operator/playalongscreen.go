package main

// The part of control's loop that is about the song that somebody plays along
// to. It follows the splitter, and adds the song and its parts to a picture. A
// song that can't be split has no other effect on a picture than its own
// message.

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// splitterPatience is how long the splitter can say nothing before the
	// screen says so. A new pod takes a moment until it answers.
	splitterPatience = 10 * time.Second

	messageCantHear = "Can't play the song. "
	// A splitter that nobody tells the parts plays the whole song, so this
	// doesn't say that nobody hears it.
	messageNoSplitter = "The splitter isn't responding"
)

// partOrder is the order of the parts on the screen. Any others follow in the
// order of the model.
var partOrder = []string{"vocals", "guitar", "drums", "bass", "piano", "other"}

// picturedBacking is absent for a Recorder that doesn't take parts out of a song.
type picturedBacking struct {
	// Tracks are the channels on which the song comes in, the left one first.
	Tracks []string `json:"tracks,omitempty"`
	State  string   `json:"state"`
	// Message says why the song can't be split.
	Message string `json:"message,omitempty"`
	// Delay is how many seconds after its tracks the song is heard.
	Delay *float64 `json:"delay,omitempty"`
	// Left is in how many seconds the song is heard. It comes only while the
	// song starts, and only when control saw the start.
	Left  *float64              `json:"left,omitempty"`
	Parts []picturedBackingPart `json:"parts,omitempty"`
	// Heard has the highest levels of what is left of the song since the line
	// before.
	Heard *sides `json:"heard,omitempty"`
	// Saved is whether the song is being saved with the session. A splitter that
	// rests has nothing to save.
	Saved bool `json:"saved,omitempty"`
	// Rests means that no letter takes a part out now, because the clock of the
	// room runs and has the keys.
	Rests bool `json:"rests,omitempty"`
}

// backingWait is what control knows about when the song began to come in. The
// splitter says that the song starts, and not since when.
type backingWait struct {
	state string
	// since is zero when the song was already coming in as control connected.
	since time.Time
}

// overdue is how long a song can be late before the screen no longer says that it
// is heard in a second. The splitter rounds the delay.
const overdue = time.Second

// follow takes the state that the splitter is in now, or "" while it doesn't
// answer.
func (w *backingWait) follow(state string, now time.Time) {
	switch {
	case state == w.state:
		return
	case w.state == backingStarting && state == backingLate, w.state == backingLate && state == backingStarting:
		// A slow machine doesn't change when the song came in.
		now = w.since
	case state == backingLate, w.state == "":
		now = time.Time{}
	}
	*w = backingWait{state: state, since: now}
}

// left returns in how many seconds the song is heard that comes in after this
// delay. The song goes on in a pause, so a pause doesn't stop the wait.
func (w backingWait) left(delay *float64, now time.Time) *float64 {
	if w.state != backingStarting || w.since.IsZero() || delay == nil {
		return nil
	}
	left := *delay - now.Sub(w.since).Seconds()
	if left <= -overdue.Seconds() {
		return new(0.0)
	}
	return new(max(tenth(left), 0.1))
}

// lookPlayAlong starts and stops what follows the splitter, and tells it whether
// people hear the phone itself, and which parts are out.
func (c *control) lookPlayAlong(ctx context.Context) {
	address, play := "", c.playsAlong()
	if play != nil {
		address = c.seen.recorder.Status.SplitterAddress
	}
	if c.backing != nil && c.backing.address != address {
		c.backing.stop()
		c.backing = nil
	}
	if c.backing == nil && address != "" {
		c.backing, c.backingSince = startBacking(ctx, &c.live, c.transport, address, c.tell, c.log), time.Now()
	}
	if c.backing != nil {
		c.backing.tell(c.song.direct, play.Without)
	}
	c.hearBacking()
}

// splits reports whether the splitter has a song that people hear, or will in a
// moment.
func (c *control) splits() bool {
	if c.backing == nil {
		return false
	}
	state, _, _ := c.backing.take()
	return state != nil && (state.State == backingStarting || state.State == backingPlaying || state.State == backingLate)
}

func (c *control) playsAlong() *recording.PlayAlong {
	if c.seen.recorder == nil {
		return nil
	}
	return c.seen.recorder.Spec.PlaysAlong()
}

// hearBacking notes when the splitter said something.
func (c *control) hearBacking() {
	said := ""
	if c.backing != nil {
		if state, _, _ := c.backing.take(); state != nil {
			c.backingSince, said = time.Now(), state.State
		}
	}
	c.backingWait.follow(said, time.Now())
}

// backingFailure returns what the screen says about the message of a splitter that
// failed. The screen shows it as it is, so it has to say that the song doesn't
// play. The splitter sends either a sentence, or an error that starts lowercase.
func backingFailure(said string) string {
	first, _ := utf8.DecodeRuneInString(said)
	switch {
	case said == "":
		return ""
	case unicode.IsUpper(first):
		return messageCantHear + said
	}
	return strings.TrimSuffix(messageCantHear, ". ") + ": " + said
}

// drawPlayAlong adds the song to a picture that has the inputs, or that can
// have them in a moment. The screen keeps a place for the parts under the
// inputs, so its rows would move if a line with inputs had no song. An unknown
// picture without a session has no inputs, and nobody knows what it is about.
func (c *control) drawPlayAlong(p *picture, now time.Time) {
	play := c.playsAlong()
	if play == nil || p.State == stateUnknown && len(p.Tracks) == 0 {
		return
	}
	drawn := &picturedBacking{State: backingLoading}
	p.PlayAlong = drawn
	if from := c.wired(); from != nil {
		at := slices.IndexFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == play.BackingTrack })
		if at >= 0 {
			drawn.Tracks = from.Spec.BackingTracks[at].Channels
		}
	}
	var state *splitterState
	var heard []float64
	if c.backing != nil {
		state, heard, _ = c.backing.take()
	}
	if state == nil {
		// The status keeps the parts of the last splitter with this model, and
		// the spec has what the next one gets.
		if known := c.seen.recorder.Status.PlayAlong; known != nil {
			var parts []backingPart
			for _, part := range known.Parts {
				parts = append(parts, backingPart{part, slices.Contains(play.Without, part.Name)})
			}
			drawn.Parts = pictureParts(parts)
		}
		ready, _ := conditions.Find(c.seen.recorder.Status.Conditions, conditionPlayAlongReady)
		switch {
		case c.backing != nil:
			// The condition can be about the keys alone then.
			if now.Sub(c.backingSince) >= splitterPatience {
				drawn.State, drawn.Message = backingFailed, messageNoSplitter
			}
		case ready.Status == conditions.False && !ordinary[ready.Reason]:
			drawn.State, drawn.Message = backingFailed, messageCantHear+ready.Message
		}
		return
	}
	drawn.State, drawn.Delay, drawn.Left = state.State, state.Delay, c.backingWait.left(state.Delay, now)
	if state.State == backingFailed {
		drawn.Message = backingFailure(state.Message)
	}
	drawn.Parts = pictureParts(state.Parts)
	if state.State != backingFailed && len(heard) == 2 {
		drawn.Heard = &sides{Left: audible(heard[0]), Right: audible(heard[1])}
	}
	drawn.Saved = state.State != backingDirect && c.reachable && (p.State == stateRecording || p.State == stateInterrupted) && isBackingSaved(c.seen.shown)
}

// picturedBackingPart is a part of the song. Out means that nobody hears it.
type picturedBackingPart struct {
	Name string `json:"name"`
	Key  string `json:"key,omitempty"`
	Out  bool   `json:"out"`
}

func pictureParts(parts []backingPart) []picturedBackingPart {
	var drawn []picturedBackingPart
	for _, part := range parts {
		key := part.Key
		if slices.Contains(mainKeys, key) {
			// The key of the main page keeps its meaning.
			key = ""
		}
		drawn = append(drawn, picturedBackingPart{Name: part.Name, Key: strings.ToUpper(key), Out: part.Out})
	}
	slices.SortStableFunc(drawn, func(a, b picturedBackingPart) int { return cmp.Compare(placeOf(a.Name), placeOf(b.Name)) })
	return drawn
}

func placeOf(part string) int {
	if at := slices.Index(partOrder, part); at >= 0 {
		return at
	}
	return len(partOrder)
}

// audible returns a level in tenths of a decibel, and nil for silence.
func audible(level float64) *float64 {
	if level <= silence {
		return nil
	}
	return new(tenth(level))
}

// isBackingSaved reports whether the second recorder of a session saves the song.
func isBackingSaved(r *recording.Recording) bool {
	if r == nil || !r.Active() {
		return false
	}
	saves, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured)
	return saves.Status == conditions.True
}

// backingSounds reports whether a song plays. It keeps a lit screen on, as any
// other sound does that isn't an instrument's.
func (c *control) backingSounds() bool {
	if c.backing == nil {
		c.backingPlays = false
		return false
	}
	limit := soundStarts
	if c.backingPlays {
		limit = soundEnds
	}
	state, _, backing := c.backing.take()
	c.backingPlays = state != nil && slices.ContainsFunc(backing, func(peak float64) bool { return peak >= limit })
	return c.backingPlays
}
