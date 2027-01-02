package main

// subgenres.go is spec.subgenres of a Catalog: the subgenres that the home
// page can have a strip of, and the rule that puts a title in each. The
// operator knows no subgenre of its own. examples/subgenres.yaml is the list
// that a household starts from (plan 114).
//
// The containers of a library Job score the titles, and none of them reads a
// Kubernetes object, so the operator writes the list into the Job. Every
// container that reads a title's folder replaces the title's rows, so one
// without the list would delete the rows that another one wrote.

import (
	"encoding/json"
	"strings"
)

// One subgenre of a Catalog. A title is in it when it has one of the keywords
// as a whole tag, when its pictures fit, or when it is a film that is short
// enough.
type CatalogSubgenre struct {
	// The key of the strip, which the rows of the catalog carry.
	Theme string `json:"theme"`
	// The heading a person reads.
	Name     string   `json:"name"`
	Keywords []string `json:"keywords,omitempty"`
	// What the pictures of a film must show: BlackAndWhite, or empty for a
	// subgenre that reads no picture.
	Picture string `json:"picture,omitempty"`
	// The running time of the longest film in the subgenre, or 0 for a subgenre
	// that reads no length.
	MaxMinutes int `json:"maxMinutes,omitempty"`
}

// The annotation of a library Job's pod that holds the list as JSON, and the
// variable each container reads it from. Nearly every container of the pod
// needs the list, and an object in Kubernetes has a limit of about 1.5 MB, so
// the pod holds the list once and each container's variable refers to it. The
// kernel starts no program with a variable over 128 KiB, and the limits of
// the schema keep the longest list under that.
const (
	subgenresAnnotation = "library.liken.sh/subgenres"
	subgenresFieldPath  = "metadata.annotations['" + subgenresAnnotation + "']"
	subgenresVariable   = "LIBRARY_SUBGENRES"
)

// The annotation for the pod of a Job, and none for a Catalog that lists no
// subgenre.
func subgenresAnnotations(subgenres []CatalogSubgenre) map[string]string {
	if len(subgenres) == 0 {
		return nil
	}
	return map[string]string{subgenresAnnotation: subgenresValue(subgenres)}
}

// The variable for one container of that pod. A Catalog that lists no
// subgenre sets none.
func subgenresEnv(subgenres []CatalogSubgenre) []EnvVar {
	if len(subgenres) == 0 {
		return nil
	}
	return []EnvVar{{Name: subgenresVariable, ValueFrom: &EnvVarSource{
		FieldRef: &ObjectFieldSelector{FieldPath: subgenresFieldPath},
	}}}
}

// The encoder leaves an & as it is. The default writes it as six bytes, for a
// value that goes into HTML.
func subgenresValue(subgenres []CatalogSubgenre) string {
	var value strings.Builder
	encoder := json.NewEncoder(&value)
	encoder.SetEscapeHTML(false)
	// A list of strings always encodes.
	_ = encoder.Encode(subgenres)
	return strings.TrimSuffix(value.String(), "\n")
}
