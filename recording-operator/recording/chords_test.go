package recording

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// chordsAt has a chord in each second of the files from a place on. A dot is silence, and a
// question mark a chord without a sure name.
func chordsAt(take string, from int64, names string) TakeChords {
	found := TakeChords{Take: take, Inputs: []string{map[string]string{"t1": "guitar", "t2": "piano", "t3": "guitar"}[take]}}
	for index, name := range strings.Fields(names) {
		if name != "." {
			found.Chords = append(found.Chords, TakeChord{Name: strings.Trim(name, "?"), From: from + int64(index)*100, Frames: 100})
		}
	}
	return found
}

func layerOf(id, take string) Layer { return Layer{ID: id, Name: id, Take: take} }

func takeAt(id, layer string, from, frames, at int64) Take {
	return Take{ID: id, Layer: layer, Inputs: []string{layer}, From: from, Frames: &frames, At: at}
}

// The files of a take say where its chords are, so a chord stays with its sound whatever
// becomes of the take.
func TestTheChordsOfASong(t *testing.T) {
	t.Parallel()
	guitar, piano := layerOf("guitar", "t1"), layerOf("piano", "t2")
	first, second := takeAt("t1", "guitar", 1000, 400, 0), takeAt("t2", "piano", 5000, 400, 0)
	heard := []TakeChords{chordsAt("t1", 1000, "Am F C G"), chordsAt("t2", 5000, "Am7 F C G")}
	over := func(from, at int64) Take {
		take := takeAt("t3", "guitar", from, 100, at)
		take.Over = "t1"
		return take
	}
	with := func(layer Layer, change func(*Layer)) Layer { change(&layer); return layer }
	cases := map[string]struct {
		layers []Layer
		takes  []Take
		chords []TakeChords
		want   string
	}{
		"the first layer has them": {[]Layer{guitar, piano}, []Take{first, second}, heard, "guitar: Am 0-100, F 100-200, C 200-300, G 300-400"},
		"a muted layer counts": {[]Layer{with(guitar, func(l *Layer) { l.Muted = true }), piano}, []Take{first, second}, heard,
			"guitar: Am 0-100, F 100-200, C 200-300, G 300-400"},
		"a deleted layer doesn't": {[]Layer{with(guitar, func(l *Layer) { l.Deleted = true }), piano}, []Take{first, second}, heard,
			"piano: Am7 0-100, F 100-200, C 200-300, G 300-400"},
		"a layer without chords doesn't":          {[]Layer{guitar, piano}, []Take{first, second}, []TakeChords{{Take: "t1"}, heard[1]}, "piano: Am7 0-100, F 100-200, C 200-300, G 300-400"},
		"a layer that nobody has heard yet":       {[]Layer{guitar, piano}, []Take{first, second}, heard[1:], "piano: Am7 0-100, F 100-200, C 200-300, G 300-400"},
		"an input that isn't in the list doesn't": {[]Layer{layerOf("vocal", "t1"), piano}, []Take{takeAt("t1", "vocal", 1000, 400, 0), second}, []TakeChords{func() TakeChords { sung := heard[0]; sung.Inputs = []string{"vocal"}; return sung }(), heard[1]}, "piano: Am7 0-100, F 100-200, C 200-300, G 300-400"},
		"a take from the count-in":                {[]Layer{guitar}, []Take{takeAt("t1", "guitar", 1000, 400, -100)}, heard, "guitar: Am -100-0, F 0-100, C 100-200, G 200-300"},
		"a shorter take":                          {[]Layer{guitar}, []Take{takeAt("t1", "guitar", 1050, 200, 0)}, heard, "guitar: Am 0-50, F 50-150, C 150-200"},
		"silence, and a chord nobody knows":       {[]Layer{guitar}, []Take{first}, []TakeChords{chordsAt("t1", 1000, "Am . ? G")}, "guitar: Am 0-100, ? 200-300, G 300-400"},
		"a take over a stretch":                   {[]Layer{with(guitar, func(l *Layer) { l.Take = "t3" })}, []Take{first, over(9000, 150)}, append(heard, chordsAt("t3", 9000, "E")), "guitar: Am 0-100, F 100-150, E 150-250, C 250-300, G 300-400"},
		"a take over a stretch, not heard yet":    {[]Layer{with(guitar, func(l *Layer) { l.Take = "t3" })}, []Take{first, over(9000, 150)}, heard, "guitar: Am 0-100, F 100-150, ? 150-250, C 250-300, G 300-400"},
		"a chord that goes on in the next take":   {[]Layer{with(guitar, func(l *Layer) { l.Take = "t3" })}, []Take{first, over(9000, 200)}, append(heard, chordsAt("t3", 9000, "F")), "guitar: Am 0-100, F 100-300, G 300-400"},
		"a take that somebody threw away":         {[]Layer{guitar}, []Take{func() Take { take := first; take.ThrownAway = true; return take }()}, heard, ""},
		"another input than the one that was heard": {[]Layer{guitar, piano}, []Take{func() Take { take := first; take.Inputs = []string{"bass"}; return take }(), second}, heard,
			"piano: Am7 0-100, F 100-200, C 200-300, G 300-400"},
		"one more input": {[]Layer{guitar}, []Take{func() Take { take := first; take.Inputs = []string{"talkback", "guitar"}; return take }()}, heard,
			"guitar: Am 0-100, F 100-200, C 200-300, G 300-400"},
		"nothing found": {[]Layer{guitar}, []Take{first}, nil, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			song := &Song{Spec: SongSpec{SampleRate: 100, Layers: c.layers, Takes: c.takes}, Status: SongStatus{Chords: c.chords}}
			layer, chords := song.Chords(func(tracks []string) bool { return !slices.Contains(tracks, "vocal") }, func(*Take) bool { return false })
			var all []string
			for _, each := range chords {
				if each.Name == "" {
					each.Name = "?"
				}
				all = append(all, fmt.Sprintf("%s %d-%d", each.Name, each.At, each.End))
			}
			got := layer.ID + ": " + strings.Join(all, ", ")
			if got != c.want && (c.want != "" || chords != nil) {
				t.Errorf("the chords are\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}
