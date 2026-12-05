package main

// The CRD's rules for a change of spec.storage. The claim templates of
// a StatefulSet cannot change, and the StatefulSet controller never
// changes a claim that it made, so the CRD refuses a change of the size
// or the class. Adding or removing storage replaces the StatefulSet
// (brokerreplace_test.go), so the CRD allows both.

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"

	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
)

// admitUpdate does to an update of a Broker what the API server does:
// it prunes and defaults both objects, and validates the new one against
// the schema and the CEL rules, with the old one for the transition
// rules.
func admitUpdate(t *testing.T, old, next map[string]any) field.ErrorList {
	t.Helper()
	structural := structuralBrokerSchema(t)
	for _, object := range []map[string]any{old, next} {
		pruning.Prune(object, structural, true)
		defaulting.Default(object, structural)
	}
	validator, _, err := validation.NewSchemaValidator(internalSchema(t, brokerCRD))
	if err != nil {
		t.Fatalf("building the schema validator: %v", err)
	}
	errs := validation.ValidateCustomResource(field.NewPath(""), next, validator)
	rules := celschema.NewValidator(structural, true, celconfig.PerCallLimit)
	celErrs, _ := rules.Validate(t.Context(), field.NewPath(""), structural, next, old, celconfig.RuntimeCELCostBudget)
	return append(errs, celErrs...)
}

func TestTheCRDRefusesAChangeOfAStoragesSizeOrClass(t *testing.T) {
	storage := func(fields map[string]any) map[string]any { return map[string]any{"storage": fields} }
	cases := []struct {
		name        string
		old, next   map[string]any
		wantRefused bool
	}{
		{"adding storage", map[string]any{}, storage(map[string]any{"size": "1Gi"}), false},
		{"removing storage", storage(map[string]any{"size": "1Gi"}), map[string]any{}, false},
		{"the same storage", storage(map[string]any{"size": "1Gi", "storageClassName": "fast"}),
			storage(map[string]any{"size": "1Gi", "storageClassName": "fast"}), false},
		{"a larger size", storage(map[string]any{"size": "1Gi"}), storage(map[string]any{"size": "2Gi"}), true},
		{"a smaller size", storage(map[string]any{"size": "1Gi"}), storage(map[string]any{"size": "512Mi"}), true},
		{"another class", storage(map[string]any{"size": "1Gi", "storageClassName": "fast"}),
			storage(map[string]any{"size": "1Gi", "storageClassName": "slow"}), true},
		{"a class added", storage(map[string]any{"size": "1Gi"}), storage(map[string]any{"size": "1Gi", "storageClassName": "fast"}), true},
		{"a class removed", storage(map[string]any{"size": "1Gi", "storageClassName": "fast"}), storage(map[string]any{"size": "1Gi"}), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := admitUpdate(t, brokerObject(c.old), brokerObject(c.next))
			if refused := len(errs) > 0; refused != c.wantRefused {
				t.Errorf("the API server returned the errors %v for the update, want it refused: %v", errs, c.wantRefused)
			}
		})
	}
}
