package main

// The song that is open. The keys change it at once, and the API server gets the
// same changes a moment later. So the page shows the newest Song that anybody
// saw, with every change on it that isn't written yet.

import (
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// editTime is how long a key counts when nothing can be written.
	editTime = 5 * time.Second

	// The row of the click, and the one of the layer that somebody records.
	litClick = "click"
	litNew   = "new"
)

// lateEdit is a change that no answer has yet.
type lateEdit struct {
	change songEdit
	take   bool
	until  time.Time
}

type openedSong struct {
	name string
	// key is what the player knows the song by. It never changes while the song
	// is open, also when the Song gets its uid.
	key  string
	base recording.Song
	// known means that the Song exists, and seen that the watch had it. fresh is
	// a new song without a take. Nobody needs it, so nothing is written.
	known, seen, fresh bool
	// session is the session whose inputs with sound aren't known yet, and silent
	// means that none has any.
	session *recording.Recording
	silent  bool

	waiting []lateEdit
	// sent is how many of them are on their way, and writing is the id of that
	// write.
	sent    int
	writing int64
	retryAt time.Time

	// lit is litClick, litNew, or the id of a layer. place is where the next
	// take begins.
	lit   string
	place int64
	// removed is the layer that somebody just deleted. Its row stays until the
	// next key.
	removed *removedLayer
	// returning is the layer that somebody brought back, until the API server has
	// that.
	returning *removedLayer

	run *run
	// pending is a take that waits for the recorder and the player.
	pending *run
	// last is the take that just ended. The player knows its place better a
	// moment later.
	last *run
	// begins is when somebody asked for a take of a session whose layers nobody
	// knows yet. It is zero without that.
	begins time.Time
	// asked is when a Recording was asked for, and askedName its name.
	asked     time.Time
	askedName string

	// joined has the layers that are heard beside a solo, because somebody just
	// played them.
	joined map[string]bool
	// undo has the take that x threw away, by its layer.
	undo map[string]string
	// played has the rows that somebody played in a take, the first one first,
	// chosen the layers whose inputs a key said, and halves the takes that one attempt became. A take from before this
	// program started has neither.
	played map[string]heardRows
	chosen map[string]bool
	halves map[string][]string
	// notes has the pitches of the takes that were played here.
	notes map[string][]playedNote
	// cuts has the place of each take that somebody started over.
	cuts map[string]int64
	// letters is the number of the last section. The letter of one that somebody
	// removed isn't given again while the song is open.
	letters int
	taps    []time.Time

	load   *playerLoad
	mix    *playerMix
	waves  map[string]layerWave
	newest int64
}

// openSong opens a song with its last layer lit.
func (p *pages) openSong(f facts, song recording.Song) {
	p.leaveClock(f)
	p.open, p.help, p.song = pageSong, false, p.takeUp(f, song)
	p.heard = ""
}

// takeUp returns a song that can be changed.
func (p *pages) takeUp(f facts, song recording.Song) *openedSong {
	key := song.Metadata.UID
	if key == "" {
		key = song.Metadata.Name
	}
	s := &openedSong{
		name: song.Metadata.Name, key: key, base: *copyOf(song), known: song.Metadata.UID != "", fresh: song.Metadata.UID == "",
		joined: map[string]bool{}, undo: map[string]string{}, played: map[string]heardRows{}, chosen: map[string]bool{}, halves: map[string][]string{}, cuts: map[string]int64{}, notes: map[string][]playedNote{},
		waves: map[string]layerWave{}, newest: p.number(f), lit: litClick,
	}
	if layers := song.Spec.KeptLayers(); len(layers) > 0 {
		s.lit = layers[len(layers)-1].ID
	}
	return s
}

// freshSong returns a song with the click of the last one.
func freshSong(f facts, name string) recording.Song {
	click := &recording.Click{BeatsPerMinute: 100, Beats: 4, Unit: 4, CountInBars: 1}
	latest := time.Time{}
	for _, song := range f.songs {
		if born := bornAt(song.Metadata); song.Spec.Click != nil && !born.Before(latest) {
			latest, click = born, new(*song.Spec.Click)
		}
	}
	click.Muted = false
	song := emptySong(f, name)
	song.Spec.Click = click
	return song
}

