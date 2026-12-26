package main

// What these tests read: the Catalog CRD as the cluster applies it,
// against the operator that reconciles it. The two hold one vocabulary,
// so a Catalog the API server admits is a Catalog this operator stands.

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// The schema of the one version this CRD serves.
func catalogCRDVersion(t *testing.T) map[string]any {
	t.Helper()
	body, err := os.ReadFile("deploy/catalogs-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	document := map[string]any{}
	if err := yaml.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	versions := document["spec"].(map[string]any)["versions"].([]any)
	return versions[0].(map[string]any)
}

// Both Databases take a count of copies. The operator puts the default in the
// Database and the schema leaves the field empty, because a Database that
// exists keeps its own count until the Catalog has one.
func TestTheSchemaTakesACopyCountForBothDatabases(t *testing.T) {
	for _, block := range []string{"storage", "progress"} {
		t.Run(block, func(t *testing.T) {
			copies := schemaField(t, catalogCRDVersion(t), "schema", "openAPIV3Schema", "properties",
				"spec", "properties", block, "properties", "copies").(map[string]any)

			if copies["type"] != "integer" || copies["minimum"] != 1 || copies["default"] != nil {
				t.Errorf("copies = %v, want an integer of at least 1 without a default", copies)
			}
		})
	}
}

// The count that the status reports reaches a person through kubectl.
func TestTheCatalogPrintsTheCopiesItStands(t *testing.T) {
	columns := catalogCRDVersion(t)["additionalPrinterColumns"].([]any)

	paths := []string{}
	for _, column := range columns {
		paths = append(paths, column.(map[string]any)["jsonPath"].(string))
	}

	want := ".status.catalog.readyKeepers"
	if !slices.Contains(paths, want) {
		t.Errorf("the printer columns read %v, want %q among them", paths, want)
	}
}
