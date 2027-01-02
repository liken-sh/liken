package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Which phases the Job of a Library has, from its sources and its spec, and what
// each container learns of the household and the Catalog.

// A Library whose sources serve no art fact runs no art container.
func TestNoProviderServesArt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		identityOnly := seedProvider(cluster, "tmdb", "house", factIdentity)
		identityOnly.Status.Conditions = []Condition{
			{Type: conditionReady, Status: ConditionTrue, Reason: reasonReachable},
		}
		set := providerSet{"house/tmdb": identityOnly}
		library := &Library{
			Metadata: ObjectMeta{Name: "movies", Namespace: "house"},
			Spec:     LibrarySpec{Sources: []string{"tmdb"}},
		}

		if served := servedArtFacts(library, set); len(served) != 0 {
			t.Errorf("facts = %v, want none, because the provider serves no art fact", served)
		}
		identityOnly.Spec.Facts = []string{factIdentity, factLogo}
		if served := servedArtFacts(library, set); !slices.Equal(served, []string{factLogo}) {
			t.Errorf("facts = %v, want the logo alone", served)
		}
	})
}

func TestOnlyASourceWithTaglinesRunsTheFact(t *testing.T) {
	cases := []struct {
		name     string
		provider *MetadataProvider
		want     bool
	}{
		{name: "TMDb", provider: readyProvider("tmdb", "house"), want: true},
		{name: "TMDb narrowed to the overview", provider: readyProvider("tmdb", "house", factOverview)},
		{name: "OMDb", provider: providerOfBlock("omdb", providerBlockOMDb)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			job := testEnrichJob(studioMovies(), "", test.provider)

			facts := commaNames(containerEnvironment(*jobContainer(job, nfoContainerName))[libraryFactsVariable])

			if got := strings.Contains(strings.Join(facts, " ")+" ", factTagline+" "); got != test.want {
				t.Errorf("facts = %v, want the tagline %v", facts, test.want)
			}
		})
	}
}

// The nfo container serves other facts too, so it learns apart which blocks
// may answer this one.
func TestTheKeywordsAskOnlyTheProvidersThatServeThem(t *testing.T) {
	tmdb := providerOfBlock("tmdb", providerBlockTMDb)
	narrowed := providerOfBlock("narrowed", providerBlockTMDb)
	narrowed.Spec.Facts = []string{factIdentity, factOverview}
	wikidata := providerOfBlock("wikidata", providerBlockWikidata)
	refused := providerOfBlock("refused", providerBlockWikidata)
	refused.Status.Conditions = []Condition{{Type: conditionReady, Status: ConditionFalse, Reason: reasonUnreachable}}
	omdb := providerOfBlock("omdb", providerBlockOMDb)
	cases := []struct {
		name    string
		sources []string
		want    string
	}{
		{"every one that serves it", []string{"wikidata", "omdb", "tmdb"}, "wikidata,tmdb"},
		{"spec.facts leaves it out", []string{"narrowed", "wikidata"}, "wikidata"},
		{"a second account of the block serves it", []string{"narrowed", "tmdb"}, "tmdb"},
		{"one that is not Ready", []string{"tmdb", "refused"}, "tmdb"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			env := providerEnv(libraryWithSources(test.sources...),
				providersOf(tmdb, narrowed, wikidata, refused, omdb), nil)
			at := slices.IndexFunc(env, func(variable EnvVar) bool { return variable.Name == keywordSourcesVariable })
			if at < 0 || env[at].Value != test.want {
				t.Errorf("env = %+v, want %s=%s", env, keywordSourcesVariable, test.want)
			}
		})
	}
}

// The contributors container stands only where the Library's sources serve one
// of the people facts, and it names all three.
func TestTheContributorsContainerStandsWhereASourceServesAPeopleFact(t *testing.T) {
	cases := []struct {
		name  string
		facts []string
		want  string
	}{
		{name: "a provider that serves the art alone", facts: []string{factPoster}},
		{
			name:  "a provider that serves the people",
			facts: nil,
			want:  "contributor.ids,contributor.biography,contributor.headshot",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				job := testEnrichJob(studioMovies(), "", readyProvider("tmdb", "house", test.facts...))

				people := jobContainer(job, contributorsContainerName)
				if test.want == "" {
					if people != nil {
						t.Fatal("the pod holds a contributors container, want none")
					}
					return
				}
				if people == nil {
					t.Fatalf("the pod holds no contributors container, containers = %v", jobContainerNames(job))
				}
				if got := containerEnvironment(*people)[libraryFactsVariable]; got != test.want {
					t.Errorf("%s = %q, want %q", libraryFactsVariable, got, test.want)
				}
			})
		})
	}
}