func emptySong(f facts, name string) recording.Song {
	rate := f.sampleRate
	if rate <= 0 {
		rate = 48000
	}
	return recording.Song{
		APIVersion: recording.APIVersion, Kind: recording.SongKind,
		Metadata: recording.Metadata{Name: name, Namespace: f.recorder.Metadata.Namespace},
		Spec:     recording.SongSpec{Recorder: f.recorder.Metadata.Name, SampleRate: rate},
	}
}

// openSession opens a session as a song that nobody has written. Its layers come
// when somebody knows which inputs have sound (facts.sounds).
func (p *pages) openSession(f facts, session recording.Recording) {
	song := emptySong(f, session.Metadata.Name)
	if rate := session.Status.SampleRate; rate > 0 {
		song.Spec.SampleRate = rate
	}
	song.Spec.Click = clickOf(session.Status.OneTempo(0))
	// Its date is the one of the session.
	song.Status.Recordings = []recording.SongRecording{{Name: session.Metadata.Name, UID: session.Metadata.UID, StartedAt: new(startOf(session))}}
	p.openSong(f, song)
	p.song.fresh, p.song.session = false, &session
	p.song.fill(f)
}

// fill makes a layer of each input that has sound. They all begin with the first
// second with sound, so they stay together. With a tempo, the song begins with the bar
// in which that sound is, and the takes have a break where the session lost sound.
func (s *openedSong) fill(f facts) {
	sounds, known := f.sounds[s.session.Metadata.UID]
	taken := s.session.Status.Snapshot
	if !known || taken == nil {
		return
	}
	first, heard, last := int64(-1), int64(-1), int64(0)
	for _, span := range sounds {
		if first < 0 || span.from < first {
			first = span.from
		}
		if heard < 0 || span.heard < heard {
			heard = span.heard
		}
		last = max(last, span.to)
	}
	rate, tempo := s.base.Spec.SampleRate, s.session.Status.OneTempo(max(heard, 0))
	s.base.Spec.Click = clickOf(tempo)
	place := recording.Take{From: max(first, 0)}
	if s.base.Spec.Click != nil && first >= 0 {
		// The click goes on until the end of the song. Whoever played on without
		// the clock doesn't follow it.
		s.base.Spec.Click.Muted = endedLongBefore(tempo, last, rate)
		clock := heardTempo(s.session.Status.OneClock(heard), f.soundDelay)
		parts := shiftsOf(clock, rate)
		place = takeFrom(parts, barBefore(&clock[0], heard+laterAt(parts, heard)+early(rate), rate), last)
		s.base.Spec.Grid = &recording.Grid{BeatsPerMinute: tempo.BeatsPerMinute}
	}
	from := recording.TakeRecording{Name: s.session.Metadata.Name, UID: s.session.Metadata.UID}
	for _, row := range rowsOf(taken.Tracks, unitsOfSession(taken)) {
		tracks := slices.DeleteFunc(row.names(), func(name string) bool { _, sounds := sounds[name]; return !sounds })
		if len(tracks) == 0 || last <= first {
			continue
		}
		number := len(s.base.Spec.Layers) + 1
		layer, take := fmt.Sprintf("l%d", number), fmt.Sprintf("t%d", number)
		s.base.Spec.Layers = append(s.base.Spec.Layers, recording.Layer{ID: layer, Name: row.name, Take: take})
		s.base.Spec.Takes = append(s.base.Spec.Takes, recording.Take{ID: take, Number: 1, Layer: layer, Inputs: row.names(), Recording: from, From: place.From, Frames: new(last - place.From), At: place.At, Breaks: place.Breaks})
		s.lit = layer
	}
	if len(s.base.Spec.Layers) == 0 {
		s.startSilent()
		return
	}
	held := recording.SongRecording{Name: from.Name, UID: from.UID, StartedAt: new(startOf(*s.session)), SampleRate: s.base.Spec.SampleRate, Frames: last}
	if at := s.session.Status.Archive.Directory; at != "" {
		held.Archive = &recording.SongArchive{ClaimName: f.mounted, Directory: at}
	}
	s.base.Status.Recordings = []recording.SongRecording{held}
	s.session = nil
	for index := range s.waiting {
		// They can be written only from now on.
		s.waiting[index].until = f.now.Add(editTime)
	}
}

