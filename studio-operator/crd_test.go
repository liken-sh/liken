package main

// These tests run objects through the CRDs' own schemas, with the
// validators and the pruning code of the API server. A schema edit that
// rejects a valid object, accepts an invalid one, or prunes a field the
// operator writes fails here.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	studiosCRD = "deploy/studios-crd.yaml"
	mixersCRD  = "deploy/mixers-crd.yaml"
)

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
	cases := []struct {
		path, kind, plural string
		scope              apiextensionsv1.ResourceScope
	}{
		{studiosCRD, studio.StudioKind, "studios", apiextensionsv1.NamespaceScoped},
		{mixersCRD, studio.MixerKind, "mixers", apiextensionsv1.ClusterScoped},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			crd := loadCRD(t, c.path)
			names := crd.Spec.Names
			if crd.Spec.Group != studio.APIGroup || names.Kind != c.kind || names.Plural != c.plural || crd.Spec.Scope != c.scope {
				t.Errorf("the CRD is %s %s %s in %s, want %s %s %s in %s", crd.Spec.Scope, names.Kind, names.Plural, crd.Spec.Group, c.scope, c.kind, c.plural, studio.APIGroup)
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

func validateObject(t *testing.T, path string, object map[string]any) field.ErrorList {
	t.Helper()
	validator, _, err := validation.NewSchemaValidator(internalSchema(t, path))
	if err != nil {
		t.Fatalf("building the schema validator: %v", err)
	}
	errs := validation.ValidateCustomResource(field.NewPath(""), object, validator)
	structural := structuralSchema(t, path)
	if rules := celschema.NewValidator(structural, true, celconfig.PerCallLimit); rules != nil {
		celErrs, _ := rules.Validate(t.Context(), field.NewPath(""), structural, object, nil, celconfig.RuntimeCELCostBudget)
		errs = append(errs, celErrs...)
	}
	return errs
}

// expectSpec checks that a CRD accepts a spec in YAML when want is
// empty, and otherwise refuses it with an error that contains want.
func expectSpec(t *testing.T, path, kind, spec, want string) {
	t.Helper()
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(spec), &parsed); err != nil {
		t.Fatalf("decoding the spec: %v", err)
	}
	expectObject(t, path, map[string]any{
		"apiVersion": studio.APIVersion, "kind": kind, "metadata": map[string]any{"name": "example"}, "spec": parsed,
	}, want)
}

// expectObject does the same with a whole object.
func expectObject(t *testing.T, path string, object map[string]any, want string) {
	t.Helper()
	errs := validateObject(t, path, object)
	if want == "" && len(errs) > 0 {
		t.Errorf("the schema refuses the object: %v", errs)
	}
	if want != "" && (len(errs) == 0 || !strings.Contains(errs.ToAggregate().Error(), want)) {
		t.Errorf("the schema returned %v, want an error that contains %q", errs, want)
	}
}

func TestTheStudioSchema(t *testing.T) {
	const channels = "channels: [{number: 1, name: kick}]"
	const instrumentBase = "{sources: [{mixer: rack, " + channels + "}], "
	const computer = "playback: [{name: computer, mixer: rack, channels: [15, 16]}]"
	const instrument = "{sources: [{mixer: rack, " + channels + "}], instruments: ["
	cases := []struct{ name, spec, want string }{
		{"a mixer", "sources: [{mixer: rack, " + channels + "}]", ""},
		{"a named source", "sources: [{name: desk, source: {class: audio-source, selector: 'true'}, " + channels + "}]", ""},
		{"groups", "{sources: [{mixer: rack, " + channels + "}], groups: [{name: drums, members: [kick]}]}", ""},
		{"an instrument with a synthesizer", instrument + "{name: synth, synthesizer: jv-2080, playedFrom: [{name: keys, selector: 'true'}], returns: [kick]}]}", ""},
		{"an instrument with a port", instrument + "{name: synth, port: {class: midi-port, selector: 'true'}}]}", ""},
		{"an instrument with neither", instrument + "{name: synth, returns: [kick]}]}", "either synthesizer or port"},
		{"an instrument with both", instrument + "{name: synth, synthesizer: jv-2080, port: {selector: 'true'}}]}", "either synthesizer or port"},
		{"a keyboard with the name of the instrument's port", instrument + "{name: synth, synthesizer: jv-2080, playedFrom: [{name: in, selector: 'true'}]}]}", "own ports"},
		{"a keyboard with no selector", instrument + "{name: synth, synthesizer: jv-2080, playedFrom: [{name: keys}]}]}", "selector"},
		{"playback", instrumentBase + computer + "}", ""},
		{"playback of one channel with a class", instrumentBase + "playback: [{name: click, mixer: rack, channels: [14], class: audio-return}]}", ""},
		{"playback with no name", instrumentBase + "playback: [{mixer: rack, channels: [15]}]}", "name"},
		{"playback with no mixer", instrumentBase + "playback: [{name: computer, channels: [15]}]}", "mixer"},
		{"playback with no channels", instrumentBase + "playback: [{name: computer, mixer: rack}]}", "channels"},
		{"three playback channels", instrumentBase + "playback: [{name: computer, mixer: rack, channels: [14, 15, 16]}]}", "channels"},
		{"playback channel 0", instrumentBase + "playback: [{name: computer, mixer: rack, channels: [0]}]}", "greater than or equal to 1"},
		{"a backing track", instrumentBase + computer + ", backingTracks: [{name: phone, channels: [a, b], playback: computer}]}", ""},
		{"two backing tracks with one playback", instrumentBase + computer + ", backingTracks: [{name: phone, channels: [a, b], playback: computer}, {name: tablet, channels: [c, d], playback: computer}]}", ""},
		{"a backing track with no playback", instrumentBase + "backingTracks: [{name: phone, channels: [a]}]}", ""},
		{"a backing track with no channels", instrumentBase + computer + ", backingTracks: [{name: layers, playback: computer}]}", "channels"},
		{"three channels", instrumentBase + "backingTracks: [{name: phone, channels: [a, b, c]}]}", "channels"},
		{"no channels of a track", instrumentBase + "backingTracks: [{name: phone, channels: []}]}", "channels"},
		{"a playback that isn't there", instrumentBase + computer + ", backingTracks: [{name: phone, channels: [a, b], playback: tablet}]}", "is the name of an entry of playback"},
		{"a playback in a studio with none", instrumentBase + "backingTracks: [{name: phone, channels: [a, b], playback: computer}]}", "is the name of an entry of playback"},
		{"one channel and two of its playback", instrumentBase + computer + ", backingTracks: [{name: phone, channels: [a], playback: computer}]}", "as many channels as its playback"},
		{"no sources", "sources: []", "sources"},
		{"a mixer and a source", "sources: [{mixer: rack, name: desk, source: {class: a, selector: b}, " + channels + "}]", "either mixer or source"},
		{"neither", "sources: [{" + channels + "}]", "either mixer or source"},
		{"a source with no name", "sources: [{source: {class: a, selector: b}, " + channels + "}]", "needs a name"},
		{"a mixer with a name", "sources: [{mixer: rack, name: desk, " + channels + "}]", "takes the name of the Mixer"},
		{"a source with no selector", "sources: [{name: desk, source: {class: a}, " + channels + "}]", "selector"},
		{"no channels", "sources: [{mixer: rack, channels: []}]", "channels"},
		{"channel 0", "sources: [{mixer: rack, channels: [{number: 0, name: kick}]}]", "greater than or equal to 1"},
		{"a name with a space", "sources: [{mixer: rack, channels: [{number: 1, name: Kick In}]}]", "name"},
		{"an empty group", "{sources: [{mixer: rack, " + channels + "}], groups: [{name: drums, members: []}]}", "members"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { expectSpec(t, studiosCRD, studio.StudioKind, c.spec, c.want) })
	}
}

func TestTheMixerSchema(t *testing.T) {
	const source = "source: {class: audio-source, selector: 'true'}"
	cases := []struct{ name, spec, want string }{
		{"a driver block", "{" + source + ", behringer: {address: mixer.example.com}}", ""},
		{"no driver block", "{" + source + "}", "exactly one driver block"},
		{"no source", "behringer: {address: mixer.example.com}", "source"},
		{"no address", "{" + source + ", behringer: {}}", "address"},
		{"an empty address", "{" + source + ", behringer: {address: ''}}", "address"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { expectSpec(t, mixersCRD, studio.MixerKind, c.spec, c.want) })
	}
}

func TestTheSchemaOfACommandOfAMixer(t *testing.T) {
	const command = "{id: 7f0c, at: '2026-12-28T20:14:03Z', muted: true}"
	cases := []struct{ name, mute, want string }{
		{"an input", "{'9': " + command + "}", ""},
		{"two inputs and aux", "{'9': " + command + ", '16': " + command + ", aux: " + command + "}", ""},
		{"input 0", "{'0': " + command + "}", "number of an input, or aux"},
		{"a name", "{vocal: " + command + "}", "number of an input, or aux"},
		{"no state", "{'9': {id: 7f0c, at: '2026-12-28T20:14:03Z'}}", "muted"},
		{"no id", "{'9': {at: '2026-12-28T20:14:03Z', muted: true}}", "id"},
		{"a time that Go can't read", "{'9': {id: 7f0c, at: '2026-12-28T20:14:03', muted: true}}", "at"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			object := clone(rackMixer())
			var mute map[string]any
			if err := yaml.Unmarshal([]byte(c.mute), &mute); err != nil {
				t.Fatal(err)
			}
			object["status"] = map[string]any{"commands": map[string]any{"mute": mute}}
			expectObject(t, mixersCRD, object, c.want)
		})
	}
}

