package main

// These tests run objects through the CRDs' own schemas, with the
// validators and the pruning code of the API server. A schema edit that
// rejects a valid object, accepts an invalid one, or prunes a field the
// operator writes fails here.

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	recordingsCRD = "deploy/recordings-crd.yaml"
	recordersCRD  = "deploy/recorders-crd.yaml"
	songsCRD      = "deploy/songs-crd.yaml"
)

// crdOf has the CRD of each kind.
var crdOf = map[string]string{recording.Kind: recordingsCRD, recording.RecorderKind: recordersCRD, recording.SongKind: songsCRD}

func loadCRD(t *testing.T, path string) *apiextensionsv1.CustomResourceDefinition {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := yaml.UnmarshalStrict(raw, crd); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	return crd
}

func crdScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	install.Install(scheme)
	return scheme
}

// The API server refuses a CRD that has a mistake in its own schema,
// such as a CEL rule whose worst case costs too much.
func TestTheAPIServerAcceptsTheCRDs(t *testing.T) {
	t.Parallel()
	cases := []struct{ path, kind, plural string }{
		{recordingsCRD, recording.Kind, recordingsResource.Resource},
		{recordersCRD, recording.RecorderKind, recordersResource.Resource},
		{songsCRD, recording.SongKind, songsResource.Resource},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			crd := loadCRD(t, c.path)
			names := crd.Spec.Names
			if crd.Spec.Group != recording.APIGroup || names.Kind != c.kind || names.Plural != c.plural || crd.Spec.Scope != apiextensionsv1.NamespaceScoped {
				t.Errorf("the CRD is %s %s %s in %s", crd.Spec.Scope, names.Kind, names.Plural, crd.Spec.Group)
			}
			scheme := crdScheme()
			scheme.Default(crd)
			internal := &apiextensions.CustomResourceDefinition{}
			if err := scheme.Convert(crd, internal, nil); err != nil {
				t.Fatalf("converting the CRD: %v", err)
			}
			// The API server fills in storedVersions when it stores the CRD.
			internal.Status.StoredVersions = []string{"v1alpha1"}
			if errs := crdvalidation.ValidateCustomResourceDefinition(t.Context(), internal); len(errs) > 0 {
				t.Errorf("the API server would refuse %s: %v", c.path, errs)
			}
		})
	}
}

func internalSchema(t *testing.T, path string) *apiextensions.JSONSchemaProps {
	t.Helper()
	internal := &apiextensions.JSONSchemaProps{}
	if err := crdScheme().Convert(loadCRD(t, path).Spec.Versions[0].Schema.OpenAPIV3Schema, internal, nil); err != nil {
		t.Fatalf("converting the schema: %v", err)
	}
	return internal
}

func structuralSchema(t *testing.T, path string) *structuralschema.Structural {
	t.Helper()
	structural, err := structuralschema.NewStructural(internalSchema(t, path))
	if err != nil {
		t.Fatalf("building the structural schema of %s: %v", path, err)
	}
	return structural
}

// validateObject checks a Recording, a Recorder, or a Song as the API server does,
// with the defaults filled in. old is the object before an update, or nil for a
// create.
func validateObject(t *testing.T, next, old map[string]any) field.ErrorList {
	t.Helper()
	path := crdOf[next["kind"].(string)]
	validator, _, err := validation.NewSchemaValidator(internalSchema(t, path))
	if err != nil {
		t.Fatalf("building the schema validator: %v", err)
	}
	structural := structuralSchema(t, path)
	defaulting.Default(next, structural)
	errs := validation.ValidateCustomResource(field.NewPath(""), next, validator)
	// The validator takes an untyped nil for a create.
	var before any
	if old != nil {
		defaulting.Default(old, structural)
		before = old
	}
	ruled, _ := celschema.NewValidator(structural, true, celconfig.PerCallLimit).
		Validate(t.Context(), field.NewPath(""), structural, next, before, celconfig.RuntimeCELCostBudget)
	errs = append(errs, listtype.ValidateListSetsAndMaps(field.NewPath(""), structural, next)...)
	return append(errs, ruled...)
}

