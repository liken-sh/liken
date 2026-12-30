package main

// What runs in a song: somebody listens, or plays a take (songtake.go). The player
// says where it is.

import (
	"fmt"
	"math"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// startPatience is how long the player has to begin, and lostPatience how
	// long it can say nothing.
	startPatience = 5 * time.Second
	lostPatience  = 2 * time.Second

	// jumpTime is how long the lines of the player can have the place from before a
	// jump.
	jumpTime = 200 * time.Millisecond

	// longestLine is the age at which the place in the last line of the player
	// doesn't count on any more.
	longestLine = time.Second

	// longestSaved is the same for the last frame of the recorder.
	longestSaved = 2 * time.Second
)

// run is a listening or a take.
type run struct {
	take bool
	id   string
	// at is where it belongs, and from where it begins to play.
	at, from, beatOne int64
	// sent is when the player was asked, or for a pending take when somebody
	// pressed the key. begun means that the player plays it, and where is its last
	// known place.
	sent, said time.Time
	begun      bool
	where      int64
	// jumped is when a listening went on from another place.
	jumped time.Time

	// layer is the layer of a take, and fresh means that the take makes it.
	// before is what the layer played until now, and base the take that this one
	// replaces a stretch of.
	layer, before, base string
	fresh               bool
	number              int
	// first means that the song had no layer.
	first bool
	// rows and inputs are what the layer had so far, or what somebody played last.
	rows, inputs []string
	// chosen means that a key said which inputs the layer has, and wrote has the
	// inputs of the take as it is in the Song.
	chosen bool
	wrote  []string
	// named is the name that the last write gave the new layer.
	named string
	// alone means that the player is gone in the middle of a take, and the recorder
	// says where it is. frame is the last one that it said, and frameAt when.
	alone   bool
	frame   int64
	frameAt time.Time
	// lit is the row that was lit before.
	lit    string
	soloed bool

	// counted means that a click counts in, inside that at is over, and clicked
	// that somebody heard the click after that.
	counted, inside, clicked bool
	// over is where the other layers end, or 0 without any.
	over int64

	room    recording.TakeRecording
	placing placing
	// early has the levels before the place, and tally the ones after it.
	early, tally tally
	whoHeard     whoCache
	lead         leadIn
	measured     bool
	loudAt       time.Time
	notes        []playedNote
	// ids has the takes that are written.
	ids []string
	end int64
}

func (r *run) heard() bool { return len(r.tally) > 0 && r.sounded(r.tally) }

func (r *run) sounded(heard tally) bool {
	for _, track := range heard {
		if track.up > 0 {
			return true
		}
	}
	return false
}

// listen plays the song. From the start, it also plays what somebody played in a
// count-in.
func (p *pages) listen(f facts, place int64) {
	s := p.song
	song := s.heardSong()
	rate := song.Spec.SampleRate
	if length := song.Length(); length > 0 && place > length-rate*3/10 {
		place = 0
	}
	s.place = place
	from := place
	if place == 0 {
		for _, layer := range song.Spec.Layers {
			for _, piece := range song.Pieces(layer) {
				from = min(from, piece.At)
			}
		}
	}
	beatOne := place
	if _, has := song.Bars(); has {
		beatOne = 0
	}
	s.run = &run{id: fmt.Sprintf("r%d", p.number(f)), at: place, from: from, where: from, beatOne: beatOne, sent: f.now, said: f.now}
	p.do(playerCommand{Do: playListen, Run: s.run.id, From: &from, BeatOne: &beatOne})
}

// jump goes on from another place while somebody listens.
func (p *pages) jump(f facts, place int64) {
	s := p.song
	s.place = place
	s.run.at, s.run.where, s.run.jumped = place, place, f.now
	p.do(playerCommand{Do: playJump, Run: s.run.id, From: &place, BeatOne: &s.run.beatOne})
}

// framesIn returns how many frames a time has.
func framesIn(d time.Duration, rate int64) int64 {
	return int64(math.Round(d.Seconds() * float64(rate)))
}

// position is the place that people hear now.
func (s *openedSong) position(f facts) int64 {
	if s.run == nil {
		return s.place
	}
	if s.run.alone {
		return s.run.where
	}
	if since := f.now.Sub(s.run.jumped); since < jumpTime {
		return s.run.at + framesIn(since, s.base.Spec.SampleRate)
	}
	if r := s.run; r.begun && f.player != nil && f.player.Run == r.id && f.player.At != nil {
		later := min(max(f.now.Sub(f.playerAt), 0), longestLine)
		return *f.player.At + framesIn(later, s.base.Spec.SampleRate)
	}
	return s.run.where
}

