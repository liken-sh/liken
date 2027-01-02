package main

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"
)

// spec.retry: the misses of one fact before a time stop counting, and the
// titles that fact found stay closed.

// A retry gives a fact work while its oldest miss is older than the retry and
// the retry time has come, and a phase with that work runs in a Job that
// fills gaps even with no gap counted.
func TestARetryGivesAPhaseWork(t *testing.T) {
	oldest := testNow.Add(-24 * time.Hour)
	cases := []struct {
		name  string
		retry map[string]time.Time
		want  bool
	}{
		{name: "no retry"},
		{name: "a retry after the oldest miss", retry: map[string]time.Time{factIdentity: oldest.Add(time.Hour)}, want: true},
		{name: "a retry before the oldest miss", retry: map[string]time.Time{factIdentity: oldest.Add(-time.Hour)}},
		{name: "a retry still to come", retry: map[string]time.Time{factIdentity: time.Now().Add(time.Hour)}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Retry = one.retry
			report := &libraryReport{
				OldestAttempts: map[string]time.Time{factIdentity: oldest.Add(-48 * time.Hour)},
				OldestMisses:   map[string]time.Time{factIdentity: oldest},
			}

			if got := phaseGapOpen(library, report, providerSet{}, []string{factIdentity}, time.Now()); got != one.want {
				t.Errorf("phaseGapOpen = %v, want %v", got, one.want)
			}
		})
	}
}

// A retry of a fact is the cause of the Job that fills its gap, and the line
// names the field and the fact.
func TestARetryOfAFactIsTheCauseOfItsJob(t *testing.T) {
	cluster := newFakeCluster()
	library, providers := libraryWithProvider()
	cluster.libraries["movies"] = library
	library.Spec.Scan.Schedule = "0 0 * * *"
	library.Spec.Retry = map[string]time.Time{factIdentity: testNow.Add(-time.Minute)}
	report := &libraryReport{Runs: walkedRuns(testNow.Add(-2 * time.Minute)),
		OldestMisses: map[string]time.Time{factIdentity: testNow.Add(-24 * time.Hour)}}
	operator, logged := loggingOperator(t, cluster)

	if err := operator.runLibrary(t.Context(), library, nil, report, nil, providers, testNow); err != nil {
		t.Fatal(err)
	}

	wantOneLine(t, logged, "a job that fills gaps", "because spec.retry asked again for identity")
}

// The containers and the reporter read spec.retry from the same value as
// spec.refresh, and the walk travels in neither.
func TestTheTimesValueCarriesTheRetryTimes(t *testing.T) {
	library := studioMovies()
	library.Spec.Refresh = map[string]time.Time{factCredits: testNow, refreshWalk: testNow}
	library.Spec.Retry = map[string]time.Time{factTrickplay: testNow}

	got := sentReopenTimes(t, refreshValue(library))

	if !got.Refresh[factCredits].Equal(testNow) || !got.Retry[factTrickplay].Equal(testNow) {
		t.Errorf("the value read back as %+v, want the refresh and the retry", got)
	}
	if _, held := got.Refresh[refreshWalk]; held {
		t.Errorf("the value read back as %+v, want no walk", got)
	}
}

// The API server's JSON for spec.retry lands in the field the operator reads.
func TestTheOperatorReadsARetryTheSchemaAdmits(t *testing.T) {
	spec := LibrarySpec{}
	if err := json.Unmarshal([]byte(`{"retry":{"trickplay":"2026-10-29T12:00:00Z"}}`), &spec); err != nil {
		t.Fatal(err)
	}

	want := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	if at := spec.Retry[factTrickplay]; !at.Equal(want) {
		t.Errorf("retry[%s] = %v, want %v", factTrickplay, at, want)
	}
}

// The operator publishes the refresh and retry times of each fact a Library
// names, retained, so a reporter that starts later reads them. The walk is
// not a gap, so it does not travel.
func TestAPassPublishesTheRefreshTimesOfALibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		library := boundHouse(cluster)
		library.Spec.Refresh = map[string]time.Time{factCredits: testNow, refreshWalk: testNow}
		library.Spec.Retry = map[string]time.Time{factTrickplay: testNow}
		operator, broker := operatorOnTheBus(t, cluster)

		operator.pass()

		message := waitForTopic(t, broker, libraryRefreshTopic(defaultTopicBase, "house", "movies"))
		if !message.retained {
			t.Error("the refresh times were not retained")
		}
		sent := sentReopenTimes(t, string(message.payload))
		if !sent.Refresh[factCredits].Equal(testNow) || !sent.Retry[factTrickplay].Equal(testNow) {
			t.Errorf("times = %+v, want the credits refresh and the trickplay retry", sent)
		}
		if _, held := sent.Refresh[refreshWalk]; held {
			t.Errorf("refresh = %v, want no walk", sent)
		}
	})
}
