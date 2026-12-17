package main

// playschema_test.go reads the Play CRD as the cluster applies it. The API
// server prunes each field that the schema does not name, so a field of the
// Go type that the schema lacks would never reach the display.

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"sigs.k8s.io/yaml"
)

// specSchema walks the schema of a Play's spec, in the one version the CRD
// serves, along the keys.
func specSchema(t *testing.T, keys ...string) map[string]any {
	t.Helper()
	body, err := os.ReadFile("deploy/plays-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	node := document["spec"].(map[string]any)["versions"].([]any)[0]
	for _, key := range append([]string{"schema", "openAPIV3Schema", "properties", "spec", "properties"}, keys...) {
		node = node.(map[string]any)[key]
		if node == nil {
			t.Fatalf("the schema has no %s", key)
		}
	}
	return node.(map[string]any)
}

// missingFields lists each key of a JSON value that the schema does not name,
// by its path. A list is checked through its items' schema.
func missingFields(schema map[string]any, value any, path string) []string {
	var missing []string
	switch value := value.(type) {
	case map[string]any:
		properties, _ := schema["properties"].(map[string]any)
		for key, inner := range value {
			field, held := properties[key].(map[string]any)
			if !held {
				missing = append(missing, path+"."+key)
				continue
			}
			missing = append(missing, missingFields(field, inner, path+"."+key)...)
		}
	case []any:
		items, _ := schema["items"].(map[string]any)
		for _, inner := range value {
			missing = append(missing, missingFields(items, inner, path+"[]")...)
		}
	}
	slices.Sort(missing)
	return missing
}

// Every field of a video entry survives the API server, so the display gets
// the frame and the active area that the library wrote.
func TestThePlaySchemaKeepsEveryFieldOfAVideoStream(t *testing.T) {
	presentation := Presentation{Video: []PlayVideo{
		{Stream: 0, Width: 1920, Height: 1080, ActiveArea: &PlayActiveArea{Left: 0, Top: 131, Width: 1920, Height: 817}},
	}}
	written, err := json.Marshal(presentation)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(written, &value); err != nil {
		t.Fatal(err)
	}

	schema := specSchema(t, "items", "items", "properties", "presentation")
	if missing := missingFields(schema, value, "presentation"); len(missing) > 0 {
		t.Errorf("the schema prunes %v", missing)
	}
}

// mpv exits at once on a start that it cannot parse, and the playback pod
// then fails on every attempt. So the API server refuses such a Play. The
// API server matches a pattern with Go's regexp package, as this test does.
func TestThePlaySchemaRefusesAStartThatMPVCannotParse(t *testing.T) {
	pattern, _ := specSchema(t, "start")["pattern"].(string)
	start := regexp.MustCompile(pattern)
	cases := []struct {
		start string
		want  bool
	}{
		{"600", true},
		{"12.5", true},
		{"1:30", true},
		{"90:00", true},
		{"0:00:37", true},
		{"0:10:00", true},
		{"1:02:03.25", true},
		{"2m", false},
		{"1h30m", false},
		{"10:99", false},
		{"1:60:00", false},
		{"1:2:3:4", false},
		{"", false},
	}
	for _, each := range cases {
		t.Run(each.start, func(t *testing.T) {
			if got := start.MatchString(each.start); got != each.want {
				t.Errorf("the schema accepts the start %q: %v, want %v", each.start, got, each.want)
			}
		})
	}
}