// startSilent makes a new song of a session in which nothing was heard. A Song
// without layers would be a second entry beside the session, so the changes wait
// for the first take.
func (s *openedSong) startSilent() {
	change(s.edits())(&s.base.Spec)
	s.waiting, s.session = nil, nil
	s.fresh, s.silent = true, true
	s.base.Status.Recordings = nil // The song begins with the first take.
}

// restore opens the song of a Recording that is running, because control started
// again in the middle of it.
func (p *pages) restore(f facts) {
	held := f.room.shown
	if held != nil && held.Active() && p.unwanted != "" && held.Metadata.Name == p.unwanted {
		p.ended, p.unwanted = held.Metadata.UID, ""
		p.do(stopRecording{Name: held.Metadata.Name, UID: held.Metadata.UID})
	}
	if p.song != nil || held == nil || !held.Active() || held.Spec.Song == "" || held.Metadata.UID == p.ended || f.noSongs {
		// Without the Songs, nobody knows whether this one has takes already.
		return
	}
	at := slices.IndexFunc(f.songs, func(s recording.Song) bool { return s.Metadata.Name == held.Spec.Song })
	if at < 0 {
		p.openSong(f, freshSong(f, held.Spec.Song))
		return
	}
	p.openSong(f, f.songs[at])
}

func (s *openedSong) taking() bool { return s.run != nil && s.run.take }

// view returns the song as the keys left it.
func (s *openedSong) view() *recording.Song {
	song := copyOf(s.base)
	change(s.edits())(&song.Spec)
	return song
}

// edits returns the changes that no answer has yet.
func (s *openedSong) edits() []songEdit {
	var edits []songEdit
	for _, late := range s.waiting {
		edits = append(edits, late.change)
	}
	return edits
}

// heardSong is the song without its deleted layers and without the take that
// somebody plays now. The layer plays its take from before, and a new layer isn't
// there yet.
func (s *openedSong) heardSong() *recording.Song {
	song := s.view()
	if s.taking() {
		at := slices.IndexFunc(song.Spec.Layers, func(l recording.Layer) bool { return l.ID == s.run.layer })
		switch {
		case at >= 0 && s.run.fresh:
			song.Spec.Layers = slices.Delete(song.Spec.Layers, at, at+1)
		case at >= 0:
			// The end of the take brings back a layer that somebody deleted.
			song.Spec.Layers[at].Take, song.Spec.Layers[at].Deleted = s.run.before, false
		}
	}
	song.Spec.Layers = song.Spec.KeptLayers()
	return song
}

func layerIn(song *recording.Song, id string) *recording.Layer {
	at := slices.IndexFunc(song.Spec.Layers, func(l recording.Layer) bool { return l.ID == id })
	if at < 0 {
		return nil
	}
	return &song.Spec.Layers[at]
}

// sounds reports whether a layer has a take that isn't thrown away.
func sounds(song *recording.Song, layer recording.Layer) bool {
	take := song.Take(layer.Take)
	return take != nil && !take.ThrownAway
}

// edit changes the song. Without a take, a new song has nothing worth writing. A
// change of an old session waits until its inputs are known (write), because the
// Song would have no layers.
func (s *openedSong) edit(f facts, changed songEdit) {
	if s.fresh {
		changed(&s.base.Spec)
		return
	}
	s.waiting = append(s.waiting, lateEdit{change: changed, until: f.now.Add(editTime)})
}

