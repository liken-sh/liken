package main

// What these tests read: which titles a subgenre of the Catalog takes, what a
// changed list does to the rows of titles that did not change, and which
// containers of a Job have the list.

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestATagThatNamesASubgenreMakesAMember(t *testing.T) {
	subgenres := []CatalogSubgenre{
		{Theme: "heists", Name: "Heists", Keywords: []string{"heist film", "heist"}},
		{Theme: "time-travel", Name: "Time travel", Keywords: []string{" Time Travel ", "time loop"}},
	}
	cases := []struct {
		name string
		tags []themeTag
		want []themePoint
	}{
		{"a class", []themeTag{{"heist film", true}}, []themePoint{{"class", 4, "heist film"}}},
		{"a keyword, whatever its case", []themeTag{{"Heist", false}}, []themePoint{{"keyword", 4, "Heist"}}},
		{"spaces around the keyword of the list", []themeTag{{"time travel", false}}, []themePoint{{"keyword", 4, "time travel"}}},
		{"spaces around the tag", []themeTag{{" heist", false}}, []themePoint{{"keyword", 4, " heist"}}},
		{"a class before a keyword", []themeTag{{"heist", false}, {"heist film", true}}, []themePoint{{"class", 4, "heist film"}}},
		{"two subgenres", []themeTag{{"time loop", false}, {"heist", false}},
			[]themePoint{{"keyword", 4, "heist"}, {"keyword", 4, "time loop"}}},
		{"a tag that holds the word", []themeTag{{"failed heist", false}}, nil},
		{"a part of the keyword", []themeTag{{"time", false}}, nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var got []themePoint
			for _, row := range scoreThemes(themeSubject{kind: "movies", title: "The Paper Safe", tags: test.tags}, subgenres) {
				got = append(got, row.Evidence...)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("evidence = %v, want %v", got, test.want)
			}
		})
	}
}

func TestASubgenreWithAPictureTakesTheFilmsWithNoColor(t *testing.T) {
	silents := CatalogSubgenre{Theme: "silents", Name: "Silents", Picture: pictureBlackAndWhite}
	either := silents
	either.Keywords = []string{"silent film"}
	gray := []pictureEvidence{{pictures: 100, colorless: 100, seconds: 5400}}
	cases := []struct {
		name     string
		subgenre CatalogSubgenre
		subject  themeSubject
		want     string
	}{
		{"no color", silents, themeSubject{kind: "movies", pictures: gray}, "picture"},
		{"color", silents, themeSubject{kind: "movies", pictures: []pictureEvidence{{pictures: 100, seconds: 5400}}}, ""},
		{"no picture was measured", silents, themeSubject{kind: "movies", seconds: 5400}, ""},
		{"keywords as well, and the pictures fit", either, themeSubject{kind: "movies", pictures: gray}, "picture"},
		{"keywords as well, and a tag fits", either,
			themeSubject{kind: "movies", tags: []themeTag{{"silent film", false}}}, "keyword"},
		{"keywords alone, and no color", CatalogSubgenre{Theme: "silents", Keywords: []string{"silent film"}},
			themeSubject{kind: "movies", pictures: gray}, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			point, member := test.subgenre.point(test.subject)
			if point.Signal != test.want || member != (test.want != "") {
				t.Errorf("point = %+v, %v, want the signal %q", point, member, test.want)
			}
		})
	}
}

