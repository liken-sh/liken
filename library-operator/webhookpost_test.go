package main

// What the Job of a Library learns of its webhooks: the addresses, the tokens,
// and whether an earlier walk left rows.

import (
	"slices"
	"testing"
)

// A Library with webhooks.
func webhookMovies() *Library {
	library := studioMovies()
	library.Spec.Webhooks = []LibraryWebhook{
		{URL: "http://plain.test/hook"},
		{URL: "http://checked.test/hook", SecretRef: &SecretKeyRef{Name: "hook-token"}},
	}
	return library
}

// The scan of a walk notes the videos after it syncs, and the close container
// takes the addresses, and each token through a secretKeyRef, so no container
// reads the API server.
func TestAWalkOfALibraryWithWebhooksTakesTheirEnvironment(t *testing.T) {
	plan := libraryJob{mode: jobModeWalk, walked: true}

	job := buildLibraryJob(webhookMovies(), providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

	scan := containerEnvironment(*jobContainer(job, scanPhase))
	if scan[libraryNoteVideosVariable] == "" || scan[walkedBeforeVariable] != "true" {
		t.Errorf("scan env = %v, want the note and the earlier walk", scan)
	}
	closing := jobContainer(job, closeMode)
	if got := containerEnvironment(*closing)[libraryWebhooksVariable]; got != `["http://plain.test/hook","http://checked.test/hook"]` {
		t.Errorf("%s = %s, want both addresses in order", libraryWebhooksVariable, got)
	}
	var tokens []string
	for _, variable := range closing.Env {
		if variable.ValueFrom != nil && variable.ValueFrom.SecretKeyRef != nil &&
			variable.ValueFrom.SecretKeyRef.Name == "hook-token" {
			tokens = append(tokens, variable.Name+"="+variable.ValueFrom.SecretKeyRef.Key)
		}
	}
	if want := []string{webhookTokenVariable(1) + "=token"}; !slices.Equal(tokens, want) {
		t.Errorf("tokens = %v, want %v", tokens, want)
	}
}

// Every walk's scan is told of an earlier walk, because the sweep of
// the outputs of gone videos needs one, and a Library with no webhooks
// still notes no videos.
func TestAWalkOfALibraryWithoutWebhooksIsToldOfTheWalkBefore(t *testing.T) {
	plan := libraryJob{mode: jobModeWalk, walked: true}

	job := buildLibraryJob(studioMovies(), providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

	scan := containerEnvironment(*jobContainer(job, scanPhase))
	if scan[walkedBeforeVariable] != "true" || scan[syncTimeoutVariable] == "" {
		t.Errorf("scan env = %v, want the earlier walk and the sync timeout", scan)
	}
	if got, held := scan[libraryNoteVideosVariable]; held {
		t.Errorf("%s = %s, want none for a Library with no webhooks", libraryNoteVideosVariable, got)
	}
}

// A Job that fills gaps walks nothing and changes no video, so it posts
// nothing and takes no address.
func TestAGapJobTakesNoWebhook(t *testing.T) {
	library := webhookMovies()
	plan := libraryJob{mode: jobModeGaps, phases: servedPhases(library, providerSet{})[:1]}

	job := buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

	if got, held := containerEnvironment(*jobContainer(job, closeMode))[libraryWebhooksVariable]; held {
		t.Errorf("%s = %s, want none on a Job that does not walk", libraryWebhooksVariable, got)
	}
}
