package main

// These tests validate objects against the CRDs with the same code the
// API server uses: the structural schema validator for the shape of the
// object, and the CEL validator for the schema's
// x-kubernetes-validations rules. An example that the API server would
// refuse fails here.

import (
	"os"
	"slices"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

const (
	receiversCRD   = "deploy/receivers-crd.yaml"
	cecBusesCRD    = "deploy/cecbuses-crd.yaml"
	televisionsCRD = "deploy/televisions-crd.yaml"
)

func loadCRD(t *testing.T) *apiextensionsv1.CustomResourceDefinition {
	t.Helper()
	return loadCRDFrom(t, receiversCRD)
}

func loadCRDFrom(t *testing.T, path string) *apiextensionsv1.CustomResourceDefinition {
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

func TestCRDIdentity(t *testing.T) {
	t.Parallel()
	crd := loadCRD(t)

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"scope", string(crd.Spec.Scope), string(apiextensionsv1.ClusterScoped)},
		{"group", crd.Spec.Group, "equipment.liken.sh"},
		{"kind", crd.Spec.Names.Kind, "Receiver"},
		{"listKind", crd.Spec.Names.ListKind, "ReceiverList"},
		{"plural", crd.Spec.Names.Plural, "receivers"},
		{"singular", crd.Spec.Names.Singular, "receiver"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mustMatch(t, c.got, c.want)
		})
	}
}

func TestCRDHasOneServedStorageVersion(t *testing.T) {
	t.Parallel()
	crd := loadCRD(t)

	if len(crd.Spec.Versions) != 1 {
		t.Fatalf("the CRD has %d versions, want 1", len(crd.Spec.Versions))
	}
	v := crd.Spec.Versions[0]
	mustMatch(t, v.Name, "v1alpha1")
	if !v.Served {
		t.Error("version v1alpha1 is not served")
	}
	if !v.Storage {
		t.Error("version v1alpha1 is not the storage version")
	}
}

// The status subresource keeps this operator's status writes from
// changing the spec that a person declared.
func TestCRDHasAStatusSubresource(t *testing.T) {
	t.Parallel()
	crd := loadCRD(t)

	subresources := crd.Spec.Versions[0].Subresources
	if subresources == nil || subresources.Status == nil {
		t.Fatalf("subresources = %+v, want a status subresource", subresources)
	}
}

func TestCRDSchema(t *testing.T) {
	t.Parallel()
	crd := loadCRD(t)
	schema := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	spec := schema.Properties["spec"]

	t.Run("a Receiver carries a spec", func(t *testing.T) {
		if !slices.Contains(schema.Required, "spec") {
			t.Errorf("required = %v, want it to contain spec", schema.Required)
		}
	})

	t.Run("denon requires an address", func(t *testing.T) {
		denon := spec.Properties["denon"]
		if !slices.Contains(denon.Required, "address") {
			t.Errorf("spec.properties.denon.required = %v, want it to contain address", denon.Required)
		}
	})

	t.Run("an input requires all three of its fields", func(t *testing.T) {
		input := spec.Properties["inputs"].Items.Schema
		for _, name := range []string{"name", "machine", "monitor"} {
			if !slices.Contains(input.Required, name) {
				t.Errorf("spec.properties.inputs.items.required = %v, want it to contain %s", input.Required, name)
			}
		}
	})

	t.Run("the volume block declares only the ceiling", func(t *testing.T) {
		volume := spec.Properties["volume"]
		mustMatch(t, len(volume.Properties), 1)
		mustMatch(t, volume.Properties["max"].Type, "number")
	})

	t.Run("the status holds what the operator reads back", func(t *testing.T) {
		status := schema.Properties["status"]
		for _, name := range []string{"zones", "denon", "cec", "conditions"} {
			if _, held := status.Properties[name]; !held {
				t.Errorf("status has no property %s", name)
			}
		}
	})

	t.Run("the spec zones admit only zone2 and zone3", func(t *testing.T) {
		zones := spec.Properties["zones"]
		// The schema lists zone2 and zone3 as properties and does not
		// allow arbitrary keys, so every zone that validates is a zone
		// the driver can serve.
		if zones.AdditionalProperties != nil {
			t.Errorf("spec.properties.zones has additionalProperties, want explicit zone2 and zone3 properties")
		}
		for _, name := range []string{"zone2", "zone3"} {
			if _, held := zones.Properties[name]; !held {
				t.Errorf("spec.properties.zones has no property %s", name)
			}
		}
	})
}