// follow does what the player, the recorder, and the levels say.
func (p *pages) follow(f facts, levels []heardLevel, lasted time.Duration) {
	s := p.song
	if s.pending != nil {
		p.wait(f)
	}
	r := s.run
	if r == nil {
		s.refine(f)
		return
	}
	mine := f.player != nil && f.player.Run == r.id
	switch {
	case mine && plays(f.player):
		r.begun, r.said, r.alone = true, f.now, false
		r.where = s.position(f)
	case !r.begun && (!mine || f.player.State != playerStopped && f.player.State != playerFailed):
		// The player can also still load.
		if f.now.Sub(r.sent) >= startPatience {
			p.stopRun(f)
			p.complain(f, "The player didn't start. Try again")
		}
		return
	case (r.alone || !mine || f.player.State == playerFailed) && r.goesOnAlone(f):
		// Nobody hears the layers, and somebody can still play. So only a key ends
		// the take.
	case f.player == nil && f.now.Sub(r.said) < lostPatience:
	default:
		// After another load, the state isn't stopped but ready.
		if mine && f.player.At != nil {
			r.where = *f.player.At
		}
		p.endedItself(f)
		return
	}
	if r.take {
		p.followTake(f, levels, lasted)
	}
}

// goesOnAlone follows a take by the clock of the recorder, from the last anchor of
// the player. It returns false when the two had no clock in common, and in the
// count-in, because nobody hears that any more.
func (r *run) goesOnAlone(f facts) bool {
	clock, where := f.room.clock(), r.placing
	if !r.take || !r.inside || !where.compared() {
		return false
	}
	if clock != nil && clock.Frame != r.frame {
		r.frame, r.frameAt = clock.Frame, f.now
	}
	files := where.clocks[len(where.clocks)-1]
	place, known := where.anchors[len(where.anchors)-1].placeOf(r.frame, files, where.fileRate, where.songRate, where.late)
	if !known || r.frame == 0 {
		return false
	}
	r.alone = true
	r.where = max(r.where, place+framesIn(min(f.now.Sub(r.frameAt), longestSaved), where.songRate))
	return true
}

// refused takes the reason why the player doesn't play a run. An answer for a run
// that plays already is about nothing.
func (p *pages) refused(f facts, id, why string) []effect {
	if p.song != nil && p.song.run != nil && p.song.run.id == id && !p.song.run.begun {
		p.stopRun(f)
		p.complain(f, why)
	}
	return p.settle(f)
}

// stopFailed makes quiet send the stop again, if the player still plays that run.
func (p *pages) stopFailed(id string) {
	if p.quieted == id {
		p.quieted = ""
	}
}

// quiet stops a run that nobody follows. The player goes on alone when control
// starts again in the middle of a take.
func (p *pages) quiet(f facts) {
	if f.player == nil || !plays(f.player) || f.player.Run == p.quieted || p.song != nil && p.song.run != nil {
		return
	}
	p.do(playerCommand{Do: playStop, Run: f.player.Run})
}

func plays(player *playerState) bool {
	switch player.State {
	case playerListening, playerCountIn, playerLeadIn, playerTaking:
		return true
	}
	return false
}

// busy reports whether somebody listens or waits for a take.
func (p *pages) busy() bool {
	return p.song != nil && (p.song.run != nil || p.song.pending != nil || !p.song.begins.IsZero())
}

// due returns the time until the next tick, and false when nothing moves. A tick
// comes with each beat of a count-in, because the page shows its number.
func (p *pages) due(f facts) (time.Duration, bool) {
	if p.field != nil {
		return max(p.field.used.Add(nobodyTypes).Sub(f.now), time.Millisecond), true
	}
	if p.chords != nil {
		return max(p.chords.used.Add(nobodyChooses).Sub(f.now), time.Millisecond), true
	}
	if p.song == nil || p.song.run == nil {
		return 0, false
	}
	s, r := p.song, p.song.run
	next := lineGap
	if click := s.view().Spec.Click; r.take && !r.inside && click != nil {
		rate := float64(s.base.Spec.SampleRate)
		beat := rate * 60 / click.BeatsPerMinute
		beats := float64(s.position(f)-r.beatOne) / beat
		left := (math.Floor(beats+earlyBeat) + 1 - earlyBeat - beats) * beat / rate
		next = min(next, time.Duration(math.Ceil(left*float64(time.Second/time.Millisecond)))*time.Millisecond)
	}
	return max(next, time.Millisecond), true
}

// endedItself follows a run that ended by itself.
func (p *pages) endedItself(f facts) {
	r := p.song.run
	p.deafUntil = f.now.Add(endedAlone)
	if r.take {
		p.finish(f, r.where)
		return
	}
	p.song.run = nil
}

// stopRun ends what runs. The music counts up to this moment, whatever the
// player says later.
func (p *pages) stopRun(f facts) {
	s := p.song
	r := s.run
	p.do(playerCommand{Do: playStop, Run: r.id})
	if !r.take {
		s.run = nil
		return
	}
	p.finish(f, s.position(f))
}
