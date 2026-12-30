package recording

import (
	"testing"
	"time"
)

// twoLayers has a layer of 10 seconds and one of 20.
func twoLayers() Song {
	short, long := attempt("t1", 0, 10, 0, ""), attempt("t2", 0, 20, 0, "")
	return Song{Spec: SongSpec{
		SampleRate: second, Click: counted(120, 4, 4, 1), Grid: &Grid{BeatsPerMinute: 100},
		Layers: []Layer{{ID: "a", Take: "t1"}, {ID: "b", Take: "t2"}}, Takes: []Take{short, long},
	}}
}

func TestASongWithDeletedLayers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		deleted [2]bool
		layers  int
		seconds float64
		played  bool
	}{
		{"none", [2]bool{}, 2, 20, true},
		{"the long one", [2]bool{false, true}, 1, 10, true},
		{"both", [2]bool{true, true}, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := twoLayers()
			for index := range s.Spec.Layers {
				s.Spec.Layers[index].Deleted = c.deleted[index]
			}
			if got := len(s.Spec.KeptLayers()); got != c.layers {
				t.Errorf("%d layers are left, want %d", got, c.layers)
			}
			if got := s.Length(); got != frames(c.seconds) {
				t.Errorf("the song ends at %d, want %d", got, frames(c.seconds))
			}
			if got := s.Spec.PlayedTo() != nil; got != c.played {
				t.Errorf("the song has a tempo of its layers: %v, want %v", got, c.played)
			}
			if _, has := s.Bars(); !has {
				t.Error("the song has no bars, and its click has a tempo")
			}
			if len(s.Spec.Layers) != 2 {
				t.Error("a layer is gone from the Song")
			}
		})
	}
}

func TestTheDateOfASong(t *testing.T) {
	t.Parallel()
	first, made := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC), time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		song Song
		want time.Time
	}{
		{"nobody wrote it", Song{}, time.Time{}},
		{"no Recording", Song{Metadata: Metadata{CreationTimestamp: &made}}, made},
		{"an old session", Song{Metadata: Metadata{CreationTimestamp: &made}, Status: SongStatus{Recordings: []SongRecording{{StartedAt: &first}}}}, first},
		{"one without audio", Song{Metadata: Metadata{CreationTimestamp: &made}, Status: SongStatus{Recordings: []SongRecording{{}}}}, made},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.song.Date(); !got.Equal(c.want) {
				t.Errorf("the date is %v, want %v", got, c.want)
			}
		})
	}
}
