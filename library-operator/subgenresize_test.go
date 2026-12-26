package main

// The longest list of subgenres that the schema takes, against the limits of
// what carries it: one environment variable, one annotation, and the Job.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestTheLongestListFitsWhatCarriesIt(t *testing.T) {
	const (
		// The kernel's MAX_ARG_STRLEN, for NAME=value and the byte that ends it.
		longestVariable = 128 << 10
		// The API server's limit for the annotations of one object.
		longestAnnotations = 256 << 10
		// The default --max-request-bytes of etcd is 1.5 MiB. A quarter of it
		// leaves room for the rest of the Job, and for a change of it.
		roomyJob = 1536 << 10 / 4
	)
	list := schemaField(t, catalogCRDVersion(t), "schema", "openAPIV3Schema", "properties", "spec",
		"properties", "subgenres").(map[string]any)
	field := func(keys ...string) map[string]any {
		return schemaField(t, list, append([]string{"items", "properties"}, keys...)...).(map[string]any)
	}
	// Four bytes is the most that one character takes in UTF-8, and the schema
	// refuses each character that JSON writes in more.
	widest := "𝄞"
	longest := field("maxMinutes")["maximum"].(int)
	entry := CatalogSubgenre{Picture: pictureBlackAndWhite, MaxMinutes: longest,
		Name: strings.Repeat(widest, field("name")["maxLength"].(int))}
	for range field("keywords")["maxItems"].(int) {
		entry.Keywords = append(entry.Keywords,
			strings.Repeat(widest, field("keywords", "items")["maxLength"].(int)))
	}
	var subgenres []CatalogSubgenre
	for at := range list["maxItems"].(int) {
		entry.Theme = fmt.Sprintf("%0*d", field("theme")["maxLength"].(int), at)
		subgenres = append(subgenres, entry)
	}
	if errs := objectErrors(t, catalogsCRD, catalogObject(t, subgenres)); len(errs) != 0 {
		t.Fatalf("the schema refuses the longest list: %v", errs)
	}

	job := jobOfEveryPhase(studioMovies(), subgenres)

	value := len(subgenresValue(subgenres))
	if variable := len(subgenresVariable) + 1 + value + 1; variable > longestVariable {
		t.Errorf("the variable takes %d bytes, want at most %d", variable, longestVariable)
	}
	if annotation := len(subgenresAnnotation) + value; annotation > longestAnnotations {
		t.Errorf("the annotation takes %d bytes, want at most %d", annotation, longestAnnotations)
	}
	encoded, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > roomyJob {
		t.Errorf("the Job takes %d bytes, want at most %d", len(encoded), roomyJob)
	}
	t.Logf("the value takes %d bytes, and the Job %d", value, len(encoded))
}