func withSpecYAML(t *testing.T, spec string) map[string]any {
	t.Helper()
	// The API server's decoder keeps 4 an integer, which the rules need.
	var parsed map[string]any
	data, err := yaml.YAMLToJSON([]byte(spec))
	if err == nil {
		err = utiljson.Unmarshal(data, &parsed)
	}
	if err != nil {
		t.Fatalf("decoding the spec: %v", err)
	}
	return map[string]any{"apiVersion": recording.APIVersion, "kind": recording.Kind, "metadata": map[string]any{"name": "example"}, "spec": parsed}
}

// expectErrors checks that there are no errors when want is empty, and
// otherwise one that contains want.
func expectErrors(t *testing.T, errs field.ErrorList, want string) {
	t.Helper()
	if want == "" && len(errs) > 0 {
		t.Errorf("the schema refuses the object: %v", errs)
	}
	if want != "" && (len(errs) == 0 || !strings.Contains(errs.ToAggregate().Error(), want)) {
		t.Errorf("the schema returned %v, want an error that contains %q", errs, want)
	}
}

const minimalSpec = "studio: practice-room, outbox: {claimName: outbox}, archive: {claimName: recordings}"

func TestTheSchemaOfANewRecording(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, spec, want string }{
		{"minimal", minimalSpec, ""},
		{"disarmed", minimalSpec + ", armed: false", ""},
		{"every field", minimalSpec + `, armed: true, timeZone: America/New_York, channels: {include: [drums], exclude: [snare]}, markers: [{time: "2026-12-21T19:42:10Z", label: second chorus}]`, ""},
		{"one claim for both", "studio: practice-room, outbox: {claimName: audio}, archive: {claimName: audio}", ""},
		{"no studio", "outbox: {claimName: a}, archive: {claimName: b}", "studio"},
		{"a studio that is a path", "studio: ../etc, outbox: {claimName: a}, archive: {claimName: b}", "studio"},
		{"no archive", "studio: practice-room, outbox: {claimName: a}", "archive"},
		{"an empty include", minimalSpec + ", channels: {include: []}", "include"},
		{"a limit", minimalSpec + ", maxDuration: 1h30m", ""},
		{"no limit", minimalSpec + ", maxDuration: 0s", ""},
		{"a limit without a unit", minimalSpec + `, maxDuration: "12"`, "maxDuration"},
		{"a negative limit", minimalSpec + ", maxDuration: -1h", "maxDuration"},
		{"an empty limit", minimalSpec + `, maxDuration: ""`, "maxDuration"},
		{"a limit in days", minimalSpec + ", maxDuration: 1d", "maxDuration"},
		{"a marker without a label", minimalSpec + `, markers: [{time: "2026-12-21T19:42:10Z"}]`, "label"},
		{"a marker without a time", minimalSpec + ", markers: [{time: later, label: intro}]", "time"},
		{"chords", minimalSpec + ", chords: {inputs: [guitar, jv-2080], model: {image: 'registry.example.com/chords:1'}}", ""},
		{"chords of nothing", minimalSpec + ", chords: {}", "inputs"},
		{"chords of an empty list", minimalSpec + ", chords: {inputs: []}", "inputs"},
		{"chords of one input twice", minimalSpec + ", chords: {inputs: [guitar, phone, guitar]}", "only once"},
		{"chords of an input that is a path", minimalSpec + ", chords: {inputs: [../guitar]}", "inputs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expectErrors(t, validateObject(t, withSpecYAML(t, "{"+c.spec+"}"), nil), c.want)
		})
	}
}

