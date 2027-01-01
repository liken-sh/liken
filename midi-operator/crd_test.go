package main

// These tests run objects through the CRDs' own schemas, with the
// validators and the pruning code of the API server. A schema edit that
// rejects a valid object, accepts an invalid one, or prunes a field the
// operator writes fails here.

import (
	"os"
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

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	portsCRD        = "deploy/midiports-crd.yaml"
	connectionsCRD  = "deploy/midiconnections-crd.yaml"
	synthesizersCRD = "deploy/synthesizers-crd.yaml"
	clocksCRD       = "deploy/midiclocks-crd.yaml"
	sequencersCRD   = "deploy/sequencers-crd.yaml"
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
	const cluster = apiextensionsv1.ClusterScoped
	cases := []struct {
		path, kind, plural string
		scope              apiextensionsv1.ResourceScope
	}{
		{portsCRD, portKind, portsResource.Resource, cluster},
		{connectionsCRD, connectionKind, connectionsResource.Resource, cluster},
		{synthesizersCRD, synthesizerKind, synthesizersResource.Resource, cluster},
		{clocksCRD, clockKind, clocksResource.Resource, cluster},
		{sequencersCRD, sequencerKind, sequencersResource.Resource, apiextensionsv1.NamespaceScoped},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			crd := loadCRD(t, c.path)
			names := crd.Spec.Names
			if crd.Spec.Group != domain || names.Kind != c.kind || names.Plural != c.plural || crd.Spec.Scope != c.scope {
				t.Errorf("the CRD is %s %s %s in %s, want %s %s %s in %s", crd.Spec.Scope, names.Kind, names.Plural, crd.Spec.Group, c.scope, c.kind, c.plural, domain)
			}
			// The pod on each machine selects by this field.
			if fields := crd.Spec.Versions[0].SelectableFields; len(fields) != 1 || fields[0].JSONPath != ".status.node" {
				t.Errorf("the selectable fields are %+v, want .status.node", fields)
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

func TestTheMidiConnectionSchema(t *testing.T) {
	const from, to = "from: {selector: 'true'}", "to: {selector: 'true'}"
	cases := []struct{ name, spec, want string }{
		{"both ends", "{" + from + ", " + to + "}", ""},
		{"no from", "{" + to + "}", "from"},
		{"no to", "{" + from + "}", "to"},
		{"no selector", "{" + from + ", to: {}}", "selector"},
		{"an empty selector", "{" + from + ", to: {selector: ''}}", "selector"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var spec map[string]any
			must(t, yaml.Unmarshal([]byte(c.spec), &spec))
			errs := validateObject(t, connectionsCRD, map[string]any{
				"apiVersion": apiVersion, "kind": connectionKind, "metadata": map[string]any{"name": "example"}, "spec": spec,
			})
			got := ""
			if len(errs) > 0 {
				got = errs.ToAggregate().Error()
			}
			if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
				t.Errorf("the schema returned %q, want an error that contains %q", got, c.want)
			}
		})
	}
}

// The API server keeps every field that the operator writes, for a
// connection that plays, one that the kernel refused, a Synthesizer, and a
// Sequencer on a clock.
func TestTheSchemasKeepWhatTheOperatorWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.router.plug(t, 3, "3-4", eightJacks)
		w.router.setBusy(sequencer.Address{Client: clientOf(3)}, true)
		w.declare("busy", keysSelector, `device.attributes["midi.liken.sh"].vendor == "0763" && device.attributes["midi.liken.sh"].port == 1`)
		settle()
		m := synthMatcher(t)
		instrument := reportSound(t, m, m.matchInstrument(t, onInterface()))
		instrument.Status.Commands.Select = &selectCommand{
			ID: "second", At: "2026-12-25T12:00:00Z", Part: 3, Patch: &soundChoice{Group: "PR-C", Number: 7},
		}
		written := map[string]map[string]any{
			synthesizersCRD: clone(instrument),
			portsCRD:        clone(stored[midiPort](t, w.api, portsPath, keysPort)),
			connectionsCRD:  clone(w.connection(t, "busy")),
		}
		s := withBass(t, nil)
		s.mustPrepare(t, s.schedule(t, "drums"))
		message, _ := playlist{
			[]pattern{{Name: "rock", Style: "rock", Program: 1, meter: meter{4, 4}, QuarterNotesPerMinute: 104, Form: "signpost"}},
			[]form{{Name: "signpost", Number: 2, meter: meter{4, 4}, DefaultFor: []string{"rock"}}},
		}.pack(longestTermination)
		s.setPodStatus("drums", runs(0, up, message))
		s.startEngine(t).play(2)
		s.respec(t, func(spec *sequencerSpec) { spec.Pattern, spec.Form, spec.Muted = "rock", "signpost", true })
		drums := s.sequencer(t)
		drums.Status.Pattern = "rock"
		written[sequencersCRD] = clone(drums)
		clock := stored[midiClock](t, s.api, clocksPath, "band")
		clock.Spec.Internal = &internalClock{QuarterNotesPerMinute: 96.5, meter: meter{6, 8}, Running: true}
		written[clocksCRD] = clone(clock)
		written[portsCRD+" "] = clone(stored[midiPort](t, s.api, portsPath, drumsPort))
		for path, object := range written {
			path = strings.TrimSpace(path)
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

func TestTheSynthesizerSchema(t *testing.T) {
	const in = "midiIn: {selector: 'true'}"
	cases := []struct{ name, spec, want string }{
		{"both ports", "{" + in + ", midiOut: {selector: 'true'}, roland: {deviceID: 32}}", ""},
		{"no return port", "{" + in + ", roland: {}}", ""},
		{"no driver", "{" + in + "}", "one driver"},
		{"no input", "{roland: {}}", "midiIn"},
		{"no selector", "{" + in + ", midiOut: {}, roland: {}}", "selector"},
		{"empty selector", "{midiIn: {selector: ''}, roland: {}}", "selector"},
		{"wire address", "{" + in + ", roland: {deviceID: 16}}", "deviceID"},
		{"device ID too high", "{" + in + ", roland: {deviceID: 33}}", "deviceID"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var spec map[string]any
			must(t, yaml.Unmarshal([]byte(c.spec), &spec))
			expectSynthSchema(t, map[string]any{"spec": spec}, c.want)
		})
	}
}

func expectSynthSchema(t *testing.T, object map[string]any, want string) {
	t.Helper()
	got := ""
	if errs := validateObject(t, synthesizersCRD, object); len(errs) > 0 {
		got = errs.ToAggregate().Error()
	}
	if (got == "") != (want == "") || !strings.Contains(got, want) {
		t.Errorf("the schema returned %q, want an error that contains %q", got, want)
	}
}

func TestTheSelectCommandSchema(t *testing.T) {
	const performance = "performance: {group: USER, number: 1}"
	const patch = "patch: {group: PR-C, number: 12}"
	cases := []struct{ name, targets, want string }{
		{"performance", performance, ""},
		{"patch", patch, ""},
		{"part", patch + ", part: 16", ""},
		{"neither", "", "performance"},
		{"both", performance + ", " + patch, "performance"},
		{"part of a performance", performance + ", part: 2", "part"},
		{"part too high", patch + ", part: 17", "part"},
		{"no group", "patch: {number: 3}", "group"},
		{"zero number", "patch: {group: PR-C, number: 0}", "number"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			object := clone(synthesizerObject{Metadata: metadata{Name: "rack"}, Spec: onInterface()})
			var status map[string]any
			must(t, yaml.Unmarshal([]byte("{commands: {select: {id: example, at: '2026-12-25T12:00:00Z', "+c.targets+"}}}"), &status))
			object["status"] = status
			expectSynthSchema(t, object, c.want)
		})
	}
}

