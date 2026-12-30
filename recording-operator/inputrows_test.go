package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func tracksNamed(names ...string) []recording.Track {
	var tracks []recording.Track
	for index, name := range names {
		tracks = append(tracks, recording.Track{Number: index + 1, Name: name})
	}
	return tracks
}

func TestTheRowsOfTheInputs(t *testing.T) {
	t.Parallel()
	kit := []studio.GroupChannels{{Name: "overheads", Channels: []string{"over-left", "over-right"}}, {Name: "drums", Channels: []string{"kick", "over-left", "over-right"}}}
	cases := []struct {
		name   string
		tracks []recording.Track
		units  []inputUnit
		want   string
	}{
		{"single inputs", tracksNamed("guitar", "bass"), nil, "guitar: in 1, bass: in 2"},
		{"a pair", tracksNamed("guitar", "keys-left", "keys-right"), nil, "guitar: in 1, keys: in 2·3"},
		{"a left side alone", tracksNamed("keys-left"), nil, "keys-left: in 1"},
		{"a kit with a group in it", tracksNamed("guitar", "kick", "over-left", "over-right"), groupUnits(kit), "guitar: in 1, drums: in 2·3·4"},
		{"a kit with an input that isn't recorded", tracksNamed("guitar", "over-left", "over-right"), groupUnits(kit), "guitar: in 1, overheads: in 2·3"},
		{"a group with every input", tracksNamed("guitar", "bass"), []inputUnit{{name: "band", tracks: []string{"guitar", "bass"}}}, "guitar: in 1, bass: in 2"},
		{"an instrument and a group over it", tracksNamed("a", "b", "c"), []inputUnit{{name: "synthesizer", tracks: []string{"a", "b"}}, {name: "group", tracks: []string{"b", "c"}}}, "synthesizer: in 1·2, c: in 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, row := range rowsOf(c.tracks, c.units) {
				got = append(got, row.name+": "+row.print())
			}
			if text := strings.Join(got, ", "); text != c.want {
				t.Errorf("the rows are %s, want %s", text, c.want)
			}
		})
	}
}

func TestTheMixerSaysWhatARowCanDo(t *testing.T) {
	t.Parallel()
	from := &studio.Studio{Spec: studio.StudioSpec{
		Sources: []studio.SourceEntry{{Name: "interface", Mixer: "desk", Channels: []studio.Channel{{Number: 1, Name: "guitar"}, {Number: 2, Name: "phone"}, {Number: 3, Name: "main"}}}},
	}}
	mixer := studio.Mixer{}
	mixer.Metadata.Name = "desk"
	mixer.Status = studio.MixerStatus{
		Inputs: []studio.MixerInput{{Number: 5, Muted: new(true)}},
		Behringer: &studio.BehringerStatus{USB: []studio.USBChannel{
			{Channel: 1, Signal: "Ch05", Input: 5, Tap: "AIN"}, {Channel: 3, Signal: "L", Tap: "POST"},
		}},
	}
	rows := inputRows(tracksNamed("guitar", "phone", "main"), from, []studio.Mixer{mixer})
	if len(rows) != 3 || !rows[0].mutable() || !rows[0].muted() || rows[0].unsafe() != "" || rows[0].tracks[0].input != "5" {
		t.Fatalf("the rows are %+v, want a guitar that the mixer mutes", rows)
	}
	if rows[1].mutable() || rows[2].mutable() {
		t.Errorf("the rows are %+v, want no mute for a signal that isn't an input", rows[1:])
	}
}

