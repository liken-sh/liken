package main

// These tests run Brokers through the CRD's own schema, with the
// validators, the defaulting, and the pruning code of the API server.
// A schema edit that refuses a valid Broker, accepts one that the
// operator cannot run, or drops a status field that the operator
// writes fails here. The order in which a real API server prunes,
// defaults, and validates is proved on the lab fleet, as the
// dev-cluster-drills skill describes.

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

const brokerCRD = "deploy/brokers-crd.yaml"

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

func loadBrokerCRD(t *testing.T) *apiextensionsv1.CustomResourceDefinition {
	t.Helper()
	return loadCRD(t, brokerCRD)
}

func internalSchema(t *testing.T, path string) *apiextensions.JSONSchemaProps {
	t.Helper()
	scheme := runtime.NewScheme()
	install.Install(scheme)
	internal := &apiextensions.JSONSchemaProps{}
	if err := scheme.Convert(loadCRD(t, path).Spec.Versions[0].Schema.OpenAPIV3Schema, internal, nil); err != nil {
		t.Fatalf("converting the schema: %v", err)
	}
	return internal
}

func structuralSchema(t *testing.T, path string) *structuralschema.Structural {
	t.Helper()
	structural, err := structuralschema.NewStructural(internalSchema(t, path))
	if err != nil {
		t.Fatalf("building the structural schema: %v", err)
	}
	return structural
}

func structuralBrokerSchema(t *testing.T) *structuralschema.Structural {
	t.Helper()
	return structuralSchema(t, brokerCRD)
}

// admitTo does to an object what the API server does on a create: it
// prunes the fields that the schema of the CRD at path does not define,
// applies the defaults, and validates the result against the schema and
// the CEL rules. It returns the stored object and the errors.
func admitTo(t *testing.T, path string, object map[string]any) (map[string]any, field.ErrorList) {
	t.Helper()
	structural := structuralSchema(t, path)
	pruning.Prune(object, structural, true)
	defaulting.Default(object, structural)
	validator, _, err := validation.NewSchemaValidator(internalSchema(t, path))
	if err != nil {
		t.Fatalf("building the schema validator: %v", err)
	}
	errs := validation.ValidateCustomResource(field.NewPath(""), object, validator)
	if rules := celschema.NewValidator(structural, true, celconfig.PerCallLimit); rules != nil {
		celErrs, _ := rules.Validate(t.Context(), field.NewPath(""), structural, object, nil, celconfig.RuntimeCELCostBudget)
		errs = append(errs, celErrs...)
	}
	return object, errs
}

// admit admits a Broker.
func admit(t *testing.T, object map[string]any) (map[string]any, field.ErrorList) {
	t.Helper()
	return admitTo(t, brokerCRD, object)
}

// brokerObject is a Broker as kubectl sends it. A nil spec sends no
// spec at all.
func brokerObject(spec map[string]any) map[string]any {
	object := map[string]any{
		"apiVersion": brokerAPIVersion, "kind": brokerKind,
		"metadata": map[string]any{"name": "bus", "namespace": "media"},
	}
	if spec != nil {
		object["spec"] = spec
	}
	return object
}

// A Broker with no spec is a managed Broker with the defaults, and the
// API server stores it with an empty spec, so a JSON patch can add a
// field under /spec later.
func TestABrokerWithNoSpecIsStoredWithAnEmptySpec(t *testing.T) {
	stored, errs := admit(t, brokerObject(nil))
	if len(errs) > 0 {
		t.Fatalf("the API server refuses a Broker with no spec: %v", errs)
	}
	if spec, found := stored["spec"].(map[string]any); !found || len(spec) != 0 {
		t.Errorf("the stored Broker has the spec %v, want an empty spec", stored["spec"])
	}
}

