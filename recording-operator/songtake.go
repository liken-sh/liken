package main

// A take, from the key to the Song. The room is recorded all the time, so a take
// is only two places in the files. Nobody waits for anything when it ends, and no
// attempt with sound is lost.

import (
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// takeExpires is how long a take waits for the recorder. After that it would
	// start when nobody expects it.
	takeExpires = 20 * time.Second

	// endsAlone is how long nobody has to play after the end of the song before a
	// take ends by itself.
	endsAlone = 4 * time.Second
)

// record begins a take of a layer from the place, or one of a new layer without
// an id.
func (p *pages) record(f facts, layer string) { p.attempt(f, layer, nil) }

// attempt is record, and again has the attempt that somebody starts over.
func (p *pages) attempt(f facts, layer string, again *run) {
	s := p.song
	if !p.canRecord(f) {
		return
	}
	if s.session != nil {
		s.begins = f.now
		return
	}
	song := s.heardSong()
	r := &run{
		take: true, id: fmt.Sprintf("r%d", p.number(f)), at: s.place, sent: f.now, layer: layer, lit: s.lit,
		number: 1, first: len(song.Spec.Layers) == 0, early: tally{}, tally: tally{},
	}
	if again != nil {
		r.lit = again.lit
	}
	if held := layerIn(song, layer); held != nil {
		r.before, r.number, r.chosen = held.Take, lastNumber(song, layer)+1, s.chosen[layer]
		if take := song.Take(held.Take); take != nil {
			r.inputs = take.Inputs
			r.rows = f.rowsOfTracks(take.Inputs)
		}
		r.base = s.baseOf(song, *held, r.at)
		s.lit = layer
	} else {
		r.fresh, r.layer = true, newID("l", append(layerIDs(s.view().Spec), layersOfTakes(song.Spec)...))
		if p.heard != "" {
			r.rows = []string{p.heard}
		}
		s.lit = litNew
	}
	for _, other := range song.Spec.Layers {
		if other.ID != r.layer {
			for _, piece := range song.Pieces(other) {
				r.over = max(r.over, piece.End)
			}
		}
	}
	s.run = nil
	if p.canBegin(f) {
		p.begin(f, r)
		return
	}
	s.pending = r
	if !p.savesRoom(f) && f.now.Sub(s.asked) >= takeExpires {
		s.asked, s.askedName = f.now, sessionName(f.recorder, f.now)
		p.do(startRecording{Name: s.askedName, Song: s.name, Until: f.now.Add(takeExpires)})
	}
}

// layersOfTakes has the layers of all takes, so the id of a layer that somebody
// removed isn't used again.
func layersOfTakes(spec recording.SongSpec) []string {
	var ids []string
	for _, take := range spec.Takes {
		ids = append(ids, take.Layer)
	}
	return ids
}

// rowsOfTracks returns the rows that have any of the tracks.
func (f facts) rowsOfTracks(tracks []string) []string {
	var names []string
	for _, row := range f.inputs {
		if slices.ContainsFunc(tracks, row.has) {
			names = append(names, row.name)
		}
	}
	return names
}

// baseOf returns the take that a new one from this place is laid over. At the
// start there is none, because the new one replaces everything. An attempt that
// somebody started over here doesn't count, but the one under it does.
func (s *openedSong) baseOf(song *recording.Song, layer recording.Layer, at int64) string {
	take := song.Take(layer.Take)
	if at <= 0 || take == nil || take.ThrownAway {
		return ""
	}
	if cut, was := s.cuts[take.ID]; was && cut == at {
		return take.Over
	}
	return take.ID
}

// beginLate begins the take that somebody asked for on the list, as soon as the
// layers of the session are there. It comes in time or never, as every take.
func (p *pages) beginLate(f facts) {
	s := p.song
	why := ""
	switch {
	case s.begins.IsZero():
		return
	case s.session == nil:
		s.begins = time.Time{}
		p.record(f, "")
		return
	case p.deaf(f):
		s.begins = time.Time{} // The page says why.
		return
	case f.noSounds != "":
		why = f.noSounds
	case !p.canRecord(f):
		why = "Take canceled: can't record right now"
	case f.now.Sub(s.begins) >= takeExpires:
		why = "Take canceled: couldn't tell which inputs have sound"
	default:
		return
	}
	s.begins = time.Time{}
	p.complain(f, why)
}

// canRecord is false while another session is being recorded. The recorder of this
// song goes on also while no new session could start.
func (p *pages) canRecord(f facts) bool {
	return f.room.keepsFor(p.song.name) || f.room.free()
}

// canBegin reports whether the room is being saved and the player can play.
func (p *pages) canBegin(f facts) bool {
	return p.savesRoom(f) && f.room.clock() != nil && f.player != nil && f.player.State != playerFailed
}

func (p *pages) begin(f facts, r *run) {
	s := p.song
	song := s.heardSong()
	r.from, r.beatOne = song.CountIn(r.at)
	r.counted = song.Spec.Click != nil && r.from < r.at
	r.inside = r.from >= r.at
	r.where, r.sent, r.said = r.from, f.now, f.now
	r.room = recording.TakeRecording{Name: f.room.shown.Metadata.Name, UID: f.room.shown.Metadata.UID}
	late, _ := f.late()
	r.placing = placing{fileRate: f.room.saved.SampleRate, songRate: song.Spec.SampleRate, late: late}
	s.pending, s.run, s.last = nil, r, nil
	silent := r.layer
	if r.fresh {
		silent = ""
	}
	if s.solos(song) && !r.soloed {
		s.joined[r.layer] = true
	}
	p.do(playerCommand{Do: playTake, Run: r.id, From: &r.from, At: &r.at, BeatOne: &r.beatOne, Silent: silent})
}

