package main

import (
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/util/json"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func layering(r *recording.Recorder) {
	r.Spec.Layers = &recording.Layers{Playback: "computer", RoundTrip: "6.08ms"}
}

// harborLights has every field of a Song.
const harborLights = `
apiVersion: recording.liken.sh/v1alpha1
kind: Song
metadata: {name: desk-2026-12-28-200100, namespace: studio, uid: 9d3c}
spec:
  recorder: desk
  sampleRate: 48000
  title: Harbor Lights
  click: {beatsPerMinute: 97.5, beats: 6, unit: 8, muted: true, countInBars: 0}
  grid: {beatsPerMinute: 96}
  sections:
    - {letter: A, name: chorus, at: 1152000}
    - {letter: AA, at: 2304000}
  flags:
    - {letter: B, name: verse, at: 0}
  layers:
    - {id: l1, name: guitar, take: t1, muted: false, soloed: true}
    - {id: l2, name: drums, take: t3, muted: true, soloed: false}
  takes:
    - {id: t1, number: 1, layer: l1, inputs: [guitar], recording: {name: desk-2026-12-28-201400, uid: 5b0e}, from: 960000, frames: 2304000, at: 0}
    - {id: t2, number: 1, layer: l2, inputs: [kick, snare], recording: {name: desk-2026-12-28-201400, uid: 5b0e}, from: 3600000, frames: 2304000, at: -48000, thrownAway: true}
    - {id: t3, number: 2, layer: l2, inputs: [kick, snare], recording: {name: desk-2026-12-28-201400, uid: 5b0e}, from: 6000000, at: 1152000, over: t2}
status:
  recordings:
    - {name: desk-2026-12-28-201400, uid: 5b0e, sampleRate: 48000, frames: 9600000, archive: {claimName: archive, directory: 2026-12-28-201400-5b0e}}
  chords:
    - {take: t1, inputs: [guitar], chords: [{name: Am, from: 960000, frames: 120000}, {from: 1080000, frames: 24000}, {name: C/E, from: 1200000, frames: 96000}]}
    - {take: t2, inputs: [kick, snare]}
`

// asServed returns an object as the API server decodes it, with whole numbers
// that aren't floats. The rules of the CRD compare such numbers.
func asServed(t *testing.T, text []byte) object {
	t.Helper()
	raw, err := yaml.YAMLToJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	var held object
	if err := json.Unmarshal(raw, &held); err != nil {
		t.Fatal(err)
	}
	return held
}

func served(t *testing.T, song *recording.Song) object {
	t.Helper()
	raw, err := yaml.Marshal(song)
	if err != nil {
		t.Fatal(err)
	}
	return asServed(t, raw)
}

// The keys read a Song, change it, and write it back. So a field that the Go
// type doesn't have would be lost with the next key.
func TestASongKeepsEveryFieldThroughGoAndTheAPIServer(t *testing.T) {
	t.Parallel()
	stored := asServed(t, []byte(harborLights))
	expectErrors(t, validateObject(t, stored, nil), "")
	var song recording.Song
	if err := yaml.UnmarshalStrict([]byte(harborLights), &song); err != nil {
		t.Fatal(err)
	}
	written := served(t, &song)
	if !reflect.DeepEqual(written, stored) {
		t.Errorf("the song is\n%v, want\n%v", written, stored)
	}
	expectErrors(t, validateObject(t, written, stored), "")
	expectNothingPruned(t, written)
}

const newSong = "recorder: desk, sampleRate: 48000"

func songWith(t *testing.T, spec string) object {
	t.Helper()
	return asServed(t, []byte("{kind: Song, apiVersion: "+recording.APIVersion+", metadata: {name: example}, spec: {"+spec+"}}"))
}

func aTake(rest string) string {
	return newSong + ", takes: [{id: t1, number: 1, layer: l1, inputs: [guitar], recording: {name: a, uid: 5b0e}, from: 0, at: 0" + rest + "}]"
}

func TestTheSchemaOfASong(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, spec, want string }{
		{"a new song", newSong, ""},
		{"only a tempo", newSong + ", click: {beatsPerMinute: 96}", ""},
		{"6/8", newSong + ", click: {beatsPerMinute: 120, beats: 6, unit: 8}", ""},
		{"6/4", newSong + ", click: {beatsPerMinute: 120, beats: 6}", "beats and unit"},
		{"4/8", newSong + ", click: {beatsPerMinute: 120, unit: 8}", "beats and unit"},
		{"5/4", newSong + ", click: {beatsPerMinute: 120, beats: 5}", "beats"},
		{"a tempo that is too slow", newSong + ", click: {beatsPerMinute: 39}", "beatsPerMinute"},
		{"a tempo that is too fast", newSong + ", click: {beatsPerMinute: 481}", "beatsPerMinute"},
		{"a count-in of 3 bars", newSong + ", click: {beatsPerMinute: 96, countInBars: 3}", "countInBars"},
		{"a take without an end", aTake(""), ""},
		{"a take that began in the count-in", newSong + ", takes: [{id: t1, number: 1, layer: l1, inputs: [guitar], recording: {name: a, uid: 5b0e}, from: 0, frames: 1, at: -48000}]", ""},
		{"a take without a frame", aTake(", frames: 0"), "frames"},
		{"a take over itself", aTake(", over: t1"), "over itself"},
		{"a section before the start", newSong + ", sections: [{letter: A, at: -1}]", "at"},
		{"a section with a small letter", newSong + ", sections: [{letter: a, at: 0}]", "letter"},
		{"sections under their old name", newSong + ", flags: [{letter: A, name: chorus, at: 0}]", ""},
		{"no recorder", "sampleRate: 48000", "recorder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expectErrors(t, validateObject(t, songWith(t, c.spec), nil), c.want)
		})
	}
}

func TestWhatCanChangeInASong(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, before, after, want string }{
		{"the recorder", newSong, "recorder: garage, sampleRate: 48000", "recorder can't change"},
		{"the rate", newSong, "recorder: desk, sampleRate: 44100", "sampleRate can't change"},
		{"a take that goes on", aTake(""), aTake(", frames: 48000, thrownAway: true"), ""},
		{"a take that goes away", aTake(""), newSong, ""},
		{"the sound of a take", aTake(""), "recorder: desk, sampleRate: 48000, takes: [{id: t1, number: 1, layer: l1, inputs: [guitar], recording: {name: b, uid: 77aa}, from: 0, at: 0}]", "recording of a take can't change"},
		{"the input of a take", aTake(""), "recorder: desk, sampleRate: 48000, takes: [{id: t1, number: 1, layer: l1, inputs: [vocal], recording: {name: a, uid: 5b0e}, from: 0, at: 0}]", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expectErrors(t, validateObject(t, songWith(t, c.after), songWith(t, c.before)), c.want)
		})
	}
}

func TestTheClickHasFourBeatsAndOneBarToCountUnlessSomebodyChose(t *testing.T) {
	t.Parallel()
	song := songWith(t, newSong+", click: {beatsPerMinute: 96}")
	expectErrors(t, validateObject(t, song, nil), "")
	got := song["spec"].(object)["click"]
	want := object{"beatsPerMinute": int64(96), "beats": int64(4), "unit": int64(4), "muted": false, "countInBars": int64(1)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the click is %v, want %v", got, want)
	}
}
