package main

// What a press of each key that works asks for. pagekeylist_table_test.go has
// the list, written by hand, so a key that comes, goes, or changes fails here.
// The other tests of the keys compare a page with its own list of actions, so
// they can't see a key that left that list.

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// keyList has, for each key of a page, what a press asks for.
type keyList map[string]string

// with returns a list with some keys added or changed. An empty text takes a key
// out.
func (l keyList) with(changes keyList) keyList {
	out := maps.Clone(l)
	maps.Copy(out, changes)
	maps.DeleteFunc(out, func(_, asks string) bool { return asks == "" })
	return out
}

// listeningPages are pages with a song that plays on which more keys work than
// on the ones of allPages.
func listeningPages() map[string]func(t *testing.T) *evening {
	return map[string]func(t *testing.T) *evening{
		"somebody listens to a layer with takes, at another tempo": func(t *testing.T) *evening {
			e := theLitLayer(t)
			e.key("-", "enter")
			e.until(30)
			return e
		},
		"somebody listens, with a layer lit": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).saving()
			e.key("enter")
			e.until(3)
			e.key("up")
			return e
		},
	}
}

// partsPage is the live view while somebody plays along to a song with parts.
func partsPage() map[string]func(t *testing.T) *evening {
	return map[string]func(t *testing.T) *evening{
		"the live view with the parts of a song": func(t *testing.T) *evening {
			e := newEvening(t)
			e.f.parts = map[uint16]string{keyCodes["b"]: "bass", keyCodes["g"]: "guitar"}
			return e
		},
	}
}

func TestWhatEveryKeyOfAPageAsksFor(t *testing.T) {
	t.Parallel()
	pages := allPages()
	maps.Copy(pages, listeningPages())
	maps.Copy(pages, partsPage())
	table := keysOfThePages()
	if got, want := slices.Sorted(maps.Keys(pages)), slices.Sorted(maps.Keys(table)); !slices.Equal(got, want) {
		t.Errorf("the pages are\n%q\nand the table has\n%q", got, want)
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) {
			for _, wrong := range differences(table[name], pressed(t, page)) {
				t.Errorf("on the page %q, %s", name, wrong)
			}
		})
	}
}

func differences(want, got keyList) []string {
	all := maps.Clone(want)
	if all == nil {
		all = keyList{}
	}
	maps.Copy(all, got)
	var out []string
	for _, key := range slices.Sorted(maps.Keys(all)) {
		was, listed := want[key]
		is, works := got[key]
		switch {
		case !works:
			out = append(out, fmt.Sprintf("the key %q is missing. It asked for %q", key, was))
		case !listed:
			out = append(out, fmt.Sprintf("the key %q is new. It asks for %q", key, is))
		case was != is:
			out = append(out, fmt.Sprintf("the key %q asks for %q, want %q", key, is, was))
		}
	}
	return out
}

// pressed presses each key that the kernel would send, each on a new page. A key
// with shift is listed only when it asks for something else than without.
func pressed(t *testing.T, page func(t *testing.T) *evening) keyList {
	first := page(t)
	var names []string
	for _, code := range first.p.keys(first.f) {
		name := keyNames[code]
		if name == "digit" {
			name = fmt.Sprint((int(code) - firstDigit + 1) % 10)
		}
		if name == "" {
			name = string(printed[code][0])
		}
		names = append(names, name)
	}
	if first.p.actions(first.f)["space"] != nil || first.p.field != nil {
		names = append(names, "space")
	}
	out := keyList{}
	for _, name := range names {
		out[name] = asked(page(t), name)
		if shifted := asked(page(t), "shift+"+name); shifted != out[name] && shifted != "nothing" {
			out["shift+"+name] = shifted
		}
	}
	return out
}

// asked presses a key, and says what went out and how the page changed.
func asked(e *evening, key string) string {
	return changedBy(e, func() { e.key(key) })
}

// changedBy says what went out after a press, and how the page changed.
func changedBy(e *evening, press func()) string {
	// The space bar is deaf for a moment after the one before.
	e.p.deafUntil, e.p.complaint = time.Time{}, ""
	before, did, writes := e.state(), len(e.did), len(e.writes)
	// A new song isn't in the API server yet, so no write tells what changed.
	song, unwritten := e.p.song, any(nil)
	if song != nil && song.view().Metadata.UID == "" {
		unwritten = plain(song.view().Spec)
	}
	press()
	var out []string
	for _, each := range e.did[did:] {
		out = append(out, said(each))
	}
	for _, write := range e.writes[writes:] {
		out = append(out, written(write[0], write[1]))
	}
	if unwritten != nil && e.p.song == song {
		if fields := changed("", unwritten, plain(song.view().Spec)); len(fields) > 0 {
			slices.Sort(fields)
			out = append(out, "new song: "+strings.Join(fields, " "))
		}
	}
	after := e.state()
	for _, field := range slices.Sorted(maps.Keys(after)) {
		// Another page has other fields, so only its name says something.
		if after[field] != before[field] && (field == "page" || after["page"] == before["page"]) {
			out = append(out, field+"="+after[field])
		}
	}
	out = slices.DeleteFunc(out, func(s string) bool { return s == "" })
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, "; ")
}

