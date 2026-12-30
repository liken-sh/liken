package main

import (
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// Somebody names a new layer with kubectl while its first take goes on.
func TestTheEndOfAFirstTakeLeavesAName(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, written, want string }{
		{"a name from a person", "the riff", "the riff"},
		{"the name of its input", "", "bass"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			e.key("space")
			e.until(0)
			e.loud["bass"] = -20
			e.wait(3 * time.Second)
			if c.written != "" {
				newer := copyOf(e.f.songs[0])
				newer.Spec.Layers[1].Name = c.written
				newer.Metadata.Generation++
				e.f.songs = []recording.Song{*newer}
			}
			e.wait(2 * time.Second)
			e.key("space")
			e.wait(time.Second)
			if got := e.song().Spec.Layers[1].Name; got != c.want {
				t.Errorf("the layer is %q, want %q", got, c.want)
			}
		})
	}
}

// The day of the evening is not always the day on which somebody made the Song.
func TestTheDateOfASong(t *testing.T) {
	t.Parallel()
	early, late := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC), time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC)
	entries := func(at ...*time.Time) []recording.SongRecording {
		var held []recording.SongRecording
		for _, each := range at {
			held = append(held, recording.SongRecording{UID: "a", StartedAt: each})
		}
		return held
	}
	cases := []struct {
		name, title string
		held        []recording.SongRecording
		want        string
	}{
		{"no Recording yet", "Harbor Lights", nil, "Harbor Lights, 21 December"},
		{"an old session", "Harbor Lights", entries(&early), "Harbor Lights, 3 December"},
		{"two evenings", "Harbor Lights", entries(&late, &early), "Harbor Lights, 3 December"},
		{"a Recording without audio", "Harbor Lights", entries(nil), "Harbor Lights, 21 December"},
		{"no name", "", entries(&early), "3 December"},
		{"the date that control once wrote as a title", "3 December", entries(&early), "3 December"},
		{"another date as a title", "24 December", entries(&early), "24 December, 3 December"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := withChorus("guitar")
			song.Spec.Title, song.Status.Recordings = c.title, c.held
			e := opened(t, song)
			page, _ := e.p.draw(e.f)
			if got := page.Header.Fact; got != c.want {
				t.Errorf("the header says %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheListIsInTheOrderOfTheDates(t *testing.T) {
	t.Parallel()
	e := songsOfTheWeek(t)
	e.f.songs[0].Status.Recordings[0].StartedAt = new(time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC))
	page, _ := e.p.draw(e.f)
	if last := page.Rows[len(page.Rows)-1]; last.Name != "Harbor Lights" || last.Print[1] != "1 December" {
		t.Errorf("the last row is %+v, want the song of the oldest evening", last)
	}
}