// The status that the operator writes for a mixer that it has read, and
// for a Studio that uses it, has every field that the types have.
func TestTheSchemasKeepWhatTheOperatorWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.mixer.Preset("/ch/15/preamp/rtnsw", 1)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		w.mixer.Preset("/routing/usb/01/pos", 10)
		w.api.put(classesPath, deviceClass(sinkClass, `device.driver == "audio.liken.sh"`))
		w.api.put(slicesPath, slice("node-1", rackCard(), rackSink()))
		w.api.put(studio.StudiosPath, withSynth(withDesk(phoneRoom())))
		commanded := rackMixer()
		somebodyMutes(&commanded)
		w.api.put(studio.MixersPath, commanded)
		w.run(t)
		written := map[string]map[string]any{
			mixersCRD:  clone(w.api.mixer(t, "rack")),
			studiosCRD: clone(w.api.studio(t, "practice-room")),
		}
		for path, object := range written {
			if errs := validateObject(t, path, object); len(errs) > 0 {
				t.Errorf("%s refuses the operator's object: %v", path, errs)
			}
			options := structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}
			if pruned := pruning.PruneWithOptions(object, structuralSchema(t, path), true, options); len(pruned) > 0 {
				t.Errorf("the API server prunes %v, which %s doesn't define", pruned, path)
			}
		}
	})
}

