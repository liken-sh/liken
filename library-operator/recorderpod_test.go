package main

import (
	"slices"
	"testing"
)

// The recorder runs the programs image, and reads everything from its
// environment.
func TestTheRecorderPodRunsTheProgressMode(t *testing.T) {
	catalog := housekeepingCatalog()
	environment := func(waits bool) map[string]string {
		pod := buildRecorderPod(catalog, testDatabases(catalog).progress, waits, testProgramsImage, testBusAddress,
			defaultTopicBase, defaultMediaTopicBase)
		container := pod.Spec.Containers[0]
		if container.Image != testProgramsImage ||
			!slices.Equal(container.Command, []string{"/library-operator-programs", "progress"}) {
			t.Errorf("the recorder runs %q of %s", container.Command, container.Image)
		}
		held := map[string]string{}
		for _, variable := range container.Env {
			held[variable.Name] = variable.Value
		}
		return held
	}

	held := environment(false)

	want := map[string]string{
		"LIBRARY_NAMESPACE":              catalog.Metadata.Namespace,
		"LIBRARY_CATALOG_NAME":           catalog.Metadata.Name,
		"LIBRARY_BUS_ADDRESS":            testBusAddress,
		"LIBRARY_TOPIC_BASE":             "liken/library",
		"LIBRARY_MEDIA_TOPIC_BASE":       "liken/media",
		"LIBRARY_PROGRESS_DATABASE":      progressDatabaseMountPath,
		"LIBRARY_PROGRESS_DATABASE_NAME": testDatabases(catalog).progress.name,
	}
	for name, value := range want {
		if held[name] != value {
			t.Errorf("%s = %q, want %q", name, held[name], value)
		}
	}
	if value, set := held["LIBRARY_PROGRESS_WAITS_FOR_IMPORT"]; set {
		t.Errorf("the recorder waits for an import: %q", value)
	}
	if value := environment(true)["LIBRARY_PROGRESS_WAITS_FOR_IMPORT"]; value != "true" {
		t.Errorf("beside a claim of an earlier release, the recorder gets %q, want true", value)
	}
}
