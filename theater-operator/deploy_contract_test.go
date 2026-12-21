package main

import (
	"os"
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

func readManifest(t *testing.T, path string, target any) {
	t.Helper()
	raw, err := os.ReadFile("deploy/" + path + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(raw, target); err != nil {
		t.Fatal(err)
	}
}

func TestElectionIdentity(t *testing.T) {
	var d appsv1.Deployment
	readManifest(t, "operator", &d)
	pod := d.Spec.Template.Spec
	if pod.ServiceAccountName != "theater-operator" || pod.HostNetwork || len(pod.Containers) != 1 {
		t.Fatalf("unexpected pod %v", pod)
	}
	got := map[string]string{}
	for _, v := range pod.Containers[0].Env {
		got[v.Name] = v.ValueFrom.FieldRef.FieldPath
	}
	want := map[string]string{"POD_NAME": "metadata.name", "POD_NAMESPACE": "metadata.namespace"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("environment %v, want %v", got, want)
	}
}

func roomSchema(t *testing.T) *apiextensions.JSONSchemaProps {
	t.Helper()
	var def v1.CustomResourceDefinition
	readManifest(t, "theaters-crd", &def)
	scheme := runtime.NewScheme()
	install.Install(scheme)
	var internal apiextensions.CustomResourceDefinition
	if err := scheme.Convert(&def, &internal, nil); err != nil {
		t.Fatal(err)
	}
	internal.Status.StoredVersions = []string{"v1alpha1"}
	if errs := crdvalidation.ValidateCustomResourceDefinition(t.Context(), &internal); len(errs) != 0 {
		t.Fatal(errs)
	}
	sub := def.Spec.Versions[0].Subresources
	if def.Spec.Scope != v1.NamespaceScoped || sub == nil || sub.Status == nil {
		t.Fatal("a Theater needs a namespace and status subresource")
	}
	var props apiextensions.JSONSchemaProps
	if err := scheme.Convert(def.Spec.Versions[0].Schema.OpenAPIV3Schema, &props, nil); err != nil {
		t.Fatal(err)
	}
	return &props
}

func TestRoomAdmission(t *testing.T) {
	props := roomSchema(t)
	structural, err := schema.NewStructural(props)
	if err != nil {
		t.Fatal(err)
	}
	validator, _, err := validation.NewSchemaValidator(props)
	if err != nil {
		t.Fatal(err)
	}
	rules := cel.NewValidator(structural, true, celconfig.PerCallLimit)
	ref := map[string]any{"name": "studio"}
	screen := func(wake map[string]any) map[string]any {
		return map[string]any{"televisionRef": ref, "displayRef": ref, "wake": wake}
	}
	settle := func(seconds int64) map[string]any {
		return screen(map[string]any{"strategy": "ReceiverFirst", "settleSeconds": seconds})
	}
	for _, tc := range []struct {
		name   string
		fields map[string]any
		valid  bool
	}{
		{"receiver alone", nil, true},
		{"screen", map[string]any{"televisionRef": ref, "displayRef": ref, "mode": "Control"}, true},
		{"parallel", screen(map[string]any{"strategy": "Parallel"}), true},
		{"receiver first", screen(map[string]any{"strategy": "ReceiverFirst"}), true},
		{"receiver first without TV", map[string]any{"wake": map[string]any{"strategy": "ReceiverFirst"}}, false},
		{"unknown order", screen(map[string]any{"strategy": "TelevisionFirst"}), false},
		{"settle in parallel", screen(map[string]any{"strategy": "Parallel", "settleSeconds": int64(0)}), false},
		{"settle without strategy", screen(map[string]any{"settleSeconds": int64(3)}), false},
		{"negative delay", settle(-1), false},
		{"no delay", settle(0), true},
		{"maximum delay", settle(5), true},
		{"excessive delay", settle(6), false},
		{"no display", map[string]any{"televisionRef": ref}, false},
		{"no television", map[string]any{"displayRef": ref}, false},
		{"no input", map[string]any{"input": ""}, false},
		{"no control", map[string]any{"controlRef": map[string]any{}}, false},
		{"typo", map[string]any{"mode": "Direct"}, false},
		{"speaker volume", map[string]any{"volume": map[string]any{"target": "Sinks"}}, true},
		{"zero step", map[string]any{"volume": map[string]any{"step": 0.0}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := map[string]any{"playerRef": ref, "receiverRef": ref, "controlRef": ref, "input": "MPLAY"}
			for k, v := range tc.fields {
				spec[k] = v
			}
			obj := map[string]any{"spec": spec}
			pruning.Prune(obj, structural, true)
			defaulting.Default(obj, structural)
			errs := validation.ValidateCustomResource(field.NewPath("theater"), obj, validator)
			extra, _ := rules.Validate(t.Context(), field.NewPath("theater"), structural, obj, nil, celconfig.RuntimeCELCostBudget)
			if (len(errs)+len(extra) == 0) != tc.valid {
				t.Errorf("valid=%t, got %v %v", tc.valid, errs, extra)
			}
		})
	}
}

func TestAPIServerPreservesTheBindingAndDefaultsToObservation(t *testing.T) {
	s, err := schema.NewStructural(roomSchema(t))
	if err != nil {
		t.Fatal(err)
	}
	ref := map[string]any{"name": "studio", "uid": "u"}
	binding := map[string]any{"session": "s", "player": ref, "control": ref, "receiver": ref, "television": ref, "display": ref}
	commands := map[string]any{
		"route":  map[string]any{"id": "wake", "input": "MPLAY", "power": "On", "soundMode": "STEREO"},
		"power":  map[string]any{"id": "tv", "power": "On", "display": "panel"},
		"show":   map[string]any{"id": "press", "display": "panel", "result": "Sent"},
		"volume": map[string]any{"id": "step", "at": "2026-12-01T22:01:00Z", "result": "Failed", "reason": "Disconnected"},
	}
	proposal := map[string]any{"trigger": "Playback", "proposed": "wake and select MPLAY"}
	status := map[string]any{"binding": binding, "commands": commands, "comparison": proposal}
	obj := map[string]any{"spec": map[string]any{}, "status": runtime.DeepCopyJSON(status)}
	old := obj["status"].(doc)["comparison"].(doc)
	old["verdict"], old["legacy"], old["lastMismatch"] = "Mismatch", "old action", "old disagreement"
	pruning.Prune(obj, s, true)
	defaulting.Default(obj, s)
	if !reflect.DeepEqual(obj["status"], status) {
		t.Errorf("pruned status %v", obj)
	}
	if obj["spec"].(map[string]any)["mode"] != "Observe" {
		t.Errorf("unsafe default %v", obj)
	}
	if got := obj["spec"].(map[string]any)["wake"]; !reflect.DeepEqual(got, map[string]any{"strategy": "Parallel"}) {
		t.Errorf("default wake %v, want Parallel without a delay", got)
	}
}