// startsIn finds the start of the clock in what a key writes about the loop.
var startsIn = regexp.MustCompile(`"startAt":"2[^"]*"`)

// said names an effect. A write of a Song is told by what it changed.
func said(each effect) string {
	switch do := each.(type) {
	case pressRoom:
		return "press the room"
	case flipPart:
		return "flip the part " + do.Name
	case muteInputs:
		return fmt.Sprintf("Mixer %s: inputs %s muted=%t", do.Mixer, strings.Join(do.Inputs, ","), do.Muted)
	case startRecording:
		return "create Recording for Song " + do.Song
	case stopRecording:
		return "stop Recording " + do.Name
	case unloadPlayer:
		return "player unload"
	case playerLoad:
		return "player load"
	case playerMix:
		return "player mix"
	case playerCommand:
		out := "player " + string(do.Do)
		if do.From != nil {
			out += fmt.Sprintf(" from %.1f", float64(*do.From)/songRate)
		}
		return out
	case writeSong:
		return ""
	case writeClock:
		if at, is := do.Fields["startAt"].(string); is && at != "" {
			do.Fields = maps.Clone(do.Fields)
			do.Fields["startAt"] = "now"
		}
		body, _ := json.Marshal(do.Fields)
		return "Recorder: clock" + startsIn.ReplaceAllString(string(body), `"startAt":"then"`)
	case writeSequencer:
		body, _ := json.Marshal(do.Fields)
		return "Sequencer " + do.Name + ": " + string(body)
	}
	return fmt.Sprintf("an effect without a name: %T", each)
}

// written names the fields of a Song that a write changed.
func written(before, after *recording.Song) string {
	if before == nil {
		return "create Song"
	}
	fields := changed("", plain(before.Spec), plain(after.Spec))
	slices.Sort(fields)
	return "Song: " + strings.Join(fields, " ")
}

// plain turns a value into maps, with each list of objects keyed by the id or the
// letter of each one.
func plain(value any) any {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	var out any
	if err := json.Unmarshal(body, &out); err != nil {
		panic(err)
	}
	return keyed(out)
}

func keyed(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for name, each := range v {
			v[name] = keyed(each)
		}
	case []any:
		byName := map[string]any{}
		for _, each := range v {
			object, is := each.(map[string]any)
			if !is {
				return v
			}
			name, has := object["id"]
			if !has {
				name = object["letter"]
			}
			byName[fmt.Sprint(name)] = keyed(object)
		}
		return byName
	}
	return value
}

func changed(path string, before, after any) []string {
	was, one := before.(map[string]any)
	is, two := after.(map[string]any)
	if !one || !two {
		if reflect.DeepEqual(before, after) {
			return nil
		}
		value, _ := json.Marshal(after)
		return []string{path + "=" + string(value)}
	}
	all := maps.Clone(was)
	maps.Copy(all, is)
	var out []string
	for name := range all {
		out = append(out, changed(strings.TrimPrefix(path+"."+name, "."), was[name], is[name])...)
	}
	return out
}

// state has what a key can change on the page itself.
func (e *evening) state() map[string]string {
	p := e.p
	out := map[string]string{"page": p.id(), "help": fmt.Sprint(p.help), "note": p.note, "complaint": p.complaint, "choice": p.choice}
	if rows := e.f.mainRows(); len(rows) > 0 {
		switch lit := rows[p.litRow(rows)]; {
		case lit.input != nil:
			out["input"] = lit.input.name
		default:
			out["sequencer"] = lit.sequencer.Metadata.Name
		}
	}
	out["clock taps"] = fmt.Sprint(len(p.clock.taps))
	if p.field != nil {
		out["text"] = p.field.text
	}
	if p.chords != nil {
		out["text"], out["bar"] = p.chords.text, fmt.Sprint(p.chords.bar+1)
	}
	s := p.song
	if s == nil {
		return out
	}
	out["deleted row"] = ""
	if s.removed != nil {
		out["deleted row"] = s.removed.id
	}
	out["lit"], out["place"] = s.lit, fmt.Sprintf("%.1f", float64(s.place)/songRate)
	out["taps"] = fmt.Sprint(len(s.taps))
	out["joined"] = fmt.Sprint(slices.Sorted(maps.Keys(s.joined)))
	out["waiting"] = fmt.Sprint(s.pending != nil || !s.begins.IsZero())
	switch {
	case s.taking():
		out["runs"] = fmt.Sprintf("take at %.1f", float64(s.run.at)/songRate)
	case s.run != nil:
		out["runs"] = "listening"
	default:
		out["runs"] = "nothing"
	}
	if r := s.playing(); r != nil {
		out["new layer soloed"] = fmt.Sprint(r.soloed)
	}
	return out
}