// One full walk of the volume under a list, with its prune, and the rows it
// leaves of the subgenres, with their names.
func subgenreRowsAfterWalk(t *testing.T, catalog *Catalog, root string, subgenres []CatalogSubgenre, at time.Time) []string {
	t.Helper()
	scan := &scanner{root: root, library: "house/movies", kind: libraryKindMovies, catalog: catalog,
		subgenres: givenSubgenres{list: subgenres}}
	walk := &walkResult{}
	for folder := range scan.walkFolders(t.Context()) {
		appendFolder(walk, folder)
	}
	if err := flushWalk(t.Context(), catalog, walk, at.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneLibrary(t.Context(), catalog, "house/movies", at.UnixNano()); err != nil {
		t.Fatal(err)
	}
	rows, err := catalog.queryStrings(t.Context(),
		`SELECT item || '|' || theme || '|' || name FROM themes WHERE season = 0 ORDER BY item, theme`, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// Nothing on the volume changes between the walks, so a walk that skipped a
// folder with no change would fail here.
func TestAChangedListChangesTheRowsOfUnchangedTitles(t *testing.T) {
	catalog := newThemeCatalog(t)
	root := t.TempDir()
	for name, tag := range map[string]string{"The Paper Safe (1999)": "heist", "The Borrowed Thursday (2004)": "time loop"} {
		writeFile(t, filepath.Join(root, name, name+".mkv"), "video")
		writeFile(t, filepath.Join(root, name, movieNFOName),
			`<movie><title>`+name[:len(name)-len(" (0000)")]+`</title><tag>`+tag+`</tag></movie>`)
	}
	heists := CatalogSubgenre{Theme: "heists", Name: "Heists", Keywords: []string{"heist"}}
	loops := CatalogSubgenre{Theme: "time-travel", Name: "Time travel", Keywords: []string{"time loop"}}
	renamed := heists
	renamed.Name = "The big job"
	started := time.Now().Add(-time.Hour)

	steps := []struct {
		name      string
		subgenres []CatalogSubgenre
		want      []string
	}{
		{"a list of one", []CatalogSubgenre{heists}, []string{"heists|Heists"}},
		{"one added", []CatalogSubgenre{heists, loops}, []string{"heists|Heists", "time-travel|Time travel"}},
		{"one renamed", []CatalogSubgenre{renamed, loops}, []string{"heists|The big job", "time-travel|Time travel"}},
		{"one removed", []CatalogSubgenre{loops}, []string{"time-travel|Time travel"}},
	}
	for at, step := range steps {
		rows := subgenreRowsAfterWalk(t, catalog, root, step.subgenres, started.Add(time.Duration(at)*time.Minute))
		var got []string
		for _, row := range rows {
			_, theme, _ := strings.Cut(row, "|")
			got = append(got, theme)
		}
		slices.Sort(got)
		if !slices.Equal(got, step.want) {
			t.Errorf("%s: rows = %v, want %v", step.name, got, step.want)
		}
	}
	if rows := subgenreRowsAfterWalk(t, catalog, root, nil, started.Add(time.Hour)); len(rows) != 0 {
		t.Errorf("a Catalog with no list: rows = %v, want none", rows)
	}
}

// The rule of a series library scores the shows, as the rule of a movies
// library scores the films.
func TestAWalkOfSeriesPutsAShowInASubgenre(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Penny Ledger", "Season 01", "Penny Ledger - S01E01.mkv"), "video")
	writeFile(t, filepath.Join(root, "Penny Ledger", seriesNFOName), `<tvshow><title>Penny Ledger</title><tag>heist</tag></tvshow>`)
	scan := &scanner{root: root, library: "house/shows", kind: libraryKindSeries,
		subgenres: givenSubgenres{list: []CatalogSubgenre{{Theme: "heists", Name: "Heists", Keywords: []string{"heist"}}}}}
	walk := &walkResult{}

	for folder := range scan.walkFolders(t.Context()) {
		appendFolder(walk, folder)
	}

	if len(walk.themes) != 1 || walk.themes[0].Theme != "heists" || walk.themes[0].Kind != "series" {
		t.Errorf("themes = %+v, want the show among the heists", walk.themes)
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

// The value a container reads from its variable, as the kubelet fills it in
// from the pod's annotations.
func givenToContainer(job *Job, container Container) string {
	for _, variable := range container.Env {
		if variable.Name == subgenresVariable && variable.ValueFrom.FieldRef.FieldPath == subgenresFieldPath {
			return job.Spec.Template.Metadata.Annotations[subgenresAnnotation]
		}
	}
	return ""
}

// Every container but the close container reads titles' folders and replaces
// their rows, so one without the list would delete the rows of every strip.
func TestEveryContainerThatScoresHasTheList(t *testing.T) {
	subgenres := []CatalogSubgenre{
		{Theme: "heists", Name: `Heists & "jobs"`, Keywords: []string{"heist film", "$(LIBRARY_NAME)"}},
		{Theme: "black-and-white", Name: "In Black and White", Picture: pictureBlackAndWhite},
		shortFilms,
	}
	job := jobOfEveryPhase(studioMovies(), subgenres)

	if got, want := len(job.Spec.Template.Spec.Containers), len(libraryPhases)+2; got != want {
		t.Fatalf("the Job has %d containers, want the scan, each of the phases, and close: %d", got, want)
	}
	for _, container := range job.Spec.Template.Spec.Containers {
		if container.Name == closeMode {
			continue
		}
		if got := readSubgenres(givenToContainer(job, container), true); got.unread != nil || !reflect.DeepEqual(got.list, subgenres) {
			t.Errorf("%s reads %+v, want %+v", container.Name, got, subgenres)
		}
	}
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

// The value comes from the environment the way the pod gives it. A container
// that can't read the list does no work and says why.
func TestAContainerThatCannotReadTheListFailsItsPhase(t *testing.T) {
	t.Run("the scan", func(t *testing.T) {
		scan, recorder, _ := scanJob(t, "testdata/movies", libraryKindMovies, "")
		scan.board = newPhaseBoard(t.TempDir())
		scan.subgenres = readSubgenres(`[{"theme":`, true)

		if err := scan.runPhase(t.Context()); err != nil {
			t.Fatal(err)
		}

		if end := scan.board.ended(scanPhase); !strings.Contains(end.failure, subgenresVariable) {
			t.Errorf("mark = %+v, want a failure that names %s", end, subgenresVariable)
		}
		if runs := runsPosted(recorder); len(runs) != 0 {
			t.Errorf("the scan posted %d runs, want no walk", len(runs))
		}
	})
	t.Run("a scan run alone", func(t *testing.T) {
		scan, _, _ := scanJob(t, "testdata/movies", libraryKindMovies, "")
		scan.subgenres = readSubgenres(`{}`, true)

		if err := scan.runPhase(t.Context()); err == nil || !strings.Contains(err.Error(), subgenresVariable) {
			t.Errorf("runPhase = %v, want an error that names %s", err, subgenresVariable)
		}
	})
	t.Run("a phase", func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work, _ := testEnricher(t, libraryKindMovies, t.TempDir(), catalog)
		work.subgenres = readSubgenres(`heists`, true)

		if err := work.runFacts(t.Context(), []string{factProbe}); err == nil || !strings.Contains(err.Error(), subgenresVariable) {
			t.Errorf("runFacts = %v, want an error that names %s", err, subgenresVariable)
		}
	})
}

func TestTheContainersReadTheListFromTheEnvironment(t *testing.T) {
	scanEnvironment(t)
	t.Setenv(libraryWorkerVariable, workerEnrich)
	subgenres := []CatalogSubgenre{{Theme: "heists", Name: "Heists", Keywords: []string{"heist"}}}
	t.Setenv(subgenresVariable, subgenresValue(subgenres))

	work, err := newEnricher(&strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}

	if got := work.folderScan().subgenres; !reflect.DeepEqual(got, subgenres) {
		t.Errorf("a phase scores with %+v, want %+v", got, subgenres)
	}
	if got := mustScanner(t, &strings.Builder{}).folderScan().subgenres; !reflect.DeepEqual(got, subgenres) {
		t.Errorf("the scan scores with %+v, want %+v", got, subgenres)
	}
}

// The operator sets the variable only for a Catalog that lists a subgenre. An
// annotation that the pod lost leaves the variable set and empty, and a walk
// that took it for no list would remove the rows of every strip.
func TestAListThatWasLostIsNotAnEmptyList(t *testing.T) {
	for _, value := range []string{"", " ", "null", "[]"} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			scanEnvironment(t)
			t.Setenv(libraryWorkerVariable, workerEnrich)
			t.Setenv(subgenresVariable, value)

			work, err := newEnricher(&strings.Builder{})
			if err != nil {
				t.Fatal(err)
			}

			if got := work.subgenres.unread; got == nil || !strings.Contains(got.Error(), subgenresVariable) {
				t.Errorf("a phase reads %v, want an error that names %s", got, subgenresVariable)
			}
			if got := mustScanner(t, &strings.Builder{}).subgenres.unread; got == nil {
				t.Error("the scan reads a list, want an error")
			}
		})
	}
}

func TestAContainerWithNoVariableHasNoSubgenres(t *testing.T) {
	scanEnvironment(t)

	if got := mustScanner(t, &strings.Builder{}).subgenres; got.unread != nil || len(got.list) != 0 {
		t.Errorf("subgenres = %+v, want none and no error", got)
	}
}
