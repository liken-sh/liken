package main

// What the API server answers for a list of subgenres, and for the example
// files that a household starts from.

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// A Catalog with a list of subgenres, as the API server reads it.
func catalogObject(t *testing.T, subgenres any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"apiVersion": catalogAPIVersion, "kind": "Catalog",
		"metadata": map[string]any{"name": "media", "namespace": "media"},
		"spec":     map[string]any{"storage": map[string]any{}, "subgenres": subgenres}})
	if err != nil {
		t.Fatal(err)
	}
	object := map[string]any{}
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatal(err)
	}
	return object
}

// Each refusal says what to write, and an empty want is a list that the
// schema takes.
func TestTheSchemaTakesAListOfSubgenres(t *testing.T) {
	const needsRule = "list at least one tag in keywords, or set picture to BlackAndWhite"
	cases := []struct {
		name, subgenres, want string
	}{
		{"none", `[]`, ""},
		{"keywords", `[{theme: time-travel, name: Time travel, keywords: [time travel, "a.i. (robot)"]}]`, ""},
		{"a picture", `[{theme: black-and-white, name: In Black and White, picture: BlackAndWhite}]`, ""},
		{"both rules", `[{theme: silents, name: Silents, keywords: [silent film], picture: BlackAndWhite}]`, ""},
		{"a name in another script", `[{theme: "2", name: "Película 🎬 & más", keywords: ["время"]}]`, ""},
		{"no theme", `[{name: Heists, keywords: [heist]}]`, "Required value"},
		{"no name", `[{theme: heists, keywords: [heist]}]`, "Required value"},
		{"no rule", `[{theme: heists, name: Heists}]`, needsRule},
		{"an empty list of keywords", `[{theme: heists, name: Heists, keywords: []}]`, needsRule},
		{"a blank keyword", `[{theme: heists, name: Heists, keywords: [" "]}]`, "must be a tag on one line"},
		{"a keyword of two lines", `[{theme: heists, name: Heists, keywords: ["heist\nfilm"]}]`, "must be a tag on one line"},
		{"a blank name", `[{theme: heists, name: "", keywords: [heist]}]`, "must be a heading on one line"},
		{"capitals in the theme", `[{theme: Heists, name: Heists, keywords: [heist]}]`, "must be lowercase letters"},
		{"a hyphen at the end", `[{theme: heists-, name: Heists, keywords: [heist]}]`, "must be lowercase letters"},
		{"a theme twice", `[{theme: a, name: A, keywords: [a]}, {theme: a, name: B, keywords: [b]}]`, "Duplicate value"},
		{"another picture", `[{theme: silents, name: Silents, picture: Sepia}]`, "Unsupported value"},
		{"a field of another name", `[{theme: heists, name: Heists, keywords: [heist], enabled: false}]`, "unknown field"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var subgenres any
			if err := yaml.Unmarshal([]byte(test.subgenres), &subgenres); err != nil {
				t.Fatal(err)
			}
			errs := objectErrors(t, catalogsCRD, catalogObject(t, subgenres))
			if (test.want == "" && len(errs) > 0) || !strings.Contains(fmt.Sprint(errs), test.want) {
				t.Errorf("errors = %v, want %q", errs, test.want)
			}
		})
	}
}

// The rows of a season and of a subgenre have one key, so a subgenre can't
// take the theme of a season.
func TestTheSchemaRefusesTheThemeOfASeason(t *testing.T) {
	for _, season := range seasonThemes {
		t.Run(season.theme, func(t *testing.T) {
			errs := objectErrors(t, catalogsCRD, catalogObject(t, []CatalogSubgenre{
				{Theme: season.theme, Name: season.name, Keywords: []string{"heist"}}}))
			if len(errs) != 1 || !strings.Contains(errs[0].Error(), "list it in spec.seasons") {
				t.Errorf("errors = %v, want one that points at spec.seasons", errs)
			}
		})
	}
}

// One file of examples/, held to the schema and read as the operator reads a
// Catalog.
func exampleCatalog(t *testing.T, path string) *NamespaceCatalog {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	object := map[string]any{}
	if err := yaml.UnmarshalStrict(raw, &object); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	// The API server's validators read numbers as encoding/json does.
	object = map[string]any{}
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatal(err)
	}
	if errs := objectErrors(t, catalogsCRD, object); len(errs) != 0 {
		t.Errorf("the API server would refuse %s: %v", path, errs)
	}
	catalog := &NamespaceCatalog{}
	if err := json.Unmarshal(encoded, catalog); err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestTheExampleOfSubgenresFitsTheSchema(t *testing.T) {
	subgenres := exampleCatalog(t, "examples/subgenres.yaml").Spec.Subgenres

	if len(subgenres) != 33 {
		t.Errorf("the example has %d subgenres, want 33", len(subgenres))
	}
	last := subgenres[len(subgenres)-1]
	if last.Theme != "black-and-white" || last.Picture != pictureBlackAndWhite {
		t.Errorf("the last entry = %+v, want the one that reads the pictures", last)
	}
	// Each class that the keywords fact writes puts its titles in one strip,
	// except the two that belong to a season.
	for _, class := range wikidataClasses {
		if class.tag == "christmas film" || class.tag == "halloween film" {
			continue
		}
		if !slices.ContainsFunc(subgenres, func(subgenre CatalogSubgenre) bool { return subgenre.names(class.tag) }) {
			t.Errorf("no entry of the example has the class %q", class.tag)
		}
	}
}

func TestTheExampleOfSeasonsFitsTheSchema(t *testing.T) {
	seasons := exampleCatalog(t, "examples/seasons.yaml").Spec.Seasons

	var themes []string
	for _, season := range seasons {
		themes = append(themes, season.Theme)
	}
	for _, season := range seasonThemes {
		if !slices.Contains(themes, season.theme) {
			t.Errorf("the example has the seasons %v, want %s among them", themes, season.theme)
		}
	}
}

// A person picks keywords from the classes that the guide lists, because no
// other place names them.
func TestTheGuideListsEachClass(t *testing.T) {
	guide, err := os.ReadFile("docs/content/docs/guides/seasons-and-subgenres.md")
	if err != nil {
		t.Fatal(err)
	}
	page := strings.Join(strings.Fields(string(guide)), " ")
	if !strings.Contains(page, fmt.Sprintf("It asks for these %d and no others", len(wikidataClasses))) {
		t.Errorf("the guide does not say that there are %d classes", len(wikidataClasses))
	}
	for _, class := range wikidataClasses {
		if !strings.Contains(page, "`"+class.tag+"`") {
			t.Errorf("the guide does not list the class %q", class.tag)
		}
	}
}