// The API server validates a whole CRD before it serves the resource,
// and that validation compiles each CEL rule and estimates its cost. It
// rejects the entire CRD when it rejects one rule, and validating
// objects against the schema cannot detect that.
func TestTheAPIServerWouldAcceptTheCRD(t *testing.T) {
	t.Parallel()
	for _, path := range []string{receiversCRD, cecBusesCRD, televisionsCRD} {
		t.Run(path, func(t *testing.T) {
			scheme := runtime.NewScheme()
			install.Install(scheme)

			internal := &apiextensions.CustomResourceDefinition{}
			mustSucceed(t, scheme.Convert(loadCRDFrom(t, path), internal, nil))
			// The API server sets the stored versions when it creates the
			// CRD, and a manifest does not include them.
			internal.Status.StoredVersions = []string{internal.Spec.Versions[0].Name}

			if errs := crdvalidation.ValidateCustomResourceDefinition(t.Context(), internal); len(errs) > 0 {
				t.Errorf("the API server would refuse the definition: %v", errs)
			}
		})
	}
}

// internalSchemaFrom converts the CRD's v1 schema into the internal
// type that both validators take, as the API server does.
func internalSchemaFrom(t *testing.T, path string) *apiextensions.JSONSchemaProps {
	t.Helper()
	crd := loadCRDFrom(t, path)

	scheme := runtime.NewScheme()
	install.Install(scheme)

	internal := &apiextensions.JSONSchemaProps{}
	if err := scheme.Convert(crd.Spec.Versions[0].Schema.OpenAPIV3Schema, internal, nil); err != nil {
		t.Fatalf("converting the schema: %v", err)
	}
	return internal
}

func schemaValidator(t *testing.T, path string) validation.SchemaValidator {
	t.Helper()
	validator, _, err := validation.NewSchemaValidator(internalSchemaFrom(t, path))
	if err != nil {
		t.Fatalf("building the schema validator: %v", err)
	}
	return validator
}

// celValidator builds the validator for the schema's
// x-kubernetes-validations rules. The structural validator does not run
// them.
func celValidator(t *testing.T, path string) (*celschema.Validator, *structuralschema.Structural) {
	t.Helper()
	structural, err := structuralschema.NewStructural(internalSchemaFrom(t, path))
	if err != nil {
		t.Fatalf("building the structural schema: %v", err)
	}
	validator := celschema.NewValidator(structural, true, celconfig.PerCallLimit)
	if validator == nil {
		t.Fatal("the schema has no x-kubernetes-validations rule")
	}
	return validator, structural
}

// validateReceiver returns the errors of structural and CEL validation
// together, as the API server reports them.
func validateReceiver(t *testing.T, receiver map[string]any) field.ErrorList {
	t.Helper()
	return validateObject(t, receiversCRD, receiver)
}

func validateObject(t *testing.T, path string, object map[string]any) field.ErrorList {
	t.Helper()
	errs := validation.ValidateCustomResource(field.NewPath(""), object, schemaValidator(t, path))
	validator, structural := celValidator(t, path)
	celErrs, _ := validator.Validate(
		t.Context(), field.NewPath(""), structural, object, nil, celconfig.RuntimeCELCostBudget)
	return append(errs, celErrs...)
}

// receiver builds a valid Receiver with the given spec, so each test
// case changes only the field it tests.
func receiver(spec map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "equipment.liken.sh/v1alpha1",
		"kind":       "Receiver",
		"metadata":   map[string]any{"name": "theater"},
		"spec":       spec,
	}
}

func denonSpec() map[string]any {
	return map[string]any{
		"denon":  map[string]any{"address": "receiver.example"},
		"volume": map[string]any{"max": 75.0},
	}
}

