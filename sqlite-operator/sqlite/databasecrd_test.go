package sqlite_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	validate "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func definition(t *testing.T, name string) (crd v1.CustomResourceDefinition) {
	t.Helper()
	raw, err := os.ReadFile("../deploy/" + name + "-crd.yaml")
	check(t, err)
	check(t, yaml.UnmarshalStrict(raw, &crd))
	return crd
}

func crdSchema(t *testing.T, name string) *ext.JSONSchemaProps {
	t.Helper()
	crd := definition(t, name)
	equal(t, crd.Spec.Group, "sqlite.liken.sh")
	equal(t, crd.Spec.Scope, v1.NamespaceScoped)
	equal(t, crd.Spec.Versions[0].Subresources.Status != nil, true)
	scheme := runtime.NewScheme()
	install.Install(scheme)
	scheme.Default(&crd)
	internal := new(ext.CustomResourceDefinition)
	check(t, scheme.Convert(&crd, internal, nil))
	internal.Status.StoredVersions = []string{"v1alpha1"}
	if errs := validate.ValidateCustomResourceDefinition(t.Context(), internal); len(errs) != 0 {
		t.Fatalf("invalid CRD: %v", errs)
	}
	return internal.Spec.Validation.OpenAPIV3Schema
}

func tolerating(toleration map[string]any) map[string]any {
	return map[string]any{"schema": "a", "durable": map[string]any{"tolerations": []any{toleration}}}
}

// TestTheLimitOfASchemaIsOneNumber compares the CRD with the store.
func TestTheLimitOfASchemaIsOneNumber(t *testing.T) {
	properties := crdSchema(t, "databases").Properties
	for _, field := range []string{"spec", "status"} {
		t.Run(field, func(t *testing.T) {
			equal(t, *properties[field].Properties["schema"].MaxLength, int64(store.MaxSchema))
		})
	}
	rule := properties["spec"].Properties["schema"].XValidations[0].Rule
	equal(t, rule, fmt.Sprintf("size(bytes(self)) <= %d", store.MaxSchema))
}

// TestReadyIsAConditionInBothTables keeps one word for one thing.
func TestReadyIsAConditionInBothTables(t *testing.T) {
	for _, name := range []string{"databases", "databasecopies"} {
		t.Run(name, func(t *testing.T) {
			columns := definition(t, name).Spec.Versions[0].AdditionalPrinterColumns
			i := slices.IndexFunc(columns, func(c v1.CustomResourceColumnDefinition) bool { return c.Name == "Ready" })
			equal(t, columns[i].JSONPath, `.status.conditions[?(@.type=="Ready")].status`)
		})
	}
}

func TestDatabaseValidation(t *testing.T) {
	schema := crdSchema(t, "databases")
	validator, _, err := validation.NewSchemaValidator(schema)
	check(t, err)
	shape, err := structural.NewStructural(schema)
	check(t, err)
	rules := cel.NewValidator(shape, true, celconfig.PerCallLimit)
	for _, tc := range []struct {
		name  string
		spec  map[string]any
		valid bool
	}{
		{"maximum", map[string]any{"schema": strings.Repeat("a", store.MaxSchema)}, true},
		{"too many bytes", map[string]any{"schema": strings.Repeat("é", store.MaxSchema/2+1)}, false},
		{"missing", map[string]any{}, false},
		{"zero", map[string]any{"schema": "a", "durable": map[string]any{"copies": int64(0)}}, false},
		{"a toleration", tolerating(map[string]any{"key": "example.com/storage", "operator": "Exists", "effect": "NoSchedule"}), true},
		{"a toleration of everything", tolerating(map[string]any{"operator": "Exists"}), true},
		{"no key and no operator", tolerating(map[string]any{"value": "x"}), false},
		{"a value that is not compared", tolerating(map[string]any{"key": "k", "operator": "Exists", "value": "x"}), false},
		{"seconds without NoExecute", tolerating(map[string]any{"key": "k", "effect": "NoSchedule", "tolerationSeconds": int64(5)}), false},
		{"a comparison", tolerating(map[string]any{"key": "k", "operator": "Lt", "value": "5"}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			object := map[string]any{"spec": tc.spec}
			defaulting.Default(object, shape)
			errs := validation.ValidateCustomResource(nil, object, validator)
			broken, _ := rules.Validate(t.Context(), nil, shape, object, nil, celconfig.RuntimeCELCostBudget)
			equal(t, len(errs)+len(broken) == 0, tc.valid)
		})
	}
	object := map[string]any{"spec": map[string]any{"schema": "a"}}
	defaulting.Default(object, shape)
	equal(t, object["spec"].(map[string]any)["durable"].(map[string]any)["copies"], any(int64(2)))
}

func TestCopyValidation(t *testing.T) {
	schema := crdSchema(t, "databasecopies")
	status := schema.Properties["status"].Properties
	equal(t, status["comparisons"].XListMapKeys[0], "peer")
	equal(t, status["conditions"].XListMapKeys[0], "type")
}

func TestAgentsCanWatchTheirOwnCopies(t *testing.T) {
	crd := definition(t, "databasecopies")
	fields := crd.Spec.Versions[0].SelectableFields
	equal(t, len(fields), 2)
	equal(t, fields[0].JSONPath, ".spec.node")
	equal(t, fields[1].JSONPath, ".spec.databaseUID")
}

func TestTheReportOfAnAgentIsValid(t *testing.T) {
	now := meta.Now()
	report := sqlite.DatabaseCopy{TypeMeta: meta.TypeMeta{APIVersion: sqlite.APIVersion, Kind: "DatabaseCopy"},
		ObjectMeta: meta.ObjectMeta{Name: "example-a", Namespace: "test"}, Spec: sqlite.DatabaseCopySpec{Node: "a", DatabaseUID: "one"}}
	report.Status = sqlite.DatabaseCopyStatus{UnsentEdits: 5, LostEdits: 1, OldestUnsentEdit: &now,
		Comparisons: []sqlite.Comparison{{Peer: "b", FinishedAt: now, DifferingRows: 3, Complete: true}},
		Conditions:  []sqlite.Condition{{Type: sqlite.SafeToRemove, Status: "False", Reason: "NotHeldElsewhere", Message: "Waiting for confirmation", LastTransitionTime: now.Time}}}
	raw, err := json.Marshal(report)
	check(t, err)
	item := &unstructured.Unstructured{}
	check(t, json.Unmarshal(raw, item))
	schema := crdSchema(t, "databasecopies")
	validator, _, err := validation.NewSchemaValidator(schema)
	check(t, err)
	equal(t, len(validation.ValidateCustomResource(nil, item.Object, validator)), 0)
	shape, err := structural.NewStructural(schema)
	check(t, err)
	pruned := item.DeepCopy()
	pruning.Prune(pruned.Object, shape, true)
	equal(t, reflect.DeepEqual(pruned.Object, item.Object), true)
}
