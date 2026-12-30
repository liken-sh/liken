package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// withFlags is a song from before the sections had their name.
func withFlags(layers ...string) recording.Song {
	song := withChorus(layers...)
	song.Spec.Sections, song.Spec.Flags = nil, song.Spec.Sections
	return song
}

func TestASongWithTheOldNameOfItsSections(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		keys  []string
		want  string
		flags int
	}{
		{"nobody changes a section", []string{"shift+right", "m"}, "start 0.0, chorus 24.0, 0:47 47.4 at 24.0", 1},
		{"another section", []string{"right", "f"}, "start 0.0, B 2.4, chorus 24.0, 0:47 47.4 at 2.4", 0},
		{"another name", []string{"shift+right", "f"}, "start 0.0, bridge 24.0, 0:47 47.4 at 24.0", 0},
		{"the only section goes", []string{"shift+right", "shift+f"}, "start 0.0, 0:47 47.4 at 24.0", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withFlags("guitar"))
			e.key(c.keys...)
			if got := e.sections(); got != c.want {
				t.Errorf("the places are\n%s\nwant\n%s", got, c.want)
			}
			if got := len(e.song().Spec.Flags); got != c.flags {
				t.Errorf("the Song has %d sections under the old name, want %d", got, c.flags)
			}
		})
	}
}

// A merge patch keeps a field that it doesn't name.
func TestTheOldNameOfTheSectionsIsGoneAfterAnEdit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		song := aNewSong()
		song.Spec.Flags = []recording.Section{{Letter: "A", Name: "chorus", At: 960_000}}
		d.create(song)
		d.edit(addSection(recording.Section{Letter: "B", At: 1_440_000}))
		synctest.Wait()
		if got := d.stored(t).Spec; len(got.Sections) != 2 || got.Sections[0].Name != "chorus" || got.Flags != nil {
			t.Errorf("the API server has the sections %+v and %+v, want both under the new name", got.Sections, got.Flags)
		}
	})
}

func TestASessionFileHasTheSectionsUnderTheirNewName(t *testing.T) {
	t.Parallel()
	song := withFlags("guitar")
	if got := songInSession(&song, "earlier-uid").Sections; len(got) != 1 || got[0].Name != "chorus" {
		t.Errorf("the file has %+v, want the chorus", got)
	}
}