// A change to an optional field includes its addition and its removal.
func TestWhatCanChangeAfterTheCreation(t *testing.T) {
	t.Parallel()
	const full = minimalSpec + ", timeZone: UTC, channels: {include: [drums]}"
	cases := []struct{ name, before, after, want string }{
		{"disarm", minimalSpec, minimalSpec + ", armed: false", ""},
		{"arm again", minimalSpec + ", armed: false", minimalSpec + ", armed: true", "can't be armed again"},
		{"arm again with the default", minimalSpec + ", armed: false", minimalSpec, "can't be armed again"},
		{"stay disarmed", minimalSpec + ", armed: false", minimalSpec + ", armed: false", ""},
		{"add a marker", full, full + `, markers: [{time: "2026-12-21T19:42:10Z", label: intro}]`, ""},
		{"add a marker after the end", full + ", armed: false", full + `, armed: false, markers: [{time: "2026-12-21T19:42:10Z", label: intro}]`, ""},
		{"add a limit", minimalSpec, minimalSpec + ", maxDuration: 1h", ""},
		{"another limit", minimalSpec + ", maxDuration: 1h", minimalSpec + ", maxDuration: 2h", ""},
		{"another studio", minimalSpec, strings.Replace(minimalSpec, "practice-room", "garage", 1), "studio can't change"},
		{"another outbox", minimalSpec, strings.Replace(minimalSpec, "claimName: outbox", "claimName: other", 1), "outbox can't change"},
		{"another archive", minimalSpec, strings.Replace(minimalSpec, "claimName: recordings", "claimName: other", 1), "archive can't change"},
		{"other channels", full, strings.Replace(full, "drums", "vocal", 1), "channels can't change"},
		{"channels added", minimalSpec, minimalSpec + ", channels: {include: [drums]}", "channels can't change"},
		{"channels removed", minimalSpec + ", channels: {include: [drums]}", minimalSpec, "channels can't change"},
		{"another time zone", full, strings.Replace(full, "UTC", "Europe/Paris", 1), "timeZone can't change"},
		{"a time zone added", minimalSpec, minimalSpec + ", timeZone: UTC", "timeZone can't change"},
		{"a time zone removed", minimalSpec + ", timeZone: UTC", minimalSpec, "timeZone can't change"},
		{"a song added", minimalSpec, minimalSpec + ", song: harbor-lights", "song can't change"},
		{"a song removed", minimalSpec + ", song: harbor-lights", minimalSpec, "song can't change"},
		{"another song", minimalSpec + ", song: harbor-lights", minimalSpec + ", song: boathouse-lamp", "song can't change"},
		{"a clock added", minimalSpec, minimalSpec + ", clock: {recorder: practice}", "clock can't change"},
		{"chords added", minimalSpec, minimalSpec + ", chords: {inputs: [vocal]}", "chords can't change"},
		{"chords removed", minimalSpec + ", chords: {inputs: [vocal]}", minimalSpec, "chords can't change"},
		{"other chords", minimalSpec + ", chords: {inputs: [vocal]}", minimalSpec + ", chords: {inputs: [guitar]}", "chords can't change"},
		{"a clock removed", minimalSpec + ", clock: {recorder: practice}", minimalSpec, "clock can't change"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expectErrors(t, validateObject(t, withSpecYAML(t, "{"+c.after+"}"), withSpecYAML(t, "{"+c.before+"}")), c.want)
		})
	}
}