func TestTheSynthesizerPrinterColumns(t *testing.T) {
	var columns []string
	for _, col := range loadCRD(t, synthesizersCRD).Spec.Versions[0].AdditionalPrinterColumns {
		if col.Priority == 0 {
			columns = append(columns, col.Name+" "+col.JSONPath)
		}
	}
	expectSame(t, "kubectl get synthesizers", columns, []string{
		"Model .status.model", "Mode .status.mode", "Selection .status.selection.name",
		`Reachable .status.conditions[?(@.type=="Reachable")].status`,
		"Age .metadata.creationTimestamp",
	})
}

// The form that plays is in the table while spec.form is empty, because it
// differs from one pattern to the next.
func TestTheSequencerPrinterColumns(t *testing.T) {
	var columns []string
	for _, col := range loadCRD(t, sequencersCRD).Spec.Versions[0].AdditionalPrinterColumns {
		if col.Priority == 0 {
			columns = append(columns, col.Name+" "+col.JSONPath)
		}
	}
	expectSame(t, "kubectl get sequencers", columns, []string{
		"Clock .spec.clock", "Channel .spec.plays.channel", "Pattern .spec.pattern", "Form .status.form", "Muted .spec.muted",
		`Ready .status.conditions[?(@.type=="Ready")].status`, `Reason .status.conditions[?(@.type=="Ready")].reason`,
		"Age .metadata.creationTimestamp",
	})
}

