package main

// The changes that the keys make to a Song. Each one sets a value and never
// flips it, because it can be made twice: on the Song that the screen shows, and
// again on a newer one after a conflict.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
)

type songEdit = func(*recording.SongSpec)

// setLayer changes a layer, unless somebody took it out of the Song.
func setLayer(id string, set func(*recording.Layer)) songEdit {
	return func(spec *recording.SongSpec) {
		if at := slices.IndexFunc(spec.Layers, func(l recording.Layer) bool { return l.ID == id }); at >= 0 {
			set(&spec.Layers[at])
		}
	}
}

func muteLayer(id string, muted bool) songEdit {
	return setLayer(id, func(l *recording.Layer) { l.Muted = muted })
}

func soloLayer(id string, soloed bool) songEdit {
	return setLayer(id, func(l *recording.Layer) { l.Soloed = soloed })
}

func chooseTake(layer, take string) songEdit {
	return setLayer(layer, func(l *recording.Layer) { l.Take = take })
}

func nameLayer(id, name string) songEdit {
	return setLayer(id, func(l *recording.Layer) { l.Name = name })
}

// deleteLayer hides a layer with its takes, or brings it back.
func deleteLayer(id string, deleted bool) songEdit {
	return setLayer(id, func(l *recording.Layer) { l.Deleted = deleted })
}

// nameSong sets the title. An empty one takes it away.
func nameSong(title string) songEdit {
	return func(spec *recording.SongSpec) { spec.Title = title }
}

func setTake(id string, set func(*recording.Take)) songEdit {
	return func(spec *recording.SongSpec) {
		if at := slices.IndexFunc(spec.Takes, func(t recording.Take) bool { return t.ID == id }); at >= 0 {
			set(&spec.Takes[at])
		}
	}
}

func throwAway(take string, away bool) songEdit {
	return setTake(take, func(t *recording.Take) { t.ThrownAway = away })
}

// setSections changes the sections, and gives a Song that has them under their old
// name the new one.
func setSections(set func([]recording.Section) []recording.Section) songEdit {
	return func(spec *recording.SongSpec) { spec.SetPlaces(set(slices.Clone(spec.Places()))) }
}

func sectionWith(letter string) func(recording.Section) bool {
	return func(s recording.Section) bool { return s.Letter == letter }
}

func addSection(added recording.Section) songEdit {
	return setSections(func(held []recording.Section) []recording.Section {
		if slices.ContainsFunc(held, sectionWith(added.Letter)) {
			return held
		}
		return append(held, added)
	})
}

func nameSection(letter, name string) songEdit {
	return setSections(func(held []recording.Section) []recording.Section {
		if at := slices.IndexFunc(held, sectionWith(letter)); at >= 0 {
			held[at].Name = name
		}
		return held
	})
}

func removeSection(letter string) songEdit {
	return setSections(func(held []recording.Section) []recording.Section {
		return slices.DeleteFunc(held, sectionWith(letter))
	})
}

// keptTake is an attempt as it goes into the Song.
type keptTake struct {
	// layer is the layer that it belongs to. fresh means that the attempt is
	// what makes the layer.
	layer recording.Layer
	fresh bool
	// named is the name that the last write of this attempt gave the layer.
	// Somebody can have given it another one since then.
	named string
	// again is true when the attempt was written before. Somebody can have muted
	// the layer since then.
	again bool
	// takes are more than one when a clock had a break. The layer plays the
	// last one, which is over the others.
	takes []recording.Take
	// grid is the tempo that the first layer of a song was played to, and
	// noTempo means that it was played to none.
	grid    *recording.Grid
	noTempo bool
}