func TestCRDValidatesExamples(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		receiver map[string]any
		wantErr  bool
	}{
		{
			name:     "a receiver on one protocol",
			receiver: receiver(denonSpec()),
		},
		{
			name: "a receiver with inputs",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"inputs": []any{
					map[string]any{"name": "MPLAY", "machine": "node-1", "monitor": "hdmi-a-1"},
					map[string]any{"name": "GAME", "machine": "node-2", "monitor": "hdmi-a-1"},
				},
			}),
		},
		{
			name: "an input that names the sound mode it selects",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"inputs": []any{
					map[string]any{"name": "MPLAY", "machine": "node-1", "monitor": "hdmi-a-1", "soundMode": "MULTI CH IN"},
				},
			}),
		},
		{
			name: "a volume ceiling above the receiver's own scale",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 120.0},
			}),
			wantErr: true,
		},
		{
			name: "a volume block that states only a ceiling",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
			}),
		},
		{
			name: "a volume ceiling of zero",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 0.0},
			}),
			wantErr: true,
		},
		{
			name:     "a denon with no volume ceiling",
			receiver: receiver(map[string]any{"denon": map[string]any{"address": "receiver.example"}}),
			wantErr:  true,
		},
		{
			name: "a denon with an empty volume block", receiver: receiver(map[string]any{"denon": map[string]any{"address": "receiver.example"}, "volume": map[string]any{}}),
			wantErr: true,
		},
		{
			name:     "no protocol block",
			receiver: receiver(map[string]any{}),
			wantErr:  true,
		},
		{
			name:     "a denon with no address",
			receiver: receiver(map[string]any{"denon": map[string]any{}, "volume": map[string]any{"max": 75.0}}),
			wantErr:  true,
		},
		{
			name: "two inputs under one name",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"inputs": []any{
					map[string]any{"name": "MPLAY", "machine": "node-1", "monitor": "hdmi-a-1"},
					map[string]any{"name": "MPLAY", "machine": "node-2", "monitor": "hdmi-a-1"},
				},
			}),
			wantErr: true,
		},
		{
			name: "an input with no monitor",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"inputs": []any{map[string]any{"name": "MPLAY", "machine": "node-1"}},
			}),
			wantErr: true,
		},
		{
			name: "a receiver that declares zone2",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"zones":  map[string]any{"zone2": map[string]any{"volume": 30.0}},
			}),
		},
		{
			name: "a receiver that declares zone3",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"zones":  map[string]any{"zone3": map[string]any{"power": "On"}},
			}),
		},
		{
			name: "a receiver asked to Standby",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"power":  "Standby",
			}),
		},
		{
			name: "a power in lower case",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"power":  "on",
			}),
			wantErr: true,
		},
		{
			name: "a zone power in lower case",
			receiver: receiver(map[string]any{
				"denon":  map[string]any{"address": "receiver.example"},
				"volume": map[string]any{"max": 75.0},
				"zones":  map[string]any{"zone2": map[string]any{"power": "standby"}},
			}),
			wantErr: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := validateReceiver(t, c.receiver)
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation returned errors %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}

// The status.cec that the Deployment writes validates. A
// systemAudioMode other than On or Off does not.
func TestTheReceiversCECStatusValidates(t *testing.T) {
	t.Parallel()
	withCEC := func(mode string) map[string]any {
		object := receiver(denonSpec())
		object["status"] = map[string]any{"cec": map[string]any{
			"bus": "den", "logicalAddress": int64(5), "physicalAddress": "1.0.0.0", "osdName": "AVR",
			"vendor": "0005cd", "cecVersion": "1.4", "systemAudioMode": mode, "systemAudioModeAt": "2026-10-06T18:04:07Z",
		}}
		return object
	}
	cases := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{"the mode On", "On", false},
		{"the mode Off", "Off", false},
		{"a mode CEC does not define", "Standby", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := validateReceiver(t, withCEC(c.mode))
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("validation returned errors %v, want an error: %v", errs, c.wantErr)
			}
		})
	}
}

// The schema's root required list must include spec, because the
// one-of CEL rule on spec does not run when spec is absent.
func TestCRDRefusesAReceiverWithNoSpec(t *testing.T) {
	t.Parallel()
	errs := validateReceiver(t, map[string]any{
		"apiVersion": "equipment.liken.sh/v1alpha1",
		"kind":       "Receiver",
		"metadata":   map[string]any{"name": "theater"},
	})

	if len(errs) == 0 {
		t.Error("a Receiver with no spec passed validation")
	}
}

func TestTheExampleReceiverValidates(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/receiver.yaml")
	mustSucceed(t, err)

	example := map[string]any{}
	mustSucceed(t, yaml.UnmarshalStrict(raw, &example))

	if errs := validateReceiver(t, example); len(errs) > 0 {
		t.Errorf("testdata/receiver.yaml: %v", errs)
	}
}