func TestTheSchemaOfARecorder(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, spec, want string }{
		{"minimal", minimalSpec, ""},
		{"every field", minimalSpec + ", timeZone: America/New_York, maxDuration: 12h, channels: {include: [drums], exclude: [snare]}, screen: {resourceClaimTemplateName: practice-screen, darkAfter: 1h30m}, live: {levels: true, notes: true}, tuner: {inputs: [vocal], playback: computer, referenceHertz: 442}, chords: {inputs: [phone]}, playAlong: {backingTrack: phone, model: {image: 'registry.example.com/a:1'}, without: [vocals]}", ""},
		{"a screen that is never dark", minimalSpec + ", screen: {resourceClaimTemplateName: a, darkAfter: 0s}", ""},
		{"a dark time without a unit", minimalSpec + `, screen: {resourceClaimTemplateName: a, darkAfter: "10"}`, "darkAfter"},
		{"a negative dark time", minimalSpec + ", screen: {resourceClaimTemplateName: a, darkAfter: -10m}", "darkAfter"},
		{"an empty dark time", minimalSpec + `, screen: {resourceClaimTemplateName: a, darkAfter: ""}`, "darkAfter"},
		{"a screen without a claim template", minimalSpec + ", screen: {}", "resourceClaimTemplateName"},
		{"a tuner with the usual pitch", minimalSpec + ", tuner: {}", ""},
		{"a tuner without a screen", minimalSpec + ", tuner: {referenceHertz: 415}", ""},
		{"the lowest pitch", minimalSpec + ", tuner: {referenceHertz: 380}", ""},
		{"the highest pitch", minimalSpec + ", tuner: {referenceHertz: 480}", ""},
		{"a pitch that is too low", minimalSpec + ", tuner: {referenceHertz: 379}", "referenceHertz"},
		{"a pitch that is too high", minimalSpec + ", tuner: {referenceHertz: 481}", "referenceHertz"},
		{"a tuner of some inputs", minimalSpec + ", tuner: {inputs: [guitar, vocal]}", ""},
		{"a tuner with a playback", minimalSpec + ", tuner: {playback: computer}", ""},
		{"a playback of the tuner without a name", minimalSpec + ", tuner: {playback: ''}", "playback"},
		{"a tuner of no input", minimalSpec + ", tuner: {inputs: []}", "inputs"},
		{"an input of the tuner twice", minimalSpec + ", tuner: {inputs: [guitar, guitar]}", "once"},
		{"a chord finder", minimalSpec + ", chords: {inputs: [phone, guitar, sound-module]}", ""},
		{"a chord finder without an input", minimalSpec + ", chords: {inputs: []}", "inputs"},
		{"an input of the chord finder with a name that no Studio can have", minimalSpec + ", chords: {inputs: [My Guitar]}", "inputs"},
		{"an input of the chord finder twice", minimalSpec + ", chords: {inputs: [phone, guitar, phone]}", "once"},
		{"more inputs than a chord finder can hear", minimalSpec + ", chords: {inputs: [a, b, c, d, e, f, g, h, i]}", "inputs"},
		{"a model of the chord finder", minimalSpec + ", chords: {model: {image: 'registry.example.com/chords:1'}}", ""},
		{"a model of the chord finder without an image", minimalSpec + ", chords: {model: {image: ''}}", "image"},
		{"a pitch with a fraction", minimalSpec + ", tuner: {referenceHertz: 440.5}", "referenceHertz"},
		{"what the keys leave behind when somebody takes playAlong out of the manifest", minimalSpec + ", playAlong: {without: [vocals]}", ""},
		{"no part that is out", minimalSpec + ", playAlong: {backingTrack: phone, without: []}", ""},
		{"a backing track with a name that no Studio can have", minimalSpec + ", playAlong: {backingTrack: My Phone}", "backingTrack"},
		{"a model without an image", minimalSpec + ", playAlong: {model: {image: ''}}", "image"},
		{"a part without a name", minimalSpec + ", playAlong: {without: ['']}", "without"},
		{"layers", minimalSpec + ", layers: {playback: computer, roundTrip: 6.08ms}", ""},
		{"layers that nobody measured", minimalSpec + ", layers: {playback: computer}", ""},
		{"layers without a playback", minimalSpec + ", layers: {roundTrip: 6ms}", "playback"},
		{"layers on a backing track, as older releases had it", minimalSpec + ", layers: {backingTrack: phone}", "playback"},
		{"a clock", minimalSpec + ", clock: {name: band, playback: computer, beatsPerMinute: 92.5, beats: 6, unit: 8, startAt: '2026-12-29T20:14:07.25Z', stopImmediately: true}", ""},
		{"the order of the Sequencers", minimalSpec + ", clock: {name: band, playback: computer, sequencers: [drums, bass]}", ""},
		{"a Sequencer with a name that no object can have", minimalSpec + ", clock: {sequencers: [My Drums]}", "sequencers"},
		{"what the keys leave behind when somebody takes clock out of the manifest", minimalSpec + ", clock: {beatsPerMinute: 96, beats: 4, unit: 4, startAt: '2026-12-29T20:14:07Z'}", ""},
		{"a tempo that is too slow", minimalSpec + ", clock: {beatsPerMinute: 39}", "beatsPerMinute"},
		{"the fastest eighths", minimalSpec + ", clock: {beatsPerMinute: 480, beats: 6, unit: 8}", ""},
		{"a tempo that is too fast", minimalSpec + ", clock: {beatsPerMinute: 481}", "beatsPerMinute"},
		{"a bar without a beat", minimalSpec + ", clock: {beats: 0}", "beats"},
		{"a unit that no meter has", minimalSpec + ", clock: {unit: 3}", "unit"},
		{"a start that Go can't read", minimalSpec + ", clock: {startAt: '2026-12-29t20:14:07z'}", "startAt"},
		{"a clock with a name that no object can have", minimalSpec + ", clock: {name: My Band}", "name"},
		{"a round trip in another unit", minimalSpec + ", layers: {playback: computer, roundTrip: 6us}", "roundTrip"},
		{"pads with the usual keys", minimalSpec + ", pads: {port: keys, channel: 10}", ""},
		{"pads with keys of their own", minimalSpec + `, pads: {port: keys, channel: 1, keys: [{note: 0, key: space}, {note: 127, key: "["}, {note: 60, key: space, label: "13"}]}`, ""},
		{"pads without a port", minimalSpec + ", pads: {channel: 10}", "port"},
		{"pads without a channel", minimalSpec + ", pads: {port: keys}", "channel"},
		{"pads on a channel that MIDI doesn't have", minimalSpec + ", pads: {port: keys, channel: 17}", "channel"},
		{"no pad has a key", minimalSpec + ", pads: {port: keys, channel: 10, keys: []}", "keys"},
		{"a pad with two keys", minimalSpec + ", pads: {port: keys, channel: 10, keys: [{note: 40, key: space}, {note: 40, key: enter}]}", "keys"},
		{"a note that MIDI doesn't have", minimalSpec + ", pads: {port: keys, channel: 10, keys: [{note: 128, key: space}]}", "note"},
		{"a label that has no place on the page", minimalSpec + ", pads: {port: keys, channel: 10, keys: [{note: 40, key: space, label: record}]}", "label"},
		{"a pad for a digit", minimalSpec + ", pads: {port: keys, channel: 10, keys: [{note: 40, key: \"1\"}]}", "key"},
		{"no archive", "studio: practice-room, outbox: {claimName: a}", "archive"},
		{"a limit without a unit", minimalSpec + `, maxDuration: "12"`, "maxDuration"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := withSpecYAML(t, "{"+c.spec+"}")
			next["kind"] = recording.RecorderKind
			expectErrors(t, validateObject(t, next, nil), c.want)
		})
	}
}

