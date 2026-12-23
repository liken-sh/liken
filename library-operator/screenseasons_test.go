package main

// What these tests read: the seasons of a Catalog as the media browser gets
// them, and the schema's default against the operator's.

import (
	"encoding/json"
	"reflect"
	"testing"
)

func catalogOfSeasons(seasons []CatalogSeason) *NamespaceCatalog {
	catalog := testNamespaceCatalog()
	catalog.Spec.Seasons = seasons
	return catalog
}

func TestTheSeasonsOfACatalogReachTheBrowser(t *testing.T) {
	cases := []struct {
		name    string
		seasons []CatalogSeason
		want    string
	}{
		{"none named", nil, `[{"theme":"christmas","name":"Christmas","from":"12-01","to":"12-26"},` +
			`{"theme":"valentine","name":"Valentine's Day","from":"02-07","to":"02-14"},` +
			`{"theme":"summer","name":"Summer blockbusters","from":"06-15","to":"08-31"},` +
			`{"theme":"halloween","name":"Halloween","from":"10-01","to":"10-31"}]`},
		{"one across the new year", []CatalogSeason{{Theme: "newyear", From: "12-27", To: "01-06"}},
			`[{"theme":"newyear","name":"New Year","from":"12-27","to":"01-06"}]`},
		{"turned off", []CatalogSeason{}, ""},
		{"a theme of a later version", []CatalogSeason{{Theme: "harvest", From: "09-01", To: "09-30"}}, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			pod := buildScreenPod(denScreen(), houseLibraries(), catalogOfSeasons(test.seasons),
				testBrowserImage, testCorrosionImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
			got := ""
			for _, variable := range pod.Spec.Containers[0].Env {
				if variable.Name == seasonsVariable {
					got = variable.Value
				}
			}
			if got != test.want {
				t.Errorf("%s = %s, want %s", seasonsVariable, got, test.want)
			}
		})
	}
}

// An empty list and no list mean two things, so both must survive a write of
// the object.
func TestAnEmptyListOfSeasonsStaysAnEmptyList(t *testing.T) {
	for _, body := range []string{`{"storage":{},"seasons":[]}`, `{"storage":{}}`} {
		spec := CatalogSpec{}
		if err := json.Unmarshal([]byte(body), &spec); err != nil {
			t.Fatal(err)
		}
		written, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		read := CatalogSpec{}
		if err := json.Unmarshal(written, &read); err != nil {
			t.Fatal(err)
		}
		if (read.Seasons == nil) != (spec.Seasons == nil) {
			t.Errorf("%s was written as %s", body, written)
		}
	}
}

func TestTheSchemaHoldsTheOperatorsSeasons(t *testing.T) {
	seasons := schemaField(t, catalogSchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "seasons").(map[string]any)

	encoded, err := json.Marshal(seasons["default"])
	if err != nil {
		t.Fatal(err)
	}
	var defaults []CatalogSeason
	if err := json.Unmarshal(encoded, &defaults); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(defaults, defaultSeasons) {
		t.Errorf("schema default = %+v, operator default = %+v", defaults, defaultSeasons)
	}

	var themes []any
	for _, theme := range seasonThemes {
		themes = append(themes, theme.theme)
	}
	enum := schemaField(t, seasons, "items", "properties", "theme", "enum").([]any)
	if !reflect.DeepEqual(enum, themes) {
		t.Errorf("schema themes = %v, operator themes = %v", enum, themes)
	}
	if seasons["maxItems"] != len(themes) {
		t.Errorf("maxItems = %v, want one entry for each of the %d themes", seasons["maxItems"], len(themes))
	}
}