func (s *openedSong) editTake(changed songEdit) {
	s.fresh = false
	s.waiting = append(s.waiting, lateEdit{change: changed, take: true})
}

// refresh takes a newer Song from the watch. A generation counts the changes of
// the spec, so an older one is from before a write of ours.
func (s *openedSong) refresh(f facts) {
	if s.session != nil {
		s.fill(f)
	}
	defer s.settleRows(s.heardSong())
	if f.room.keepsFor(s.name) {
		s.asked = time.Time{}
	}
	at := slices.IndexFunc(f.songs, func(song recording.Song) bool {
		return song.Metadata.Name == s.name && (!s.known || song.Metadata.UID == s.base.Metadata.UID)
	})
	switch {
	case at >= 0 && !s.known && s.sent == 0:
		// The answer to our create was lost, or the watch showed the Recording of a
		// song before the Song.
		s.known, s.fresh = true, false
		s.accept(f.songs[at])
	case at >= 0 && s.known:
		s.seen = true
		s.accept(f.songs[at])
	case at < 0 && s.seen && !f.noSongs:
		s.gone()
	}
}

func (s *openedSong) accept(next recording.Song) {
	if next.Metadata.Generation < s.base.Metadata.Generation && next.Metadata.UID == s.base.Metadata.UID {
		return
	}
	known := s.base.Status.Recordings
	s.base = *copyOf(next)
	// The operator writes the status after the spec.
	for _, held := range known {
		if s.base.Recording(held.UID) == nil {
			s.base.Status.Recordings = append(slices.Clone(s.base.Status.Recordings), held)
		}
	}
}

// gone keeps the page after somebody deleted the Song. The next take creates it
// again, because no take may be lost.
func (s *openedSong) gone() {
	s.known, s.seen = false, false
	s.base.Metadata.UID, s.base.Metadata.Generation = "", 0
}

// write sends the oldest changes that no answer has. The takes are in a write of
// their own, because only they count for as long as it takes.
func (s *openedSong) write(p *pages, f facts) {
	if s.sent > 0 || f.now.Before(s.retryAt) || s.session != nil {
		return
	}
	s.waiting = slices.DeleteFunc(s.waiting, func(l lateEdit) bool { return !l.take && f.now.After(l.until) })
	if len(s.waiting) == 0 {
		return
	}
	first := s.waiting[0]
	next := writeSong{Until: first.until}
	if s.known {
		var edits []songEdit
		for _, late := range s.waiting {
			if late.take != first.take {
				break
			}
			edits = append(edits, late.change)
			next.Until = late.until
		}
		s.sent = len(edits)
		next.Name, next.UID, next.Change = s.name, s.base.Metadata.UID, change(edits)
	} else {
		s.sent = len(s.waiting)
		if slices.ContainsFunc(s.waiting, func(l lateEdit) bool { return l.take }) {
			next.Until = time.Time{}
		}
		next.Create = s.view()
		next.Create.Metadata = recording.Metadata{Name: s.name, Namespace: s.base.Metadata.Namespace}
		next.Create.Status = recording.SongStatus{}
	}
	s.writing = p.number(f)
	next.ID = s.writing
	p.do(next)
}

// answer takes what became of a write.
func (p *pages) answer(f facts, a songAnswer) []effect {
	songs := slices.Clone(p.leaving)
	if p.song != nil {
		songs = append(songs, p.song)
	}
	for _, s := range songs {
		if s.sent == 0 || s.writing != a.ID {
			continue
		}
		done := s.waiting[:s.sent]
		s.waiting = slices.Clone(s.waiting[s.sent:])
		s.sent = 0
		if a.Song != nil {
			s.known = true
			s.accept(*a.Song)
			continue
		}
		if a.Gone {
			s.gone()
		}
		s.retryAt = f.now.Add(editTime)
		takes := slices.DeleteFunc(slices.Clone(done), func(l lateEdit) bool { return !l.take })
		s.waiting = append(takes, s.waiting...)
		if a.Complaint != "" {
			p.complain(f, a.Complaint)
		}
	}
	return p.settle(f)
}