// A session of another Studio would stay on without a screen, and the key
// would start a second one.
func TestWhatCanChangeInARecorder(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, after, want string }{
		{"another studio", strings.Replace(minimalSpec, "practice-room", "garage", 1), "studio can't change"},
		{"everything else", "studio: practice-room, outbox: {claimName: b}, archive: {claimName: c}, channels: {include: [drums]}, timeZone: UTC, maxDuration: 1h, screen: {resourceClaimTemplateName: x}", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, after := withSpecYAML(t, "{"+minimalSpec+"}"), withSpecYAML(t, "{"+c.after+"}")
			before["kind"], after["kind"] = recording.RecorderKind, recording.RecorderKind
			expectErrors(t, validateObject(t, after, before), c.want)
		})
	}
}

// A person can forget to press the key again, so a Recorder has a limit
// unless somebody chose none. A Recording has none unless somebody set one.
func TestTheDefaultOfTheTimeLimit(t *testing.T) {
	t.Parallel()
	for kind, want := range map[string]any{recording.Kind: nil, recording.RecorderKind: "12h"} {
		t.Run(kind, func(t *testing.T) {
			next := withSpecYAML(t, "{"+minimalSpec+"}")
			defaulting.Default(next, structuralSchema(t, crdOf[kind]))
			if got := next["spec"].(map[string]any)["maxDuration"]; got != want {
				t.Errorf("the default is %v, want %v", got, want)
			}
		})
	}
}

func TestTheScreenGoesDarkUnlessSomebodyChoseNever(t *testing.T) {
	t.Parallel()
	next := withSpecYAML(t, "{"+minimalSpec+", screen: {resourceClaimTemplateName: practice-screen}}")
	defaulting.Default(next, structuralSchema(t, recordersCRD))
	if got := next["spec"].(map[string]any)["screen"].(map[string]any)["darkAfter"]; got != "10m" {
		t.Errorf("the default is %v, want 10m", got)
	}
}