func TestTheCRDAcceptsOnlyBrokersTheOperatorCanRun(t *testing.T) {
	external := map[string]any{"address": "mqtts://broker.example:8883"}
	cases := []struct {
		name    string
		spec    map[string]any
		wantErr bool
	}{
		{"an empty spec", map[string]any{}, false},
		{"every setting of a managed broker", map[string]any{"port": 8884, "plaintextPort": 1883,
			"tls":       map[string]any{"minimumVersion": "1.2", "keyExchangeGroups": []any{"X25519MLKEM768", "X25519"}},
			"resources": map[string]any{"limits": map[string]any{"memory": "128Mi"}}}, false},
		{"a plaintext port equal to the port", map[string]any{"port": 8884, "plaintextPort": 8884}, true},
		{"a plaintext port equal to the default port", map[string]any{"plaintextPort": 8883}, true},
		{"a port of 0", map[string]any{"port": 0}, true},
		{"a port over 65535", map[string]any{"port": 65536}, true},
		{"TLS 1.1", map[string]any{"tls": map[string]any{"minimumVersion": "1.1"}}, true},
		{"TLS 1.0", map[string]any{"tls": map[string]any{"minimumVersion": "1.0"}}, true},
		{"a group name with a newline", map[string]any{"tls": map[string]any{"keyExchangeGroups": []any{"X25519\nlistener 9999"}}}, true},
		{"a group name with a colon", map[string]any{"tls": map[string]any{"keyExchangeGroups": []any{"X25519:P-256"}}}, true},
		{"an external broker", map[string]any{"external": map[string]any{"address": "mqtts://broker.example:8883",
			"credentialsSecretName": "login", "certificateAuthority": map[string]any{"configMapName": "broker-ca", "key": "ca.pem"}}}, false},
		{"an external broker over plaintext", map[string]any{"external": map[string]any{"address": "mqtt://broker.example"}}, false},
		{"an external broker with no address", map[string]any{"external": map[string]any{"credentialsSecretName": "login"}}, true},
		{"an address of another scheme", map[string]any{"external": map[string]any{"address": "https://broker.example"}}, true},
		{"an address with a path", map[string]any{"external": map[string]any{"address": "mqtt://broker.example/topic"}}, true},
		{"a CA with no ConfigMap name", map[string]any{"external": map[string]any{"address": "mqtt://broker.example",
			"certificateAuthority": map[string]any{"key": "ca.pem"}}}, true},
		{"an external broker with a port", map[string]any{"external": external, "port": 8884}, true},
		{"an external broker with a plaintext port", map[string]any{"external": external, "plaintextPort": 1883}, true},
		{"an external broker with TLS settings", map[string]any{"external": external, "tls": map[string]any{"minimumVersion": "1.3"}}, true},
		{"an external broker with resources", map[string]any{"external": external, "resources": map[string]any{}}, true},
		{"a managed broker with an image", map[string]any{"image": "eclipse-mosquitto:2.1.4-alpine"}, false},
		{"an external broker with an image", map[string]any{"external": external, "image": "eclipse-mosquitto:2.1.4-alpine"}, true},
		{"an empty image", map[string]any{"image": ""}, true},
		{"a managed broker with storage", map[string]any{"storage": map[string]any{"size": "1Gi", "storageClassName": "fast"}}, false},
		{"storage with no class", map[string]any{"storage": map[string]any{"size": "512Mi"}}, false},
		{"storage with no size", map[string]any{"storage": map[string]any{"storageClassName": "fast"}}, true},
		{"a size that is not a quantity", map[string]any{"storage": map[string]any{"size": "a lot"}}, true},
		{"a size of 0", map[string]any{"storage": map[string]any{"size": "0"}}, true},
		{"a negative size", map[string]any{"storage": map[string]any{"size": "-1Gi"}}, true},
		{"an empty class", map[string]any{"storage": map[string]any{"size": "1Gi", "storageClassName": ""}}, true},
		{"an external broker with storage", map[string]any{"external": external, "storage": map[string]any{"size": "1Gi"}}, true},
		{"a managed broker with a priority class", map[string]any{"priorityClassName": "infrastructure"}, false},
		{"an external broker with a priority class", map[string]any{"external": external, "priorityClassName": "infrastructure"}, true},
		{"an empty priority class", map[string]any{"priorityClassName": ""}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := admit(t, brokerObject(c.spec))
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("the API server returned the errors %v, want errors: %v", errs, c.wantErr)
			}
		})
	}
}

// Every status field that the operator writes is in the schema, so the
// API server stores the whole status.
func TestTheSchemaKeepsTheStatusTheOperatorWrites(t *testing.T) {
	b := tlsBroker("house")
	b.APIVersion, b.Kind = brokerAPIVersion, brokerKind
	b.Status = brokerStatus{
		ObservedGeneration: 2, Address: "mqtts://broker.example:8883", PlaintextAddress: "mqtt://bus.media.svc:1883",
		TLS:         &negotiatedTLS{Version: "1.3", KeyExchangeGroup: "X25519MLKEM768"},
		TrustBundle: &trustBundle{Name: "mqtt.liken.sh.media.house"},
		Conditions: []condition{
			{Type: conditionReachable, Status: "True", ObservedGeneration: 2, Reason: reasonConnected, Message: "Connected",
				LastTransitionTime: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)},
		},
	}
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("encoding the Broker: %v", err)
	}
	var written map[string]any
	if err := json.Unmarshal(body, &written); err != nil {
		t.Fatalf("decoding the Broker: %v", err)
	}
	if pruned := pruning.PruneWithOptions(written, structuralBrokerSchema(t), true,
		structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}); len(pruned) > 0 {
		t.Errorf("the API server prunes %v from the status that the operator writes", pruned)
	}
	if _, errs := admit(t, written); len(errs) > 0 {
		t.Errorf("the API server refuses the status that the operator writes: %v", errs)
	}
}

// A managed Broker's trustBundle selects the signer's bundles by label.
func TestTheSchemaKeepsAManagedBrokersTrustBundle(t *testing.T) {
	b := managedBroker("bus")
	b.APIVersion, b.Kind = brokerAPIVersion, brokerKind
	b.Status = brokerStatus{Address: "mqtts://bus.media.svc:8883", TrustBundle: managedTrustBundle()}
	body, _ := json.Marshal(b)
	var written map[string]any
	if err := json.Unmarshal(body, &written); err != nil {
		t.Fatalf("decoding the Broker: %v", err)
	}
	if pruned := pruning.PruneWithOptions(written, structuralBrokerSchema(t), true,
		structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}); len(pruned) > 0 {
		t.Errorf("the API server prunes %v from the status that the operator writes", pruned)
	}
}

func TestTheCRDPrinterColumns(t *testing.T) {
	var got []string
	for _, column := range loadBrokerCRD(t).Spec.Versions[0].AdditionalPrinterColumns {
		got = append(got, column.Name+" "+column.JSONPath)
	}
	want := []string{
		"Address .status.address",
		`Available .status.conditions[?(@.type=="Available")].status`,
		`Reachable .status.conditions[?(@.type=="Reachable")].status`,
		"TLS .status.tls.keyExchangeGroup",
		"Age .metadata.creationTimestamp",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the printer columns are %q, want %q", got, want)
	}
}
