package main

import (
	"testing"
)

// The work lists the close container publishes before it writes the
// finished run.

// The close container of a Library that runs a heavy fact names the fact and
// the broker, and a Library that runs none names neither.
func TestTheCloseContainerNamesTheListsAndTheBroker(t *testing.T) {
	cases := []struct {
		name    string
		library *Library
		lists   string
	}{
		{name: "trickplay on", library: trickplayMovies(), lists: factTrickplay},
		{name: "appearances on", library: spreadAppearances(1), lists: factAppearances},
		{name: "no heavy fact", library: studioMovies()},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			plan := libraryJob{mode: jobModeGaps, phases: servedPhases(one.library, providerSet{})[:1]}
			job := buildLibraryJob(one.library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			env := containerEnvironment(*jobContainer(job, closeMode))

			if env[libraryWorkListsVariable] != one.lists {
				t.Errorf("%s = %q, want %q", libraryWorkListsVariable, env[libraryWorkListsVariable], one.lists)
			}
			if wantBus := one.lists != ""; (env[busAddressVariable] == testBusAddress) != wantBus ||
				(env[topicBaseVariable] == defaultTopicBase) != wantBus {
				t.Errorf("env = %v, want the broker named: %v", env, wantBus)
			}
		})
	}
}
