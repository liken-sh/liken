package main

// When a Job asks who died: in each walk, and once at the end of a day.

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// A Library with the two sources, in the order a person may write them.
func mourningLibrary(sources ...string) (*Library, providerSet) {
	library := studioMovies()
	library.Spec.Sources = sources
	wikidata := readyProvider("wikidata", "house")
	wikidata.Spec.TMDb, wikidata.Spec.Wikidata = nil, &ProviderWikidata{}
	return library, providerSet{
		libraryKey("house", "tmdb"):     readyProvider("tmdb", "house"),
		libraryKey("house", "wikidata"): wikidata,
	}
}

// The fact runs first in the contributors container, and only where TMDb can
// confirm what it finds.
func TestTheDeathsRunWhereBothSourcesServe(t *testing.T) {
	people := strings.Join(contributorFactNames, ",")
	cases := []struct {
		name    string
		sources []string
		want    string
	}{
		{name: "both", sources: []string{"tmdb", "wikidata"}, want: factContributorDeaths + "," + people},
		{name: "both, Wikidata first", sources: []string{"wikidata", "tmdb"}, want: factContributorDeaths + "," + people},
		{name: "TMDb alone", sources: []string{"tmdb"}, want: people},
		{name: "Wikidata alone", sources: []string{"wikidata"}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)

			if got := strings.Join(servedContributorFacts(library, providers), ","); got != one.want {
				t.Errorf("facts = %q, want %q", got, one.want)
			}
		})
	}
}

// An operator that was just upgraded has a report with nothing about the fact.
// Its first walk carries the fact, with TMDb's key beside it.
func TestTheFirstWalkAfterAnUpgradeAsks(t *testing.T) {
	library, providers := mourningLibrary("wikidata", "tmdb")
	report := &libraryReport{Runs: walkedRuns(testNow.Add(-time.Hour)), Gaps: map[string]int{factProbe: 0}}

	plan, due := nextLibraryJob(library, report, nil, providers, nil, testNow)

	if !due || plan.mode != jobModeWalk {
		t.Fatalf("plan = %s, due %v, want the walk", plan.mode, due)
	}
	job := buildLibraryJob(library, providers, nil, plan, testJobImages, testJobBus, testNow)
	container := jobContainer(job, contributorsContainerName)
	if container == nil {
		t.Fatalf("containers = %v, want the people's", jobContainerNames(job))
	}
	facts := containerEnvironment(*container)[libraryFactsVariable]
	if !strings.HasPrefix(facts, factContributorDeaths+","+factContributorIDs) {
		t.Errorf("%s = %q, want the deaths and then the ids", libraryFactsVariable, facts)
	}
	if !slices.ContainsFunc(container.Env, func(env EnvVar) bool { return env.Name == providerTokenVariable(providerBlockTMDb) }) {
		t.Errorf("env = %+v, want TMDb's key", container.Env)
	}
}

// The end of the day starts one Job where no walk has come, whatever the
// count of the last report says, and the Job that started after it is the
// answer.
func TestTheEndOfTheDayStartsOneJob(t *testing.T) {
	cases := []struct {
		name    string
		sources []string
		asked   time.Duration
		started time.Duration
		gap     int
		want    []string
	}{
		{name: "a day has passed", sources: []string{"tmdb", "wikidata"}, asked: 25 * time.Hour, started: 25 * time.Hour,
			want: []string{contributorsContainerName}},
		{name: "a day has passed, and a Job ran since", sources: []string{"tmdb", "wikidata"},
			asked: 25 * time.Hour, started: 30 * time.Minute, gap: 1},
		{name: "inside the day", sources: []string{"tmdb", "wikidata"}, asked: 23 * time.Hour, started: 23 * time.Hour},
		{name: "inside the day, with an old count", sources: []string{"tmdb", "wikidata"},
			asked: 2 * time.Hour, started: 2 * time.Hour, gap: 1},
		{name: "no Wikidata", sources: []string{"tmdb"}, asked: 25 * time.Hour, started: 25 * time.Hour, gap: 1},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)
			started := testNow.Add(-one.started - time.Minute)
			report := &libraryReport{
				Gaps:           map[string]int{factContributorDeaths: one.gap},
				OldestAttempts: map[string]time.Time{factContributorDeaths: testNow.Add(-one.asked)},
				Runs: []libraryRun{{Worker: workerEnrich, Job: "last", Started: started,
					Finished: started.Add(5 * time.Minute)}},
			}

			var names []string
			for _, phase := range gapPhases(library, report, providers, servedPhases(library, providers), testNow) {
				names = append(names, phase.name)
			}

			if !slices.Equal(names, one.want) {
				t.Errorf("phases = %v, want %v", names, one.want)
			}
		})
	}
}

// The gap that waits for its day leaves a Library Idle, and a Library that
// never asks has no such gap.
func TestTheDailyGapKeepsNoLibraryEnriching(t *testing.T) {
	cases := []struct {
		name    string
		sources []string
		want    map[string]int
	}{
		{name: "both sources", sources: []string{"tmdb", "wikidata"}, want: map[string]int{factProbe: 0, factContributorDeaths: 1}},
		{name: "TMDb alone", sources: []string{"tmdb"}, want: map[string]int{factProbe: 0}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := mourningLibrary(one.sources...)
			counted := &libraryReport{Titles: 4, Runs: walkedRuns(testNow), Gaps: map[string]int{factProbe: 0, factContributorDeaths: 1}}
			seen := scanning()
			seen.report = reportFor(library, counted, providers)

			status := deriveLibraryStatus(library, seen, testNow)

			if status.Phase != phaseIdle || !maps.Equal(status.Gaps, one.want) {
				t.Errorf("phase = %s, gaps = %v, want %s and %v", status.Phase, status.Gaps, phaseIdle, one.want)
			}
			if len(counted.Gaps) != 2 {
				t.Errorf("the reporter's own counts = %v, want them left alone", counted.Gaps)
			}
		})
	}
}