func TestTheMidiClockAndSequencerSchemas(t *testing.T) {
	const image, clock = "image: drums, clock: band, ", "plays: {synthesizer: rack, channel: 10}"
	long := strings.Repeat("a", 64)
	cases := []struct{ path, title, name, spec, want string }{
		{clocksCRD, "a clock for a program", "band", "{}", ""},
		{clocksCRD, "an internal clock", "band", "{internal: {quarterNotesPerMinute: 96.5, beats: 6, unit: 8, running: true}}", ""},
		{clocksCRD, "a tempo of 0", "band", "{internal: {quarterNotesPerMinute: 0}}", "quarterNotesPerMinute"},
		{clocksCRD, "a third note", "band", "{internal: {unit: 3}}", "unit"},
		{clocksCRD, "a long name", long[:41], "{}", "40"},
		{clocksCRD, "a name with a dot", "a.b", "{}", "40"},
		{sequencersCRD, "a synthesizer", "drums", "{" + image + clock + "}", ""},
		{sequencersCRD, "a selector", "drums", "{" + image + "plays: {selector: 'true', channel: 1}}", ""},
		{sequencersCRD, "both", "drums", "{" + image + "plays: {synthesizer: rack, selector: 'true', channel: 1}}", "either"},
		{sequencersCRD, "neither", "drums", "{" + image + "plays: {channel: 1}}", "either"},
		{sequencersCRD, "no channel", "drums", "{" + image + "plays: {synthesizer: rack}}", "channel"},
		{sequencersCRD, "the channel 17", "drums", "{" + image + "plays: {synthesizer: rack, channel: 17}}", "channel"},
		{sequencersCRD, "no clock", "drums", "{image: drums, " + clock + "}", "clock"},
		{sequencersCRD, "a long name", long, "{" + image + clock + "}", "63"},
		{sequencersCRD, "what it hears", "bass", "{" + image + clock + ", hears: [{name: chords, selector: 'true', channel: 1}, {name: kick, selector: 'true'}]}", ""},
		{sequencersCRD, "a form", "drums", "{" + image + clock + ", form: signpost}", ""},
		{sequencersCRD, "a form with a long name", "drums", "{" + image + clock + ", form: " + long + "}", "form"},
		{sequencersCRD, "files in a ConfigMap", "songs", "{" + image + clock + ", files: {configMap: {name: songs}}}", ""},
		{sequencersCRD, "files on a claim", "songs", "{" + image + clock + ", files: {persistentVolumeClaim: {claimName: songs}}}", ""},
		{sequencersCRD, "files in two places", "songs", "{" + image + clock + ", files: {configMap: {name: songs}, persistentVolumeClaim: {claimName: songs}}}", "one place"},
		{sequencersCRD, "files nowhere", "songs", "{" + image + clock + ", files: {}}", "one place"},
		{sequencersCRD, "an entry named clock", "bass", "{" + image + clock + ", hears: [{name: clock, selector: 'true'}]}", "clock"},
		{sequencersCRD, "an entry named out", "bass", "{" + image + clock + ", hears: [{name: out, selector: 'true'}]}", "out"},
		{sequencersCRD, "a name with a digit", "bass", "{" + image + clock + ", hears: [{name: chords1, selector: 'true'}]}", "name"},
		{sequencersCRD, "an entry without a selector", "bass", "{" + image + clock + ", hears: [{name: chords}]}", "selector"},
		{sequencersCRD, "a channel 0 to hear", "bass", "{" + image + clock + ", hears: [{name: chords, selector: 'true', channel: 0}]}", "channel"},
		{sequencersCRD, "five entries", "bass", "{" + image + clock + ", hears: [{name: a, selector: 'true'}, {name: b, selector: 'true'}, {name: c, selector: 'true'}, {name: d, selector: 'true'}, {name: e, selector: 'true'}]}", "hears"},
	}
	for _, c := range cases {
		t.Run(c.path+" "+c.title, func(t *testing.T) {
			var spec map[string]any
			must(t, yaml.Unmarshal([]byte(c.spec), &spec))
			got := ""
			if errs := validateObject(t, c.path, map[string]any{"metadata": map[string]any{"name": c.name}, "spec": spec}); len(errs) > 0 {
				got = errs.ToAggregate().Error()
			}
			if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
				t.Errorf("the schema returned %q, want an error that contains %q", got, c.want)
			}
		})
	}
}
