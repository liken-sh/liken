package main

// The rows of a song: the click, the layers, and the layer that somebody would
// record next.

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func digits(number int64) string { return strconv.FormatInt(number, 10) }

func takeWords(number int) string { return "take " + strconv.Itoa(number) }

// clickRow is lit only when the keys can do something with it, as every row. It
// never says muted during a count-in, because people hear those clicks.
func (p *pages) clickRow(f facts, song *recording.Song, actions map[string]action) picturedRow {
	s := p.song
	row := picturedRow{Kind: rowClick, Name: "click", Lit: s.lit == litClick && !p.deaf(f)}
	if actions["c"] != nil {
		row.Cap = "C"
	}
	click, grid := song.Spec.Click, song.Spec.PlayedTo()
	switch {
	case len(s.taps) == 1 && s.tapping(f.now) && !s.taking():
		row.Print = []string{"tap again"}
	case click == nil:
		row.Print, row.Dim = []string{"no tempo"}, true
	case grid != nil && grid.BeatsPerMinute != click.BeatsPerMinute:
		row.Print = []string{tempoWords(click.BeatsPerMinute) + " bpm", "recorded at " + tempoWords(grid.BeatsPerMinute)}
	default:
		row.Print = []string{tempoWords(click.BeatsPerMinute) + " bpm", meterWords(click)}
	}
	counting := s.taking() && s.run.counted && !s.run.inside
	row.Muted = click != nil && click.Muted && !counting
	return row
}

func tempoWords(beatsPerMinute float64) string {
	return strconv.FormatFloat(beatsPerMinute, 'f', -1, 64)
}

func meterWords(click *recording.Click) string { return fmt.Sprintf("%d/%d", click.Beats, click.Unit) }

func (p *pages) layerRow(f facts, song *recording.Song, layer recording.Layer, index int, actions map[string]action) picturedRow {
	s := p.song
	row := picturedRow{Kind: rowLayer, Name: layer.Name, Wave: s.waveOf(song, layer), Lit: s.lit == layer.ID && !p.deaf(f)}
	if slices.Contains(p.digits(f), index) {
		row.Cap = digitCap(index)
	}
	if s.taking() && s.run.layer == layer.ID {
		return p.replacedRow(f, song, row)
	}
	take := song.Take(layer.Take)
	audible := sounds(song, layer) && !layer.Deleted
	row.Deleted = layer.Deleted
	row.Dim = !audible || !s.hears(song, layer) || p.deaf(f)
	if take == nil {
		return row
	}
	row.ThrownAway = take.ThrownAway
	if audible {
		row.Muted, row.Soloed = layer.Muted, layer.Soloed || s.joined[layer.ID] && s.solos(song)
	}
	add := func(works bool, print string) {
		if works {
			row.Print = append(row.Print, print)
		}
	}
	add(f.printOf(take.Inputs) != "", f.printOf(take.Inputs))
	settled := row.Lit && !s.taking() && s.pending == nil
	others := slices.DeleteFunc(s.played[take.ID].all(), func(name string) bool {
		row := f.row(name)
		return row == nil || slices.ContainsFunc(take.Inputs, row.has)
	})
	for _, name := range others {
		add(row.Lit, "also "+name)
	}
	add(s.misses(f, layer.ID), "files missing")
	begins := seconds(take.At, song)
	add(begins < -.25, "from −"+playingTime(math.Ceil(-begins)))
	takes := len(takesOf(song, layer.ID))
	switch {
	case takes > 1 && settled:
		add(true, fmt.Sprintf("%s of %d", takeWords(take.Number), lastNumber(song, layer.ID)))
	case takes > 1:
		add(true, takeWords(take.Number))
	}
	if settled && actions["i"] != nil {
		row.Caps = append(row.Caps, "I")
	}
	if settled && actions["t"] != nil {
		row.Caps = append(row.Caps, "T")
	}
	return row
}

// misses reports whether the player can't find all files of a layer.
func (s *openedSong) misses(f facts, layer string) bool {
	return f.player != nil && f.player.Song == s.key && slices.ContainsFunc(f.player.Missing, func(m playerMissing) bool { return m.Layer == layer })
}

// replacedRow is the row of a layer whose next take somebody plays.
func (p *pages) replacedRow(f facts, song *recording.Song, row picturedRow) picturedRow {
	p.live(f, song, &row, p.song.run)
	return row
}

// live fills in what somebody plays now.
func (p *pages) live(f facts, song *recording.Song, row *picturedRow, job *run) {
	s := p.song
	names, also := job.played(f, job.current())
	tracks := job.tracks(f, names)
	if len(names) == 0 && len(job.inputs) == 0 {
		tracks = nil
	}
	if print := f.printOf(tracks); print != "" {
		row.Print = append(row.Print, print)
	}
	for _, name := range also {
		if job.inside {
			row.Print = append(row.Print, "also "+name)
		}
	}
	if job.number > 1 {
		row.Print = append(row.Print, takeWords(job.number))
	}
	row.Tracks = slices.DeleteFunc(slices.Clone(tracks), func(name string) bool {
		return !slices.ContainsFunc(f.inputs, func(r inputRow) bool { return r.has(name) })
	})
	row.Muted = mixerMutes(f, names)
	row.Soloed = job.soloed || s.joined[job.layer] && s.solos(song)
	if held := layerIn(song, job.layer); held != nil {
		row.Soloed = row.Soloed || held.Soloed
	}
	if job.inside {
		row.TakeFrom = new(seconds(job.at, song))
	}
}

// mixerMutes reports whether the mixer mutes all of some inputs.
func mixerMutes(f facts, names []string) bool {
	muted := len(names) > 0
	for _, name := range names {
		row := f.row(name)
		muted = muted && row != nil && row.muted()
	}
	return muted
}

// freshRow is the layer that somebody would record next. job is nil between the
// takes.
func (p *pages) freshRow(f facts, song *recording.Song, job *run) picturedRow {
	row := picturedRow{Kind: rowNew, Name: p.freshName(f, song), Lit: p.song.lit == litNew}
	if job != nil {
		p.live(f, song, &row, job)
		return row
	}
	if heard := f.row(p.heard); heard != nil {
		row.Print, row.Tracks, row.Muted = []string{heard.print()}, heard.names(), heard.muted()
	}
	return row
}
