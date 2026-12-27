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

	messageCantHear = "The song can't be heard. "
	// A splitter that nobody tells the parts plays the whole song, so this
	// doesn't say that nobody hears it.
	messageNoSplitter = "The splitter doesn't answer, so the keys can't change the song"
)

// partOrder is the order of the parts on the screen. Any others follow in the
// order of the model.
var partOrder = []string{"vocals", "guitar", "drums", "bass", "piano", "other"}

// picturedSong is absent for a Recorder that doesn't take parts out of a song.
type picturedSong struct {
	// Tracks are the channels on which the song comes in, the left one first.
	Tracks []string `json:"tracks,omitempty"`
	State  string   `json:"state"`
	// Message says why the song can't be split.
	Message string `json:"message,omitempty"`
	// Delay is how many seconds after its tracks the song is heard.
	Delay *float64           `json:"delay,omitempty"`
	Parts []picturedSongPart `json:"parts,omitempty"`
	// Heard has the highest levels of what is left of the song since the line
	// before.
	Heard *sides `json:"heard,omitempty"`
	// Saved is whether the song is being saved with the session.
	Saved bool `json:"saved,omitempty"`
}

// lookPlayAlong starts and stops what follows the splitter, tells it which
// parts are out, and says which letters the keyboard may send.
func (c *control) lookPlayAlong(ctx context.Context) {
	address, play := "", c.playsAlong()
	if play != nil {
		address = c.seen.recorder.Status.SplitterAddress
	}
	if c.song != nil && c.song.address != address {
		c.song.stop()
		c.song = nil
	}
	if c.song == nil && address != "" {
		c.song, c.songSince = startSong(ctx, &c.live, c.transport, address, c.tell, c.log), time.Now()
	}
	if c.song != nil {
		c.song.leaveOut(play.Without)
	}
	c.hearSong()
}

func (c *control) playsAlong() *recording.PlayAlong {
	if c.seen.recorder == nil {
		return nil
	}
	return c.seen.recorder.Spec.PlaysAlong()
}

// hearSong follows the splitter's word about its parts. While it says nothing,
// no letter does anything, and the keyboard sends none.
func (c *control) hearSong() {
	var codes []uint16
	for code := range c.parts() {
		codes = append(codes, code)
	}
	c.letters.allow(codes)
	if c.song != nil {
		if state, _, _ := c.song.take(); state != nil {
			c.songSince = time.Now()
		}
	}
}

// songFailure returns what the screen says about the message of a splitter that
// failed. The screen shows it as it is, so it has to say that nobody hears the
// song. The splitter sends either a sentence, or the step that failed and its
// error.
func songFailure(said string) string {
	first, _ := utf8.DecodeRuneInString(said)
	if said == "" {
		return ""
	}
	if !unicode.IsUpper(first) {
		return messageCantHear + "The splitter says: " + said
	}
	if rest, article := strings.CutPrefix(said, "The "); article {
		said = "the " + rest
	}
	return "The song can't be heard, because " + said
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
	drawn := &picturedSong{State: songLoading}
	p.PlayAlong = drawn
	if from := c.wired(); from != nil {
		at := slices.IndexFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == play.BackingTrack })
		if at >= 0 {
			drawn.Tracks = from.Spec.BackingTracks[at].Channels
		}
	}
	var state *splitterState
	var heard []float64
	if c.song != nil {
		state, heard, _ = c.song.take()
	}
	if state == nil {
		// The status keeps the parts of the last splitter with this model, and
		// the spec has what the next one gets.
		if known := c.seen.recorder.Status.PlayAlong; known != nil {
			var parts []songPart
			for _, part := range known.Parts {
				parts = append(parts, songPart{part, slices.Contains(play.Without, part.Name)})
			}
			drawn.Parts = pictureParts(parts)
		}
		ready, _ := conditions.Find(c.seen.recorder.Status.Conditions, conditionPlayAlongReady)
		switch {
		case c.song != nil:
			// The condition can be about the keys alone then.
			if now.Sub(c.songSince) >= splitterPatience {
				drawn.State, drawn.Message = songFailed, messageNoSplitter
			}
		case ready.Status == conditions.False && !ordinary[ready.Reason]:
			drawn.State, drawn.Message = songFailed, messageCantHear+ready.Message
		}
		return
	}
	drawn.State, drawn.Delay = state.State, state.Delay
	if state.State == songFailed {
		drawn.Message = songFailure(state.Message)
	}
	drawn.Parts = pictureParts(state.Parts)
	if state.State != songFailed && len(heard) == 2 {
		drawn.Heard = &sides{Left: audible(heard[0]), Right: audible(heard[1])}
	}
	drawn.Saved = c.reachable && (p.State == stateRecording || p.State == stateInterrupted) && isSongSaved(c.seen.shown)
}

// picturedSongPart is a part of the song. Out means that nobody hears it.
type picturedSongPart struct {
	Name string `json:"name"`
	Key  string `json:"key,omitempty"`
	Out  bool   `json:"out"`
}

func pictureParts(parts []songPart) []picturedSongPart {
	var drawn []picturedSongPart
	for _, part := range parts {
		drawn = append(drawn, picturedSongPart{Name: part.Name, Key: strings.ToUpper(part.Key), Out: part.Out})
	}
	slices.SortStableFunc(drawn, func(a, b picturedSongPart) int { return cmp.Compare(placeOf(a.Name), placeOf(b.Name)) })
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

// isSongSaved reports whether the second recorder of a session saves the song.
func isSongSaved(r *recording.Recording) bool {
	if r == nil || !r.Active() {
		return false
	}
	saves, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured)
	return saves.Status == conditions.True
}

// songSounds reports whether a song plays. It keeps a lit screen on, as any
// other sound does that isn't an instrument's.
func (c *control) songSounds() bool {
	if c.song == nil {
		c.songPlays = false
		return false
	}
	limit := soundStarts
	if c.songPlays {
		limit = soundEnds
	}
	state, _, song := c.song.take()
	c.songPlays = state != nil && slices.ContainsFunc(song, func(peak float64) bool { return peak >= limit })
	return c.songPlays
}
