package main

// What these tests prove: each container that the operator starts from the
// Rust program asks for a mode and for facts that programs/testdata/containers.json
// names. A test of programs/ reads the same file and proves that the program
// has every one of them.

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// The names of a list that a container's environment gives with commas.
func commaNames(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' })
}

// programContainers is every container of a pod and a Job of this operator,
// for a library of each kind with a provider of each block.
func programContainers() []Container {
	var containers []Container
	add := func(pod PodSpec) { containers = append(containers, pod.Containers...) }

	for _, kind := range []string{libraryKindMovies, libraryKindSeries, libraryKindFranchises} {
		library := studioMovies()
		library.Spec.Kind = kind
		library.Spec.Trailers.Enabled = true
		var providers []*MetadataProvider
		for _, block := range providerBlocks {
			providers = append(providers, providerOfBlock(block.name, block.name))
		}
		add(testEnrichJob(library, "", providers...).Spec.Template.Spec)
	}
	library, catalog := studioMovies(), jellyfinCatalog()
	databases := testDatabases(catalog)
	add(buildCleanupJob(library, testProgramsImage).Spec.Template.Spec)
	add(buildTitlesPlaceJob(library, testJobImages, testJobBus, nil, false, testNow, titlesReadings{},
		testNow).Spec.Template.Spec)
	add(buildReporterPod(catalog, databases.catalog, testProgramsImage, testBusAddress, defaultTopicBase).Spec)
	add(buildRecorderPod(catalog, databases.progress, false, testProgramsImage, testBusAddress,
		defaultTopicBase, defaultMediaTopicBase).Spec)
	add(testJellyfinPod(catalog).Spec)
	add(buildJellyfinBackfillJob(catalog, testProgramsImage, testBusAddress, defaultTopicBase,
		defaultMediaTopicBase).Spec.Template.Spec)
	return containers
}

func TestEachContainerAsksTheProgramForAModeAndFactsItHas(t *testing.T) {
	const path = "programs/testdata/containers.json"
	type asked struct {
		Modes []string `json:"modes"`
		Facts []string `json:"facts"`
	}
	modes, facts := map[string]bool{}, map[string]bool{}
	for _, container := range programContainers() {
		if len(container.Command) != 2 || container.Command[0] != programsBinary {
			t.Errorf("%s runs %v, want a mode of %s", container.Name, container.Command, programsBinary)
			continue
		}
		modes[container.Command[1]] = true
		for _, fact := range commaNames(containerEnvironment(container)[libraryFactsVariable]) {
			facts[fact] = true
		}
	}

	var listed asked
	text, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(text, &listed)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(modes)); !slices.Equal(got, listed.Modes) {
		t.Errorf("the containers run the modes %q, and %s names %q", got, path, listed.Modes)
	}
	if got := slices.Sorted(maps.Keys(facts)); !slices.Equal(got, listed.Facts) {
		t.Errorf("the containers run the facts %q, and %s names %q", got, path, listed.Facts)
	}
}
