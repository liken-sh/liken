package main

// What these tests read: the seasons of a Catalog as the media browser gets
// them, and the schema's default against the operator's.

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"slices"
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
		{"one that follows a holiday", []CatalogSeason{{Theme: "christmas", From: "thanksgiving+1", To: "12-26"}},
			`[{"theme":"christmas","name":"Christmas","from":"thanksgiving+1","to":"12-26"}]`},
		{"turned off", []CatalogSeason{}, ""},
		{"a theme of a later version", []CatalogSeason{{Theme: "harvest", From: "09-01", To: "09-30"}}, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			pod := buildScreenPod(denScreen(), houseLibraries(), catalogOfSeasons(test.seasons),
				"", testBrowserImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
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

// The media browser leaves out a season with a day that it can't read, so the
// schema refuses the same days that the browser's own tests refuse.
func TestTheSchemaTakesTheDaysTheBrowserReads(t *testing.T) {
	cases := map[string]bool{
		"12-26": true, "02-29": true, "thanksgiving": true, "thanksgiving+1": true, "thanksgiving-30": true,
		"easter": true, "easter-46": true, "easter+60": true,
		"": false, "13-01": false, "12-1": false, "12-26 ": false, "advent": false, "thanksgiving1": false,
		"thanksgiving+": false, "thanksgiving+0": false, "thanksgiving+-1": false, "thanksgiving+31": false,
		"easter-61": false, "Easter": false,
	}
	for _, end := range []string{"from", "to"} {
		field := schemaField(t, catalogCRDVersion(t), "schema", "openAPIV3Schema", "properties", "spec",
			"properties", "seasons", "items", "properties", end).(map[string]any)
		pattern := regexp.MustCompile(field["pattern"].(string))
		for day, takes := range cases {
			if got := pattern.MatchString(day) && len(day) <= field["maxLength"].(int); got != takes {
				t.Errorf("%s: the schema takes %q = %t, want %t", end, day, got, takes)
			}
		}
	}
}

func TestTheSchemaHoldsTheOperatorsSeasons(t *testing.T) {
	seasons := schemaField(t, catalogCRDVersion(t), "schema", "openAPIV3Schema", "properties",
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

	themes := slices.Sorted(maps.Keys(seasonNames))
	var enum []string
	for _, theme := range schemaField(t, seasons, "items", "properties", "theme", "enum").([]any) {
		enum = append(enum, theme.(string))
	}
	slices.Sort(enum)
	if !slices.Equal(enum, themes) {
		t.Errorf("schema themes = %v, operator themes = %v", enum, themes)
	}
	if seasons["maxItems"] != len(themes) {
		t.Errorf("maxItems = %v, want one entry for each of the %d themes", seasons["maxItems"], len(themes))
	}
}
