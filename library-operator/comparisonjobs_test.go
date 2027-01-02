package main

// What this test reads: the comparison of two builds of the programs starts
// each container as the operator does, from comparison/testdata/jobs.json.

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// described is what a container gives its program: the mode, the facts, the
// names of its variables, its volumes, and its memory. The comparison has
// values of its own for the variables, for the household that it invents.
func described(name string, command []string, env map[string]string, mounts []string, memory string) string {
	return fmt.Sprintf("%s runs %v with the facts %q\n  variables: %s\n  volumes: %s\n  memory: %s",
		name, command, env[libraryFactsVariable], strings.Join(slices.Sorted(maps.Keys(env)), " "),
		strings.Join(mounts, ", "), memory)
}

func describedContainers(pod PodSpec) []string {
	var containers []string
	for _, container := range pod.Containers {
		var mounts []string
		for _, mount := range container.VolumeMounts {
			mounts = append(mounts, fmt.Sprintf("%s at %s (read only: %t)", mount.Name, mount.MountPath, mount.ReadOnly))
		}
		containers = append(containers, described(container.Name, container.Command, containerEnvironment(container),
			mounts, container.Resources.Limits["memory"]))
	}
	return containers
}

// The Job of a walk for a library of one kind, as the operator creates it in a
// cluster where every provider answers and the caches have their claims.
func comparedJob(library *Library, providers ...*MetadataProvider) *Job {
	set := providersOf(providers...)
	for _, provider := range providers {
		provider.Status.IMDb = &IMDbStatus{}
		provider.Status.Conditions = append(provider.Status.Conditions, Condition{Type: conditionCached, Status: ConditionTrue})
		library.Spec.Sources = append(library.Spec.Sources, provider.Metadata.Name)
	}
	plan := libraryJob{mode: jobModeWalk, phases: servedPhases(library, set), subtitleLanguages: []string{"en"},
		subgenres: []CatalogSubgenre{{Theme: "heists", Name: "Heists", Keywords: []string{"heist"}}}}
	return buildLibraryJob(library, set, nil, plan, testJobImages, testJobBus, testNow)
}

// A library with every setting that gives a container a variable.
func libraryOfTheComparison(kind string) *Library {
	library := studioMovies()
	library.Spec.Kind = kind
	if kind == libraryKindFranchises {
		library.Spec.Franchises = &LibraryFranchises{Art: LibraryArt{Claim: "art"}}
		return library
	}
	library.Spec.Trailers.Enabled = true
	library.Spec.Trickplay.Enabled, library.Spec.Appearances.Enabled, library.Spec.Titles.Enabled = true, true, true
	library.Spec.Webhooks = []LibraryWebhook{{URL: "https://hooks.example/", SecretRef: &SecretKeyRef{Name: "hooks"}}}
	return library
}

func TestTheComparisonStartsEachContainerAsTheOperatorDoes(t *testing.T) {
	const path = "comparison/testdata/jobs.json"
	var recorded map[string][]struct {
		Name    string
		Command []string
		Env     map[string]string
		Mounts  []struct {
			Name, Path string
			ReadOnly   bool
		}
		Memory string
	}
	text, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(text, &recorded)
	}
	if err != nil {
		t.Fatal(err)
	}
	var providers []*MetadataProvider
	for _, block := range providerBlocks {
		provider := providerOfBlock(block.name, block.name)
		if block.name == providerBlockOMDb {
			// The rating of IMDb comes from the files of the imdb provider.
			provider.Spec.Facts = []string{factRatingRottenTomatoes, factRatingMetacritic}
		}
		providers = append(providers, provider)
	}
	movies, series := libraryOfTheComparison(libraryKindMovies), libraryOfTheComparison(libraryKindSeries)
	franchises, catalog := libraryOfTheComparison(libraryKindFranchises), jellyfinCatalog()
	titlesPlace := func(library *Library) *Job {
		return buildTitlesPlaceJob(library, testJobImages, testJobBus, []string{"en"}, false, testNow, titlesReadings{}, testNow)
	}
	jobs := map[string]*Job{
		"films":              comparedJob(movies, providers...),
		"shows":              comparedJob(series, providers...),
		"franchises":         comparedJob(franchises),
		"titles-place-films": titlesPlace(movies),
		"titles-place-shows": titlesPlace(series),
		"cleanup-films":      buildCleanupJob(movies, testProgramsImage),
		"cleanup-shows":      buildCleanupJob(series, testProgramsImage),
		"cleanup-franchises": buildCleanupJob(franchises, testProgramsImage),
	}
	pods := map[string]PodSpec{"report": buildReporterPod(catalog, testDatabases(catalog).catalog, testProgramsImage,
		testBusAddress, defaultTopicBase).Spec}
	for name, job := range jobs {
		mountCatalog(job, "catalog")
		pods[name] = job.Spec.Template.Spec
	}
	for name, pod := range pods {
		t.Run(name, func(t *testing.T) {
			var want []string
			for _, container := range recorded[name] {
				var mounts []string
				for _, mount := range container.Mounts {
					mounts = append(mounts, fmt.Sprintf("%s at %s (read only: %t)", mount.Name, mount.Path, mount.ReadOnly))
				}
				want = append(want, described(container.Name, container.Command, container.Env, mounts, container.Memory))
			}
			got := describedContainers(pod)
			if !slices.Equal(got, want) {
				t.Errorf("the operator starts\n%s\nand %s has\n%s", strings.Join(got, "\n"), path, strings.Join(want, "\n"))
			}
		})
	}
}
