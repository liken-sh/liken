package recording

import (
	"testing"
	"time"
)

// The length of a take in the session file.
func TestATakeWithoutAnEndStopsAtTheNextOneOrWithItsRecording(t *testing.T) {
	t.Parallel()
	const reel = "5b0e"
	take := func(id, recording string, from int64) Take {
		return Take{ID: id, Recording: TakeRecording{UID: recording}, From: from}
	}
	first, next, elsewhere := take("t1", reel, 10), take("t2", reel, 40), take("t3", "77aa", 15)
	ended := first
	ended.Frames = new(int64(7))
	cases := []struct {
		name   string
		frames int64
		takes  []Take
		want   int64
		known  bool
	}{
		{"its own end", 25, []Take{ended, next}, 17, true},
		{"nobody knows the end", 0, []Take{first, elsewhere}, 0, false},
		{"the next take", 0, []Take{first, next, elsewhere}, 40, true},
		{"the end of the Recording", 25, []Take{first, elsewhere}, 25, true},
		{"both", 90, []Take{first, next}, 40, true},
		{"a Recording that lost the take", 5, []Take{first}, 10, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := &Song{Spec: SongSpec{Takes: c.takes}, Status: SongStatus{Recordings: []SongRecording{{UID: reel, Frames: c.frames}}}}
			if end, known := song.End(&c.takes[0]); known != c.known || known && end != c.want {
				t.Errorf("the take ends at %d (%t), want %d (%t)", end, known, c.want, c.known)
			}
		})
	}
}

func TestTheTempoOfASongIsTheOneOfItsLayers(t *testing.T) {
	t.Parallel()
	song := SongSpec{Grid: &Grid{BeatsPerMinute: 100}, Layers: []Layer{{ID: "a"}, {ID: "b", Deleted: true}}}
	if got := song.KeptLayers(); len(got) != 1 || got[0].ID != "a" || song.PlayedTo() == nil {
		t.Errorf("the layers %+v are left with the tempo %+v, want the first one and its tempo", got, song.PlayedTo())
	}
	song.Layers[0].Deleted = true
	if got := song.PlayedTo(); got != nil || len(song.Layers) != 2 {
		t.Errorf("without a layer the tempo is %+v, want none", got)
	}
}

func TestLayersNeedAScreenAndAPlayback(t *testing.T) {
	t.Parallel()
	layers, screen := &Layers{Playback: "computer"}, &Screen{}
	cases := []struct {
		name string
		spec RecorderSpec
		want *Layers
	}{
		{"both", RecorderSpec{Screen: screen, Layers: layers}, layers},
		{"no screen", RecorderSpec{Layers: layers}, nil},
		{"no playback", RecorderSpec{Screen: screen, Layers: &Layers{}}, nil},
		{"no layers", RecorderSpec{Screen: screen}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.spec.PlaysLayers(); got != c.want {
				t.Errorf("the layers are %v, want %v", got, c.want)
			}
		})
	}
}

func TestTheRoundTripIsKnownOnceSomebodyMeasuredIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		written string
		want    time.Duration
		known   bool
	}{{"6.08ms", 6080 * time.Microsecond, true}, {"0ms", 0, true}, {"", 0, false}}
	for _, c := range cases {
		t.Run(c.written, func(t *testing.T) {
			if got, known := (Layers{RoundTrip: c.written}).Late(); got != c.want || known != c.known {
				t.Errorf("it is %v (%t), want %v (%t)", got, known, c.want, c.known)
			}
		})
	}
}