// A merge is work only for a phase that runs contributor.ids, and a credit
// move only for a phase that runs credits, because each runs in the container
// of that fact.
func TestAMergeGapOpensThePhaseThatRunsItsFact(t *testing.T) {
	cases := []struct {
		name  string
		gap   string
		facts []string
		want  bool
	}{
		{name: "a merge where the source serves the ids", gap: factContributorMerge,
			facts: []string{factContributorIDs}, want: true},
		{name: "a merge where the source serves the identity alone", gap: factContributorMerge,
			facts: []string{factIdentity}},
		{name: "a move where the source serves the credits", gap: factCreditsMove,
			facts: []string{factCredits}, want: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			report := &libraryReport{Gaps: map[string]int{test.gap: 1}}

			if got := phaseGapOpen(studioMovies(), report, providerSet{}, test.facts, time.Now()); got != test.want {
				t.Errorf("phaseGapOpen = %v, want %v", got, test.want)
			}
		})
	}
}

// A library of movies runs the phase unless its owner turns it off.
func TestTheColorPhaseRunsForMoviesThatDoNotTurnItOff(t *testing.T) {
	off, on := false, true
	cases := []struct {
		name  string
		kind  string
		color LibraryColor
		want  bool
	}{
		{"a library of movies that states nothing", libraryKindMovies, LibraryColor{}, true},
		{"a library of movies that turns it on", libraryKindMovies, LibraryColor{Enabled: &on}, true},
		{"a library of movies that turns it off", libraryKindMovies, LibraryColor{Enabled: &off}, false},
		{"a library of series", libraryKindSeries, LibraryColor{}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := &Library{Spec: LibrarySpec{Kind: test.kind, Color: test.color}}
			plan := libraryJob{mode: jobModeWalk, phases: servedPhases(library, providerSet{})}

			job := buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			if got := jobContainer(job, colorContainerName) != nil; got != test.want {
				t.Errorf("the Job has the container = %v, want %v", got, test.want)
			}
		})
	}
}

func TestTheStatusCountsTheColorOnlyWhereItRuns(t *testing.T) {
	off := false
	cases := []struct {
		name  string
		color LibraryColor
		want  map[string]int
	}{
		{"a library that states nothing", LibraryColor{}, map[string]int{factColor: 7, factProbe: 2}},
		{"a library that turns it off", LibraryColor{Enabled: &off}, map[string]int{factProbe: 2}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Color = test.color
			seen := scanning()
			seen.report = &libraryReport{Gaps: map[string]int{factColor: 7, factProbe: 2}}

			if got := deriveLibraryStatus(library, seen, testNow).Gaps; !maps.Equal(got, test.want) {
				t.Errorf("status.gaps = %v, want %v", got, test.want)
			}
			if len(seen.report.Gaps) != 2 {
				t.Error("the status changed the report that the schedule reads")
			}
		})
	}
}

// The probe is a time-limited phase, so a walk's Job ends before its
// deadline however long the probe's gap is.
func TestTheProbeIsATimeLimitedPhase(t *testing.T) {
	if !timeLimitedPhases[factProbe] {
		t.Error("the probe phase has no time limit")
	}
}

// A first read of a library takes hours, so the phase has a time limit, and
// the operator schedules the next Job while the gap is open.
func TestTheDialoguePhaseHasATimeLimit(t *testing.T) {
	if !timeLimitedPhases[dialogueContainerName] {
		t.Error("the dialogue phase has no time limit")
	}
}