// The keys go through the rows as the screen draws them, and it draws the
// instruments below the other inputs.
func TestTheInstrumentsAreBelowTheOtherInputs(t *testing.T) {
	t.Parallel()
	channels := []string{"guitar", "strings-left", "strings-right", "organ", "vocal"}
	from := &studio.Studio{Metadata: studio.Metadata{Generation: 1}}
	from.Spec.Sources = []studio.SourceEntry{{Name: "interface"}}
	from.Spec.Instruments = []studio.Instrument{{Name: "organ"}, {Name: "strings"}, {Name: "silent"}}
	from.Status.Conditions = []conditions.Condition{{Type: studio.ConditionInstrumentsReady, Status: conditions.True, ObservedGeneration: 1}}
	from.Status.Instruments = []studio.InstrumentStatus{
		{Name: "organ", Returns: []studio.InstrumentReturn{{Channel: "organ"}}},
		{Name: "strings", Returns: []studio.InstrumentReturn{{Channel: "strings-left"}, {Channel: "strings-right"}}},
		{Name: "silent"},
	}
	for index, name := range channels {
		from.Spec.Sources[0].Channels = append(from.Spec.Sources[0].Channels, studio.Channel{Number: index + 1, Name: name})
	}
	if got, want := rowsText(inputRows(tracksNamed(channels...), from, nil)), "guitar in 1, vocal in 5, organ in 4, strings in 2·3"; got != want {
		t.Errorf("the rows are %q, want %q", got, want)
	}
}

