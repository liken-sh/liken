package main

// The Job that an old IMDb rating starts, once the datasets are newer and 30
// days have passed, and what its containers learn of the rows to open again.

import (
	"slices"
	"testing"
	"time"
)

// The reporter counts the episodes of every Library, so the operator takes
// them out where another block answers the rating.
func TestTheScheduleCountsEpisodesOnlyForAnIMDbAnswerer(t *testing.T) {
	report := &libraryReport{Gaps: map[string]int{factRatingIMDb: 5}, EpisodeGaps: map[string]int{factRatingIMDb: 5}}
	cases := []struct {
		name  string
		block string
		open  bool
	}{
		{name: "imdb answers", block: providerBlockIMDb, open: true},
		{name: "omdb answers", block: providerBlockOMDb, open: false},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := ratedLibrary(one.block, false)

			if got := phaseGapOpen(library, report, providers, []string{factRatingIMDb}, time.Now()); got != one.open {
				t.Errorf("phaseGapOpen = %v, want %v", got, one.open)
			}
		})
	}
}

// a Library whose one source is a Ready provider of the block the test names.
func ratedLibrary(block string, stale bool) (*Library, providerSet) {
	provider := &MetadataProvider{Metadata: ObjectMeta{Name: block, Namespace: "house"}}
	switch block {
	case providerBlockIMDb:
		provider.Spec.IMDb = &ProviderIMDb{}
	case providerBlockOMDb:
		provider.Spec.OMDb = &ProviderOMDb{SecretRef: SecretKeyRef{Name: "omdb-key"}}
	}
	provider.Status.Conditions = []Condition{{Type: conditionReady, Status: ConditionTrue}}
	if stale {
		provider.Status.Conditions = append(provider.Status.Conditions,
			Condition{Type: conditionStale, Status: ConditionTrue})
	}
	library := &Library{Metadata: ObjectMeta{Name: "movies", Namespace: "house"},
		Spec: LibrarySpec{Sources: []string{block}}}
	return library, providerSet{libraryKey("house", block): provider}
}

// A rating older than 30 days is work for an imdb answerer, unless IMDb has
// stopped replacing the file.
func TestAnOldRatingStartsAJobUnlessTheProviderIsStale(t *testing.T) {
	report := &libraryReport{Gaps: map[string]int{factRatingIMDb: 0},
		OldestAttempts: map[string]time.Time{factRatingIMDb: time.Now().Add(-31 * 24 * time.Hour)}}
	cases := []struct {
		name  string
		block string
		stale bool
		open  bool
	}{
		{name: "imdb answers", block: providerBlockIMDb, open: true},
		{name: "imdb answers and is stale", block: providerBlockIMDb, stale: true, open: false},
		{name: "omdb answers", block: providerBlockOMDb, open: false},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := ratedLibrary(one.block, one.stale)

			if got := phaseGapOpen(library, report, providers, []string{factRatingIMDb}, time.Now()); got != one.open {
				t.Errorf("phaseGapOpen = %v, want %v", got, one.open)
			}
		})
	}
}

// The operator writes the time of title.ratings into the Job only where an
// imdb provider answers the rating.
func TestTheRatingsTimeReachesTheJobOnlyForAnIMDbAnswerer(t *testing.T) {
	modified := testNow.Add(-time.Hour)
	cases := []struct {
		name  string
		block string
		want  []EnvVar
	}{
		{name: "imdb answers", block: providerBlockIMDb,
			want: []EnvVar{{Name: imdbRatingsModifiedVariable, Value: modified.Format(time.RFC3339)}}},
		{name: "omdb answers", block: providerBlockOMDb},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := ratedLibrary(one.block, false)
			providers[libraryKey("house", one.block)].Status.IMDb = &IMDbStatus{
				Datasets: []IMDbDataset{{Name: datasetTitleRatings, LastModified: modified}}}

			if got := imdbRatingEnv(library, providers); !slices.Equal(got, one.want) {
				t.Errorf("env = %+v, want %+v", got, one.want)
			}
		})
	}
}

// The day a rating turns 30 days old is a cause of its own: a Job that
// started before it has not answered it, and a Job that started after it
// has.
func TestAnAgedRatingIsACauseForAJobThatFillsGaps(t *testing.T) {
	now := time.Now().UTC()
	oldest := now.Add(-31 * 24 * time.Hour)
	cases := []struct {
		name    string
		started time.Time
		phases  []string
	}{
		{name: "the last Job started before the rating aged", started: now.Add(-2 * 24 * time.Hour),
			phases: []string{nfoContainerName}},
		{name: "the last Job started after the rating aged", started: now.Add(-time.Hour)},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := ratedLibrary(providerBlockIMDb, false)
			report := &libraryReport{
				Gaps:           map[string]int{factRatingIMDb: 0},
				OldestAttempts: map[string]time.Time{factRatingIMDb: oldest},
				Runs: []libraryRun{{Worker: workerEnrich, Job: "last", Started: one.started,
					Finished: one.started.Add(time.Minute)}},
			}

			var names []string
			for _, phase := range gapPhases(library, report, providers, servedPhases(library, providers), now) {
				names = append(names, phase.name)
			}
			if !slices.Equal(names, one.phases) {
				t.Errorf("phases = %v, want %v", names, one.phases)
			}
		})
	}
}

// A rating opens again only once its 30 days have passed.
func TestAReopenWaitsForTheThirtyDays(t *testing.T) {
	cases := []struct {
		name   string
		oldest map[string]time.Time
		open   bool
	}{
		{name: "no attempt yet", oldest: map[string]time.Time{}},
		{name: "ten days old", oldest: map[string]time.Time{factRatingIMDb: testNow.Add(-10 * 24 * time.Hour)}},
		{name: "31 days old", oldest: map[string]time.Time{factRatingIMDb: testNow.Add(-31 * 24 * time.Hour)},
			open: true},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library, providers := ratedLibrary(providerBlockIMDb, false)
			report := &libraryReport{OldestAttempts: one.oldest}

			if got := datasetRefreshHasWork(library, report, providers, factRatingIMDb, testNow); got != one.open {
				t.Errorf("work = %v, want %v", got, one.open)
			}
		})
	}
}