// A claim needs a class, and most people use the one that the manual of
// midi-operator creates.
func TestTheClassOfAPortHasADefault(t *testing.T) {
	spec := structuralSchema(t, studiosCRD).Properties["spec"]
	instrument := spec.Properties["instruments"].Items.Properties
	for where, class := range map[string]structuralschema.Structural{
		"port": instrument["port"].Properties["class"], "playedFrom": instrument["playedFrom"].Items.Properties["class"],
	} {
		if class.Default.Object != studio.DefaultPortClass {
			t.Errorf("the default class of %s is %v, want %s", where, class.Default.Object, studio.DefaultPortClass)
		}
	}
}

// kubectl takes a word such as studio for a category before it looks for
// a kind. With a category that is also the name of a kind,
// `kubectl get studio practice-room` fails, because it asks for one object
// of several kinds.
func TestNoCategoryIsTheNameOfAKind(t *testing.T) {
	paths, _ := filepath.Glob("deploy/*-crd.yaml")
	names := map[string]string{}
	for _, path := range paths {
		crd := loadCRD(t, path).Spec.Names
		for _, name := range append([]string{crd.Singular, crd.Plural, strings.ToLower(crd.Kind)}, crd.ShortNames...) {
			names[name] = crd.Kind
		}
	}
	if len(names) == 0 {
		t.Fatal("deploy/ has no CRD")
	}
	for _, path := range paths {
		for _, category := range loadCRD(t, path).Spec.Names.Categories {
			if kind, taken := names[category]; taken {
				t.Errorf("%s has the category %s, which is also the name of the kind %s", path, category, kind)
			}
		}
	}
}
