package main

// The page as the screen gets it (screen/README.md, The page and its keys).

import (
	"math"
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// shortestChart is how much of a song the chart shows at least, in seconds.
const shortestChart = 60

// draw returns the page, and the message for the foot. An empty message leaves
// the one of the room.
func (p *pages) draw(f facts) (*picturedPage, string) {
	page, message := p.drawOpen(f)
	if page != nil && p.field == nil {
		// Nobody types with a pad.
		p.showPads(f, page)
	}
	return page, message
}

func (p *pages) drawOpen(f facts) (*picturedPage, string) {
	message := f.unwritten
	if f.now.Before(p.complaintUntil) && p.complaint != "" {
		message = p.complaint
	}
	switch {
	case p.song != nil:
		if p.deaf(f) {
			message = "You can't hear the layers. " + p.whyDeaf(f)
		}
		if s := p.song; s.taking() && s.run.alone && (f.player != nil || f.now.Sub(s.run.said) >= lostPatience) {
			message = "Still recording, but you can't hear the layers. " + p.whyDeaf(f)
		}
		if message == "" && p.song.session != nil {
			message = f.noSounds
		}
		if s := p.song; message == "" && s.silent && s.fresh && s.base.Spec.Title != "" {
			message = "Nothing was heard in this session. Its name is saved with your next take"
		}
		return p.drawSong(f), message
	case p.open == pageSongs:
		return p.drawSongs(f), message
	}
	return p.drawMain(f), message
}

func (p *pages) whyDeaf(f facts) string {
	switch {
	case f.player != nil && f.player.Message != "":
		return f.player.Message
	case f.noPlayer != "":
		return f.noPlayer
	}
	return "The player isn't responding"
}

func (page *picturedPage) hint(works bool, keys, does string) {
	if works {
		page.Foot = append(page.Foot, picturedHint{Keys: keys, Does: does})
	}
}

// keyWords is what the help says about a key. key is its name in actions, or empty
// for one that isn't there. shown is what the help prints.
type keyWords struct{ key, shown, does string }

// explain puts the list of the keys that work now in the place of the rows.
func (page *picturedPage) explain(f facts, actions map[string]action, list []keyWords) {
	page.Help = []picturedHint{}
	for _, each := range list {
		if each.key == "" || actions[each.key] != nil {
			page.Help = append(page.Help, picturedHint{each.shown, each.does, padWords(f.recorder, each.shown)})
		}
	}
	page.Foot = []picturedHint{{Keys: "esc", Does: "close"}, {Keys: "/", Does: "close"}}
}

func (p *pages) drawSong(f facts) *picturedPage {
	s := p.song
	song := s.heardSong()
	actions := p.songActions(f)
	page := &picturedPage{Name: pageSong, Header: p.header(f, song, actions), Taking: s.taking() && s.run.inside, Foot: []picturedHint{}}
	from, chords := song.Chords(f.hasChordTrack, func(take *recording.Take) bool { return f.hearing[take.ID] })
	page.Rows = append(page.Rows, p.clickRow(f, song, actions))
	for index, layer := range s.shownLayers() {
		row := p.layerRow(f, song, layer, index, actions)
		if chords != nil && layer.ID == from.ID {
			row.Print = slices.Insert(row.Print, 0, "chords")
		}
		p.typed(&row, layer.ID)
		page.Rows = append(page.Rows, row)
	}
	if job := s.playing(); job == nil || job.fresh {
		page.Rows = append(page.Rows, p.freshRow(f, song, job))
	}
	page.Chart = s.chart(f, song)
	for _, chord := range chords {
		page.Chart.Chords = append(page.Chart.Chords, picturedSongChord{seconds(chord.At, song), seconds(chord.End, song), chord.Name})
	}
	page.Count = s.count(f, song)
	if p.field != nil {
		p.fieldFoot(page)
		return page
	}
	p.songFoot(f, page, song, actions)
	if p.help {
		page.explain(f, p.closedActions(f), p.songHelp(f, song))
	}
	return page
}

func (p *pages) header(f facts, song *recording.Song, actions map[string]action) *picturedHeader {
	s := p.song
	if p.field != nil {
		return fieldHeader()
	}
	head := &picturedHeader{State: "Ready"}
	job := s.playing()
	switch {
	case s.taking() && s.run.inside:
		head.State = "Recording"
	case s.taking() && s.run.counted:
		head.State = "Count-in"
	case s.taking():
		head.State = "Lead-in"
	case s.pending != nil, !s.begins.IsZero():
		head.State = "Starting"
	case s.run != nil:
		head.State = "Listening"
	case p.savesRoom(f) && f.room.state == stateStarting:
		head.State = "Starting"
	case p.savesRoom(f):
		head.State = "Between takes"
	}
	switch {
	case p.note != "":
		head.Fact = p.note
	case s.taking() && s.run.over > 0 && s.position(f) >= s.run.over:
		// People go on after the last layer, and wonder why it is silent.
		end := float64(s.run.over) / float64(song.Spec.SampleRate)
		head.Fact, head.Quiet = "your layers end at "+playingTime(end), true
	case job != nil:
		head.Fact = p.jobName(f, song, job) + ", " + takeWords(job.number)
	case s.session != nil && len(s.waiting) > 0 && f.noSounds != "":
		// The foot says why.
		head.Fact = "Not saved"
	case s.session != nil && len(s.waiting) > 0:
		head.Fact = "Not saved yet: looking for the inputs"
	case s.session != nil:
		head.Fact, head.Quiet = "looking for the inputs with sound", true
	case s.silent && s.fresh:
		head.Fact, head.Quiet = "nothing was heard in this session", true
	default:
		head.Fact, head.Quiet = titleOf(f, song), true
	}
	if actions["space"] != nil {
		head.Action = p.spaceWords(song)
	}
	return head
}

// titleOf returns the name and the date of a song, or its date alone.
func titleOf(f facts, song *recording.Song) string {
	at := song.Date()
	if at.IsZero() {
		at = f.now
	}
	if name := nameOf(f, song); name != "" {
		return name + ", " + f.date(at)
	}
	return f.date(at)
}

// jobName returns the name of the layer that somebody plays. While the recorder
// starts, nobody has played anything for a new one.
func (p *pages) jobName(f facts, song *recording.Song, job *run) string {
	if held := layerIn(song, job.layer); held != nil && !job.fresh {
		return held.Name
	}
	if p.song.pending != nil {
		return "new layer"
	}
	return p.freshName(f, song)
}

// freshName returns the name that the new layer would get now.
func (p *pages) freshName(f facts, song *recording.Song) string {
	rows := p.newRow(f)
	if len(rows) == 0 {
		return "new layer"
	}
	var names []string
	for _, row := range rows {
		names = append(names, row.name)
	}
	return layerName(song, f.inputOf(f.tracksOfRows(names)), "")
}

func (p *pages) spaceWords(song *recording.Song) string {
	s := p.song
	switch {
	case s.pending != nil, !s.begins.IsZero(), s.taking() && !s.run.inside && !s.run.sounded(s.run.early):
		return "cancel"
	case s.run != nil:
		return "stop"
	case len(song.Spec.Layers) == 0 && s.fresh:
		return "record a new song"
	case s.place > 0:
		return "record a new layer from " + placeWords(song, s.place)
	}
	return "record a new layer"
}

// placeWords returns the section at a place, or its bar, or its time.
func placeWords(song *recording.Song, place int64) string {
	for _, stop := range stopsOf(song) {
		if near(stop.at, place, song.Spec.SampleRate/10) {
			return stop.label
		}
	}
	if bars, has := song.Bars(); has {
		if number, on := bars.Nearest(place); on {
			return "bar " + digits(number+1)
		}
	}
	return playingTime(seconds(place, song))
}

func seconds(frames int64, song *recording.Song) float64 {
	return float64(frames) / float64(max(song.Spec.SampleRate, 1))
}

// chart shows the whole song, and gets wider when a take goes past its end.
func (s *openedSong) chart(f facts, song *recording.Song) *picturedChart {
	position := s.position(f)
	chart := &picturedChart{
		To: shortestChart, SampleRate: song.Spec.SampleRate, Position: seconds(position, song), Place: seconds(s.place, song),
		Runs: s.run != nil, Places: []picturedPlace{},
	}
	for needed := seconds(max(song.Length(), position), song); chart.To < needed; {
		chart.To *= 2
	}
	stops := stopsOf(song)
	for _, stop := range stops {
		chart.Places = append(chart.Places, picturedPlace{At: seconds(stop.at, song), Label: stop.label})
	}
	if s.run != nil && song.Length() == 0 {
		if len(stops) == 0 {
			chart.Places = append(chart.Places, picturedPlace{Label: "start"})
		}
		chart.Places = append(chart.Places, picturedPlace{At: chart.To, Label: playingTime(chart.To)})
	}
	if bars, has := song.Bars(); has {
		chart.Bars = &picturedBars{Seconds: seconds(bars.Line(1), song)}
	}
	return chart
}

// earlyBeat is how much of a beat the number comes before it.
const earlyBeat = .02

// count returns the number before a take: the beat, or the seconds that are left.
func (s *openedSong) count(f facts, song *recording.Song) *picturedCount {
	if !s.taking() || s.run.inside {
		return nil
	}
	r, position := s.run, s.position(f)
	if !r.counted {
		left := max(1, int(math.Ceil(seconds(r.at-position, song)-.02)))
		if left == 1 {
			return &picturedCount{Number: 1, Words: "second"}
		}
		return &picturedCount{Number: left, Words: "seconds"}
	}
	click := song.Spec.Click
	beat := float64(song.Spec.SampleRate) * 60 / click.BeatsPerMinute
	beatOf := func(place int64) float64 { return float64(place-r.beatOne) / beat }
	last := int(math.Ceil(beatOf(r.at)-.01)) - 1
	now := min(last, max(int(math.Floor(beatOf(position)+earlyBeat)), int(math.Round(beatOf(r.from)))))
	bar := int(math.Floor(float64(now) / float64(click.Beats)))
	left := int(math.Ceil(beatOf(r.at)/float64(click.Beats)-1e-6)) - bar
	count := &picturedCount{Number: (now%click.Beats+click.Beats)%click.Beats + 1, Words: "last bar"}
	if left > 1 {
		count.Words, count.Dim = digits(int64(left))+" bars", true
	}
	return count
}
