package astrophotography

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
)

func labSolver(more map[string]any) map[string]any {
	spec := map[string]any{"catalog": map[string]any{"image": "ghcr.io/liken-sh/star-catalog-standard:test"}}
	for key, value := range more {
		spec[key] = value
	}
	return spec
}

// When spec.search is omitted, the CRD defaults it to radii of 2° and 5°.
func TestTheCRDFillsTheSolversSearch(t *testing.T) {
	structural, err := structuralschema.NewStructural(internalSchema(t, loadCRD(t, SolverKind)))
	if err != nil {
		t.Fatalf("reading the Solver CRD schema: %v", err)
	}
	object := resource(SolverKind, labSolver(nil))
	defaulting.Default(object, structural)
	raw, _ := json.Marshal(object)
	var solver Solver
	if err := json.Unmarshal(raw, &solver); err != nil {
		t.Fatalf("decoding the defaulted Solver: %v", err)
	}
	if !slices.Equal(solver.Spec.Search.Radii, []float64{2, 5}) {
		t.Errorf("search = %+v, want radii [2 5]", solver.Spec.Search)
	}
}

func TestTheAPIServerAcceptsAndRefusesASolversSearch(t *testing.T) {
	cases := []struct {
		name    string
		search  map[string]any
		refusal string
	}{
		{"one radius", map[string]any{"radii": []any{2.0}}, ""},
		{"no radius", map[string]any{"radii": []any{}}, "spec.search.radii"},
		{"a radius of 0", map[string]any{"radii": []any{0.0}}, "spec.search.radii[0]"},
		{"a radius that plate-solver refuses", map[string]any{"radii": []any{20.5}}, "spec.search.radii[0]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			verdict(t, validate(t, SolverKind, resource(SolverKind, labSolver(map[string]any{"search": c.search})), nil), c.refusal)
		})
	}
}

// The solver's Service is named <name>-solver, and a Service name can
// be at most 63 characters.
func TestASolversNameFitsItsService(t *testing.T) {
	cases := []struct {
		name    string
		length  int
		refusal string
	}{
		{"56 characters", 56, ""},
		{"57 characters", 57, "at most 56 characters"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			object := resource(SolverKind, labSolver(nil))
			object["metadata"].(map[string]any)["name"] = strings.Repeat("a", c.length)
			verdict(t, validate(t, SolverKind, object, nil), c.refusal)
		})
	}
}