// wait begins a pending take, or takes it back.
func (p *pages) wait(f facts) {
	s := p.song
	switch {
	case p.canBegin(f):
		p.begin(f, s.pending)
	case f.now.Sub(s.pending.sent) >= takeExpires:
		p.cancel()
		p.complain(f, "Take canceled: the recorder or player wasn't ready in time")
	}
}

func (p *pages) cancel() {
	p.song.lit, p.song.pending = p.song.pending.lit, nil
}

// recordingFailed takes the reason why a startRecording made nothing.
func (p *pages) recordingFailed(f facts, why string) {
	if p.song != nil {
		p.song.asked = time.Time{}
		if p.song.pending != nil {
			p.cancel()
		}
	}
	p.complain(f, why)
}

// stoppingFailed takes the reason why a stopRecording ended nothing. The room is
// still being saved, so the page of its song comes back.
func (p *pages) stoppingFailed(f facts, uid, why string) {
	if p.ended == uid {
		p.ended = ""
	}
	if p.idle.ended == uid {
		p.idle.ended, p.idle.since = "", f.now.Add(stopAgain-songForgotten)
	}
	p.complain(f, why)
}

func (p *pages) followTake(f facts, levels []heardLevel, lasted time.Duration) {
	s, r := p.song, p.song.run
	if f.room.shown == nil || f.room.shown.Metadata.UID != r.room.UID || !f.room.shown.Active() {
		p.do(playerCommand{Do: playStop, Run: r.id})
		p.finish(f, r.where)
		p.complain(f, "The recording stopped during your take")
		return
	}
	if f.player != nil && f.player.Run == r.id && !r.alone {
		r.placing.anchors = f.player.Anchors
	}
	if clock := f.room.clock(); clock != nil {
		r.placing.hearClock(*clock)
		if clock.Frame != r.frame {
			r.frame, r.frameAt = clock.Frame, f.now
		}
	}
	r.inside = r.inside || r.where >= r.at
	if click := s.view().Spec.Click; r.inside && click != nil && !click.Muted {
		r.clicked = true
	}
	if len(levels) > 0 {
		r.measured = true
		heard := r.tallyOf(r.inside)
		r.whoHeard.lines++
		if !r.inside {
			r.lead.hear(&p.ears, levels, r.where)
		}
		heard.hear(&p.ears, levels, lasted, r.where)
		p.hearNotes(f, heard)
		for _, level := range levels {
			if f.clock.isBySequencer(level.name) {
				if p.ears.rises(level) {
					heard.of(level.name).programUp += lasted
				}
				continue
			}
			if level.peak >= p.ears.quiet(level.name)+playedRise/2 && !f.isBacking(level.name) {
				r.loudAt = f.now
			}
		}
	}
	if r.inside {
		p.write(f, r)
		p.endAlone(f)
	}
}

func (f facts) isBacking(track string) bool {
	return slices.ContainsFunc(f.inputs, func(r inputRow) bool { return r.backing && r.has(track) })
}

// playedNote is a pitch in hertz at a place in the song.
type playedNote struct {
	place int64
	track string
	hertz float64
}

// noteApart is how far two notes can be from each other in time and still be the
// same one.
const noteApart = 150 * time.Millisecond

// hearNotes keeps the pitches of a take, and compares them with the ones of the
// layers that play at the same place. A microphone that hears the loudspeakers
// has those.
func (p *pages) hearNotes(f facts, heard tally) {
	if len(f.pitches) == 0 {
		return
	}
	s, r := p.song, p.song.run
	song := s.heardSong()
	apart := framesIn(noteApart, song.Spec.SampleRate)
	var layers []float64
	for _, layer := range song.Spec.Layers {
		if !s.hears(song, layer) {
			continue
		}
		for _, note := range s.notes[layer.Take] {
			if note.place >= r.where-apart && note.place <= r.where+apart {
				layers = append(layers, note.hertz)
			}
		}
	}
	for track, hertz := range f.pitches {
		heard.hearNote(track, hertz, layers)
		r.notes = append(r.notes, playedNote{r.where, track, hertz})
	}
}

// endAlone ends a take over other layers when the song is over and nobody plays.
// Without levels, nobody knows that.
func (p *pages) endAlone(f facts) {
	r := p.song.run
	rate := p.song.base.Spec.SampleRate
	past := time.Duration(float64(r.where-max(r.over, r.at)) / float64(rate) * float64(time.Second))
	if r.over == 0 || !f.levelsKnown() || past < endsAlone || f.now.Sub(r.loudAt) < endsAlone {
		return
	}
	p.do(playerCommand{Do: playStop, Run: r.id})
	p.finish(f, r.where)
	p.deafUntil = f.now.Add(endedAlone)
}

// startOver keeps what somebody played, and counts in again for the same layer.
func (p *pages) startOver(f facts) {
	s := p.song
	r := s.run
	p.stopRun(f)
	for _, id := range r.ids {
		s.cuts[id] = r.at
	}
	layer := r.layer
	if layerIn(s.view(), layer) == nil {
		layer = ""
	}
	p.attempt(f, layer, r)
}