func TestATunerUsesTheUsualPitchUnlessSomebodyChoseAnother(t *testing.T) {
	t.Parallel()
	next := withSpecYAML(t, "{"+minimalSpec+", tuner: {}}")
	defaulting.Default(next, structuralSchema(t, recordersCRD))
	if got := next["spec"].(map[string]any)["tuner"].(map[string]any)["referenceHertz"]; fmt.Sprint(got) != "440" {
		t.Errorf("the default is %v, want 440", got)
	}
}

// A key that the API server takes and control doesn't know would do nothing, and
// nobody would hear why.
func TestAPadCanHaveEveryKeyOfAPage(t *testing.T) {
	t.Parallel()
	names := slices.Collect(maps.Values(keyNames))
	names = slices.DeleteFunc(names, func(name string) bool { return name == "digit" })
	pads := structuralSchema(t, recordersCRD).Properties["spec"].Properties["pads"]
	var accepted []string
	for _, each := range pads.Properties["keys"].Items.Properties["key"].ValueValidation.Enum {
		accepted = append(accepted, each.Object.(string))
	}
	slices.Sort(names)
	slices.Sort(accepted)
	if !slices.Equal(names, accepted) {
		t.Errorf("a pad can have the keys\n%q\nand the pages know\n%q", accepted, names)
	}
	for _, pad := range (recording.Pads{}).Mapped() {
		if !slices.Contains(accepted, pad.Key) {
			t.Errorf("the default has the key %q, which nobody can write", pad.Key)
		}
	}
}

// Go has to read every limit that the API server accepts. Otherwise the
// session would have no limit, and nobody would know.
func TestGoReadsTheLongestTimeLimit(t *testing.T) {
	t.Parallel()
	const limit = "99999h99999m99999s"
	expectErrors(t, validateObject(t, withSpecYAML(t, "{"+minimalSpec+", maxDuration: "+limit+"}"), nil), "")
	if _, limited := (recording.Spec{MaxDuration: limit}).TimeLimit(); !limited {
		t.Errorf("Go can't read %s", limit)
	}
}

// A field of a Recorder's session that a Recording doesn't have would get
// lost at the key press.
func TestARecordingAcceptsTheSettingsOfARecorder(t *testing.T) {
	t.Parallel()
	created := practice(showing(true, true), tuning, playingAlong, findingChords("phone"), layering, padded, clocking)
	next := clone(created.NewRecording("practice-2026-12-21-191502"))
	expectErrors(t, validateObject(t, next, nil), "")
	if got := next["spec"].(object)["clock"]; !reflect.DeepEqual(got, object{"recorder": recorderName}) {
		t.Errorf("clock is %v in the Recording, want the name of the Recorder", got)
	}
	delete(next["spec"].(object), "clock")
	settings := clone(created)["spec"].(object)
	for _, field := range []string{"screen", "live", "tuner", "playAlong", "layers", "pads", "clock"} {
		delete(settings, field)
		if held, copied := next["spec"].(object)[field]; copied {
			t.Errorf("the Recording has %s, %v", field, held)
		}
	}
	for field, want := range settings {
		if got := next["spec"].(object)[field]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s is %v in the Recording, want %v", field, got, want)
		}
	}
}

func TestTheSchemaKeepsTheStatusOfARecorder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		expectNothingPruned(t, clone(w.recorder(t)))
	})
}

// Together, these objects have every field that the operator writes.
func TestTheSchemaKeepsWhatTheOperatorWrites(t *testing.T) {
	t.Parallel()
	noChords := jobRun{chords: &jobRun{exitCode: exitRetry, message: "{}"}}
	cases := map[string][]jobRun{
		"an archived session": {archives(t), namesChords(t)},
		"a failed archive":    {failsToCopy()},
		"chords that failed":  {archives(t), noChords},
	}
	for name, runs := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t, namingChords("vocal", "banjo"), func(r *recording.Recording) { r.Spec.Markers = secondChorus() })
				w.nextJobs(runs...)
				w.disarm()
				expectNothingPruned(t, clone(w.recording(t)))
			})
		})
	}
}