// The walk opens the gap for a new language, so every container that reads a
// folder has the languages, and none has them where the Library turns the fact
// off.
func TestTheContainersKnowTheLanguagesOfTheDialogue(t *testing.T) {
	off := false
	tests := []struct {
		name     string
		dialogue LibraryDialogue
		want     string
		runs     bool
	}{
		{name: "a library that states nothing", want: "en,es", runs: true},
		{name: "a library that turns it off", dialogue: LibraryDialogue{Enabled: &off}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Dialogue = test.dialogue
			plan := libraryJob{mode: jobModeWalk, phases: servedPhases(library, providerSet{}), subtitleLanguages: []string{"en-US", "es"}}

			job := buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			for _, container := range []string{scanPhase, factProbe} {
				if got := containerEnvironment(*jobContainer(job, container))[libraryDialogueLanguagesVariable]; got != test.want {
					t.Errorf("%s reads %s = %q, want %q", container, libraryDialogueLanguagesVariable, got, test.want)
				}
			}
			if got := slices.Contains(plan.included(), dialogueContainerName); got != test.runs {
				t.Errorf("the Job has the dialogue phase = %v, want %v", got, test.runs)
			}
			if got := libraryRunsFact(library, factDialogue); got != test.runs {
				t.Errorf("the metrics count the dialogue gap = %v, want %v", got, test.runs)
			}
		})
	}
}

func TestTheStatusCountsTheDialogueOnlyWhereItRuns(t *testing.T) {
	off := false
	for _, test := range []struct {
		name     string
		dialogue LibraryDialogue
		want     map[string]int
	}{
		{name: "a library that states nothing", want: map[string]int{factDialogue: 7, factProbe: 2}},
		{name: "a library that turns it off", dialogue: LibraryDialogue{Enabled: &off}, want: map[string]int{factProbe: 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Dialogue = test.dialogue
			seen := scanning()
			seen.report = &libraryReport{Gaps: map[string]int{factDialogue: 7, factProbe: 2}}

			if got := deriveLibraryStatus(library, seen, testNow).Gaps; !maps.Equal(got, test.want) {
				t.Errorf("status.gaps = %v, want %v", got, test.want)
			}
			if len(seen.report.Gaps) != 2 {
				t.Error("the status changed the report that the schedule reads")
			}
		})
	}
}

// The household's subtitle languages travel from MediaPreferences to the
// close container, which reads them to choose the subtitle file.
func TestTheSubtitleLanguagesReachTheCloseContainer(t *testing.T) {
	preferences := &MediaPreferencesList{Items: []MediaPreferences{{
		Metadata: ObjectMeta{Name: mediaPreferencesName},
		Spec:     MediaPreferencesSpec{SubtitleLanguages: []string{"de", "en"}},
	}}}
	plan := libraryJob{mode: jobModeGaps, subtitleLanguages: householdSubtitleLanguages(preferences)}
	job := buildLibraryJob(studioMovies(), providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

	languages := containerEnvironment(*jobContainer(job, closeMode))[librarySubtitleLanguagesVariable]

	if languages != "de,en" {
		t.Errorf("languages = %q, want the household's", languages)
	}
}

// A walk Job with every phase of the table, whether or not a source serves it,
// so a phase that is added later is in it.
func jobOfEveryPhase(library *Library, subgenres []CatalogSubgenre) *Job {
	plan := libraryJob{mode: jobModeWalk, subgenres: subgenres}
	for _, phase := range libraryPhases {
		plan.phases = append(plan.phases, servedPhase{phaseSpec: phase, served: []string{phase.name}})
	}
	return buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)
}

func TestAJobOfACatalogWithNoSubgenreHasNoList(t *testing.T) {
	job := jobOfEveryPhase(studioMovies(), nil)

	if held := job.Spec.Template.Metadata.Annotations; len(held) != 0 {
		t.Errorf("annotations = %v, want none", held)
	}
	for _, container := range job.Spec.Template.Spec.Containers {
		if _, held := containerEnvironment(container)[subgenresVariable]; held {
			t.Errorf("%s has %s, want no variable", container.Name, subgenresVariable)
		}
	}
}

func TestAPassGivesTheJobTheSubgenresOfTheCatalog(t *testing.T) {
	cluster := newFakeCluster()
	library := boundHouse(cluster)
	choice := standingCatalog()
	choice.catalog.Spec.Subgenres = []CatalogSubgenre{{Theme: "heists", Name: "Heists", Keywords: []string{"heist"}}}

	if err := reportingOperator(t, cluster).reconcile(t.Context(), library, choice, nil, nil, providerSet{}, testNow); err != nil {
		t.Fatal(err)
	}

	jobs := cluster.heldJobs()
	want := `[{"theme":"heists","name":"Heists","keywords":["heist"]}]`
	if len(jobs) != 1 || jobs[0].Spec.Template.Metadata.Annotations[subgenresAnnotation] != want {
		t.Errorf("jobs = %+v, want one whose pod holds %s", jobs, want)
	}
}