// edit writes the takes. It is made once when an attempt starts and again when
// it ends, so it replaces what it wrote before.
func (k keptTake) edit(spec *recording.SongSpec) {
	for _, take := range k.takes {
		if at := slices.IndexFunc(spec.Takes, func(t recording.Take) bool { return t.ID == take.ID }); at >= 0 {
			spec.Takes[at] = take
		} else {
			spec.Takes = append(spec.Takes, take)
		}
	}
	at := slices.IndexFunc(spec.Layers, func(l recording.Layer) bool { return l.ID == k.layer.ID })
	switch {
	case at < 0 && k.fresh:
		spec.Layers = append(spec.Layers, k.layer)
	case at >= 0:
		spec.Layers[at].Take = k.layer.Take
		// Somebody can have deleted the layer during the take, which must not be
		// lost.
		spec.Layers[at].Deleted = false
		if !k.again {
			// Somebody who just played a layer wants to hear it.
			spec.Layers[at].Muted = false
		}
		if k.fresh {
			spec.Layers[at].Soloed = k.layer.Soloed
			if spec.Layers[at].Name == k.named {
				spec.Layers[at].Name = k.layer.Name
			}
		}
	}
	// The grid of a song whose other layers are all deleted is from those.
	alone := !slices.ContainsFunc(spec.KeptLayers(), func(l recording.Layer) bool { return l.ID != k.layer.ID })
	switch {
	case k.grid != nil && (spec.Grid == nil || alone):
		spec.Grid = new(*k.grid)
	case k.noTempo && alone:
		spec.Click, spec.Grid = nil, nil
	case k.noTempo:
		spec.Click = nil
	}
}

// change applies edits in their order.
func change(edits []songEdit) songEdit {
	return func(spec *recording.SongSpec) {
		for _, edit := range edits {
			edit(spec)
		}
	}
}

// copyOf returns a Song that shares nothing that an edit changes.
func copyOf(song recording.Song) *recording.Song {
	song.Spec.Sections, song.Spec.Flags = slices.Clone(song.Spec.Sections), slices.Clone(song.Spec.Flags)
	song.Spec.Layers = slices.Clone(song.Spec.Layers)
	song.Spec.Takes = slices.Clone(song.Spec.Takes)
	if song.Spec.Click != nil {
		song.Spec.Click = new(*song.Spec.Click)
	}
	if song.Spec.Grid != nil {
		song.Spec.Grid = new(*song.Spec.Grid)
	}
	return &song
}

// newID returns an id such as t4 that nothing in the list has.
func newID(letter string, used []string) string {
	highest := 0
	for _, id := range used {
		if rest, found := strings.CutPrefix(id, letter); found {
			if number, err := strconv.Atoi(rest); err == nil {
				highest = max(highest, number)
			}
		}
	}
	return letter + strconv.Itoa(highest+1)
}

func layerIDs(spec recording.SongSpec) []string {
	var ids []string
	for _, layer := range spec.Layers {
		ids = append(ids, layer.ID)
	}
	return ids
}

func takeIDs(spec recording.SongSpec) []string {
	var ids []string
	for _, take := range spec.Takes {
		ids = append(ids, take.ID)
	}
	return ids
}

// takesOf returns the takes of a layer in the order in which somebody played
// them.
func takesOf(song *recording.Song, layer string) []recording.Take {
	var takes []recording.Take
	for _, take := range song.Spec.Takes {
		if take.Layer == layer {
			takes = append(takes, take)
		}
	}
	slices.SortStableFunc(takes, func(a, b recording.Take) int { return a.Number - b.Number })
	return takes
}

// lastNumber returns the highest number of a layer's takes.
func lastNumber(song *recording.Song, layer string) int {
	highest := 0
	for _, take := range takesOf(song, layer) {
		highest = max(highest, take.Number)
	}
	return highest
}

// layerName returns the name of a new layer of an input: guitar, then guitar 2.
// except is the id of a layer that gives up its name, and a deleted layer has
// given up its own.
func layerName(song *recording.Song, input, except string) string {
	for number := 1; ; number++ {
		name := input
		if number > 1 {
			name = fmt.Sprintf("%s %d", input, number)
		}
		if !slices.ContainsFunc(song.Spec.KeptLayers(), func(l recording.Layer) bool { return l.Name == name && l.ID != except }) {
			return name
		}
	}
}

// namedAfter reports whether layerName could have given this name. A name that
// a person chose stays when the input changes.
func namedAfter(name, input string) bool {
	rest, found := strings.CutPrefix(name, input)
	if rest == "" {
		return found
	}
	number, err := strconv.Atoi(strings.TrimPrefix(rest, " "))
	return found && err == nil && number > 1
}