// expectNothingPruned checks that the API server stores every field of an
// object that the operator wrote.
func expectNothingPruned(t *testing.T, written object) {
	t.Helper()
	path := crdOf[written["kind"].(string)]
	expectErrors(t, validateObject(t, written, nil), "")
	options := structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}
	if pruned := pruning.PruneWithOptions(written, structuralSchema(t, path), true, options); len(pruned) > 0 {
		t.Errorf("the API server prunes %v, which %s doesn't define", pruned, path)
	}
}

// The address is there only while the recorder runs, so the objects above
// don't have it.
func TestTheSchemaKeepsTheRecordersAddress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		expectNothingPruned(t, clone(w.recording(t)))
	})
}

// The operator reads and writes a marker's time with Go's time.Time. That
// refuses some of what the API server takes for a date-time: it can't read
// a lowercase t or z, and can't write an offset of 24 hours.
func TestTheSchemaRefusesATimeThatGoCantUse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		time     string
		accepted bool
	}{
		{"2026-12-21T19:42:10Z", true},
		{"2026-12-21T19:42:10.123456789Z", true},
		{"2026-12-21T19:42:10-05:00", true},
		{"2026-12-21T19:42:10+05:45", true},
		{"2024-02-29T00:00:00+23:59", true},
		{"2026-12-21t19:42:10Z", false},
		{"2026-12-21T19:42:10z", false},
		{"2026-12-21T19:42:10,5Z", false},
		{"2026-12-21T19:42:10+24:00", false},
		{"2026-12-21T19:42:10+05:60", false},
		{"2026-12-21T19:42:10+0500", false},
		{"2026-12-21T19:42:10", false},
		{"2026-12-21 19:42:10Z", false},
		{"2026-12-21T24:00:00Z", false},
		{"2026-12-21T9:42:10Z", false},
		{"2026-12-31T23:59:60Z", false},
		{"2026-02-29T00:00:00Z", false},
		{"2026-04-31T00:00:00Z", false},
		{"2026-13-01T00:00:00Z", false},
		{"2026-12-21", false},
	}
	for _, c := range cases {
		t.Run(c.time, func(t *testing.T) {
			errs := validateObject(t, withSpecYAML(t, "{"+minimalSpec+`, markers: [{time: "`+c.time+`", label: intro}]}`), nil)
			if accepted := len(errs) == 0; accepted != c.accepted {
				t.Errorf("the schema accepts it: %v, want %v. The errors are %v", accepted, c.accepted, errs)
			}
			if !c.accepted {
				return
			}
			var decoded time.Time
			if err := json.Unmarshal([]byte(`"`+c.time+`"`), &decoded); err != nil {
				t.Errorf("Go can't read it: %v", err)
			}
			if _, err := json.Marshal(decoded); err != nil {
				t.Errorf("Go can't write it: %v", err)
			}
		})
	}
}

// kubectl takes a word such as studio for a category before it looks for
// a kind. With a category that is also the name of a kind,
// `kubectl get studio practice-room` fails, because it asks for one object
// of several kinds. The kinds of studio-operator are in the same cluster.
func TestNoCategoryIsTheNameOfAKind(t *testing.T) {
	t.Parallel()
	own, _ := filepath.Glob("deploy/*-crd.yaml")
	studios, _ := filepath.Glob("../studio-operator/deploy/*-crd.yaml")
	if len(own) == 0 || len(studios) == 0 {
		t.Fatal("the CRDs of one of the operators are missing")
	}
	names := map[string]string{}
	for _, path := range append(studios, own...) {
		crd := loadCRD(t, path).Spec.Names
		for _, name := range append([]string{crd.Singular, crd.Plural, strings.ToLower(crd.Kind)}, crd.ShortNames...) {
			names[name] = crd.Kind
		}
	}
	for _, path := range own {
		for _, category := range loadCRD(t, path).Spec.Names.Categories {
			if kind, taken := names[category]; taken {
				t.Errorf("%s has the category %s, which is also the name of the kind %s", path, category, kind)
			}
		}
	}
}
