package main

// The list of the songs and of the sessions that a person can go on with.

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// shownSessions is how many sessions the list has.
const shownSessions = 8

// songChoice is one row of the list. The new song has no uid.
type songChoice struct {
	uid     string
	at      time.Time
	song    *recording.Song
	session *recording.Recording
}

// openSessions returns the sessions that can become a song: they are over, their
// sound is in the archive, and no song has them. all has the ones of one Recorder. A
// song that began as a session has its name.
func openSessions(all []recording.Recording, songs []recording.Song) []recording.Recording {
	used, named := map[string]bool{}, map[string]bool{}
	for _, song := range songs {
		named[song.Metadata.Name] = true
		for _, take := range song.Spec.Takes {
			used[take.Recording.UID] = true
		}
	}
	var out []recording.Recording
	for _, each := range all {
		if each.Spec.Song == "" && !each.Active() && !used[each.Metadata.UID] && !named[each.Metadata.Name] && inArchive(&each) && !recordedNothing(&each) {
			out = append(out, each)
		}
	}
	slices.SortStableFunc(out, func(a, b recording.Recording) int { return bornAt(b.Metadata).Compare(bornAt(a.Metadata)) })
	return out[:min(len(out), shownSessions)]
}

// startOf returns when a session began.
func startOf(session recording.Recording) time.Time {
	if session.Status.StartedAt != nil {
		return *session.Status.StartedAt
	}
	return bornAt(session.Metadata)
}

func bornAt(m recording.Metadata) time.Time {
	if m.CreationTimestamp == nil {
		return time.Time{}
	}
	return *m.CreationTimestamp
}

// choices returns the rows, the newest first after the new song. A song has the
// changes of this page that nobody has written yet.
func (p *pages) choices(f facts) []songChoice {
	list := []songChoice{{}}
	for _, song := range f.songs {
		for _, closed := range p.leaving {
			if closed.known && closed.base.Metadata.UID == song.Metadata.UID {
				song = *copyOf(song)
				change(closed.edits())(&song.Spec)
			}
		}
		list = append(list, songChoice{uid: song.Metadata.UID, at: song.Date(), song: &song})
	}
	for _, session := range f.sessions {
		list = append(list, songChoice{uid: session.Metadata.UID, at: startOf(session), session: &session})
	}
	slices.SortStableFunc(list[1:], func(a, b songChoice) int {
		return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.uid, b.uid))
	})
	return list
}

// openSongs lights the newest one from today, because somebody most likely goes
// on with it.
func (p *pages) openSongs(f facts, _ keyPress) {
	p.open, p.choice = pageSongs, ""
	if list := p.choices(f); len(list) > 1 && f.date(list[1].at) == f.date(f.now) {
		p.choice = list[1].uid
	}
}

func (p *pages) chosen(list []songChoice) int {
	return max(0, slices.IndexFunc(list, func(c songChoice) bool { return c.uid == p.choice }))
}

func (p *pages) songsActions(f facts) map[string]action {
	choose := func(by int) action {
		return func(f facts, _ keyPress) {
			list := p.choices(f)
			p.choice = list[min(max(p.chosen(list)+by, 0), len(list)-1)].uid
		}
	}
	actions := map[string]action{
		"up": choose(-1), "down": choose(1), "/": p.toggleHelp,
		"enter": func(f facts, _ keyPress) { p.openChoice(f) },
		"esc": func(f facts, k keyPress) {
			if p.help {
				p.toggleHelp(f, k)
				return
			}
			p.open = pageMain
		},
	}
	list := p.choices(f)
	if chosen := list[p.chosen(list)]; chosen.uid != "" {
		actions["n"] = func(f facts, _ keyPress) {
			name := ""
			if chosen.song != nil {
				name = nameOf(f, chosen.song)
			}
			p.openField(f, chosen.uid, name)
		}
	}
	if f.room.free() {
		actions["space"] = func(f facts, _ keyPress) {
			p.openChoice(f)
			p.deafUntil = f.now.Add(twicePressed)
			p.record(f, "")
		}
	}
	return actions
}

func (p *pages) openChoice(f facts) {
	list := p.choices(f)
	chosen := list[p.chosen(list)]
	switch {
	case chosen.song != nil:
		p.openSong(f, *chosen.song)
	case chosen.session != nil:
		p.openSession(f, *chosen.session)
	default:
		p.openSong(f, freshSong(f, sessionName(f.recorder, f.now)))
	}
}

func (p *pages) drawSongs(f facts) *picturedPage {
	actions := p.songsActions(f)
	page := &picturedPage{Name: pageSongs, Header: &picturedHeader{State: "Songs"}, Rows: []picturedRow{}, Foot: []picturedHint{}}
	list := p.choices(f)
	lit := p.chosen(list)
	if actions["space"] != nil {
		page.Header.Action = "record a new layer"
		if lit == 0 {
			page.Header.Action = "record a new song"
		}
	}
	for index, choice := range list {
		row := choice.draw(f)
		row.Lit = index == lit
		if choice.uid != "" {
			p.typed(&row, choice.uid)
		}
		page.Rows = append(page.Rows, row)
	}
	if p.field != nil {
		page.Header = fieldHeader()
		p.fieldFoot(page)
		return page
	}
	page.hint(true, "enter", "open")
	page.hint(true, "↑ ↓", "choose")
	page.hint(actions["n"] != nil, "n", "name")
	page.hint(true, "esc", "live view")
	page.hint(true, "/", "keys")
	if p.help {
		page.explain(f, actions, []keyWords{
			{"enter", "enter", "open the selected song or session"}, {"space", "space", "open it and record a new layer"},
			{"up", "↑ ↓", "select another"}, {"n", "n", "name the selected song or session"}, {"esc", "esc", "back to the live view"},
		})
	}
	return page
}

func (c songChoice) draw(f facts) picturedRow {
	switch {
	case c.song != nil:
		length := playingTime(float64(c.song.Length()) / float64(max(c.song.Spec.SampleRate, 1)))
		row := picturedRow{Kind: rowSong, Name: nameOf(f, c.song), Print: []string{length, f.date(c.at)}, Note: layersWords(len(c.song.Spec.KeptLayers()))}
		if row.Name == "" {
			row.Name, row.Print = f.date(c.at), []string{length}
		}
		return row
	case c.session != nil:
		row := picturedRow{Kind: rowSession, Name: f.date(c.at)}
		if length, err := time.ParseDuration(c.session.Status.Length); err == nil {
			row.Print = []string{playingTime(length.Seconds())}
		}
		return row
	}
	return picturedRow{Kind: rowNew, Name: "new song"}
}

func layersWords(count int) string {
	switch count {
	case 0:
		return "no layers"
	case 1:
		return "1 layer"
	}
	return fmt.Sprintf("%d layers", count)
}

// nameOf returns the name that a person gave a song, or an empty text. This program
// once wrote the date of a session into the title, and that is no name.
func nameOf(f facts, song *recording.Song) string {
	if song.Spec.Title == f.date(song.Date()) {
		return ""
	}
	return song.Spec.Title
}

// playingTime returns a length such as 0:47 or 1:12:40. A second counts when it
// is over.
func playingTime(seconds float64) string {
	whole := int(max(seconds, 0))
	if whole >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", whole/3600, whole/60%60, whole%60)
	}
	return fmt.Sprintf("%d:%02d", whole/60, whole%60)
}