func TestWhyAMuteIsUnsafe(t *testing.T) {
	t.Parallel()
	cases := map[string]string{"PRE": "", "POST": "Can't mute vocal from here. It would silence the recording", "AIN+M": "Can't mute vocal from here. It would silence the recording", "": "Can't mute vocal from here. It might silence the recording"}
	for tap, want := range cases {
		t.Run(tap, func(t *testing.T) {
			row := deskInputs()[3]
			row.tracks[0].tap.Tap = tap
			if got := row.unsafe(); !strings.HasPrefix(got, want) || (got == "") != (want == "") {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestTheMainPageMutesOnTheMixer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want []muteInputs
	}{
		{"a pair", func(e *evening) { e.key("3") }, []muteInputs{{"desk", []string{"3", "4"}, true}}},
		{"half of a pair is muted", func(e *evening) {
			e.f.inputs[2].tracks[0].muted = new(true)
			e.key("3")
		}, []muteInputs{{"desk", []string{"3", "4"}, true}}},
		{"twice", func(e *evening) { e.key("1", "1") }, []muteInputs{{"desk", []string{"9"}, true}, {"desk", []string{"9"}, false}}},
		{"the lit one", func(e *evening) { e.key("up", "down", "m") }, []muteInputs{{"desk", []string{"10"}, true}}},
		{"a digit without a row", func(e *evening) { e.key("5", "shift+1") }, nil},
		{"a tap behind the mute", func(e *evening) {
			e.f.inputs[0].tracks[0].tap.Tap = "POST"
			e.key("1")
		}, nil},
		{"a mixer without commands", func(e *evening) {
			for _, row := range e.f.inputs {
				for index := range row.tracks {
					row.tracks[index].muted = nil
				}
			}
			e.key("1", "m")
		}, nil},
		{"an input that nobody can mute has no number", func(e *evening) {
			e.f.inputs[0].tracks[0].muted = nil
			e.key("1")
		}, []muteInputs{{"desk", []string{"10"}, true}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEvening(t)
			c.do(e)
			got := effectsOf[muteInputs](e)
			if !slices.EqualFunc(got, c.want, func(a, b muteInputs) bool {
				return a.Mixer == b.Mixer && a.Muted == b.Muted && slices.Equal(a.Inputs, b.Inputs)
			}) {
				t.Errorf("the commands are %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestTheMainPageWithoutAnythingNew(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.recorder.Spec.Layers = nil
	for index := range e.f.inputs {
		for track := range e.f.inputs[index].tracks {
			e.f.inputs[index].tracks[track].muted = nil
		}
	}
	page, _ := e.p.draw(e.f)
	if page != nil || len(e.p.keys(e.f)) != 0 {
		t.Errorf("the page is %+v with the keys %v, want today's page and no key", page, e.p.keys(e.f))
	}
	e.f.parts = map[uint16]string{keyCodes["b"]: "bass", keyCodes["g"]: "guitar"}
	if keys := e.p.keys(e.f); !slices.Equal(keys, []uint16{keyCodes["g"], keyCodes["b"]}) {
		t.Errorf("the keys are %v, want the ones of the parts", keys)
	}
	e.carry(e.p.press(e.f, keyPress{code: keyCodes["b"], page: pageMain}))
	e.key("space")
	if parts, rooms := effectsOf[flipPart](e), effectsOf[pressRoom](e); len(parts) != 1 || parts[0].Name != "bass" || len(rooms) != 1 {
		t.Errorf("the effects are %+v and %+v, want the bass and the room", parts, rooms)
	}
}

func rowsText(rows []inputRow) string {
	var names []string
	for _, row := range rows {
		names = append(names, row.name+" "+row.print())
	}
	return strings.Join(names, ", ")
}

// The wiring of a Studio, and the same one in the snapshot of a session.
func TestTheRowsFollowTheWiring(t *testing.T) {
	t.Parallel()
	channels := []string{"kick", "over-left", "over-right", "synth-1", "synth-2", "phone-left", "phone-right", "vocal"}
	from := &studio.Studio{Metadata: studio.Metadata{Generation: 1}}
	entry := studio.SourceEntry{Name: "interface"}
	for _, track := range tracksNamed(channels...) {
		entry.Channels = append(entry.Channels, studio.Channel{Number: track.Number, Name: track.Name})
	}
	from.Spec = studio.StudioSpec{
		Sources:       []studio.SourceEntry{entry},
		Groups:        []studio.Group{{Name: "overheads", Members: []string{"over-left", "over-right"}}, {Name: "drums", Members: []string{"kick", "overheads"}}},
		BackingTracks: []studio.BackingTrack{{Name: "phone", Channels: []string{"phone-left", "phone-right"}}},
	}
	rows := inputRows(tracksNamed(channels...), from, nil)
	if got, want := rowsText(rows), "drums in 1·2·3, synth-1 in 4, synth-2 in 5, phone in 6·7, vocal in 8"; got != want {
		t.Errorf("the rows are %s, want %s", got, want)
	}
	if !rows[3].backing || rows[0].backing {
		t.Error("only the phone is a backing track")
	}
	taken := &recording.Snapshot{
		Source: "interface", Tracks: tracksNamed(channels...),
		Instruments: []recording.Instrument{{Name: "synthesizer", Returns: []string{"synth-1", "synth-2"}}},
		Groups:      []recording.Group{{Name: "overheads", Members: []string{"over-left", "over-right"}}, {Name: "drums", Members: []string{"kick", "overheads"}}},
	}
	for _, channel := range entry.Channels {
		taken.Channels = append(taken.Channels, recording.Channel(channel))
	}
	if got, want := rowsText(rowsOf(taken.Tracks, unitsOfSession(taken))), "drums in 1·2·3, synthesizer in 4·5, phone in 6·7, vocal in 8"; got != want {
		t.Errorf("the rows of the session are %s, want %s", got, want)
	}
}

func TestTheCapsOfTheRows(t *testing.T) {
	t.Parallel()
	for row, want := range map[int]string{0: "1", 9: "0", 10: "⇧1", 19: "⇧0", 20: ""} {
		if got := digitCap(row); got != want {
			t.Errorf("the row %d has the key %q, want %q", row, got, want)
		}
	}
	for last, want := range map[int]string{0: "1", 3: "1 – 4", 9: "1 – 0", 10: "1 – 0 shift 1", 13: "1 – 0 shift 1 – 4"} {
		if got := digitCaps([]int{0, last}); got != want {
			t.Errorf("the rows up to %d have the keys %q, want %q", last, got, want)
		}
	}
}

func TestTheSplitterPlaysABackingTrackWithAPlayback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		playback string
		play     *recording.PlayAlong
		want     bool
	}{
		{"with a playback", "computer", &recording.PlayAlong{BackingTrack: "phone"}, true},
		{"without a playback", "", &recording.PlayAlong{BackingTrack: "phone"}, false},
		{"another track", "computer", &recording.PlayAlong{BackingTrack: "tablet"}, false},
		{"nobody plays along", "computer", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from := &studio.Studio{Spec: studio.StudioSpec{BackingTracks: []studio.BackingTrack{{Name: "phone", Playback: c.playback}}}}
			rows := []inputRow{{name: "guitar"}, {name: "phone", backing: true}}
			markSplit(rows, from, c.play)
			if rows[0].split || rows[1].split != c.want {
				t.Errorf("the rows are %+v, want the splitter to play the phone: %v", rows, c.want)
			}
		})
	}
}
