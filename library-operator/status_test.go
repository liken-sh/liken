package main

// what these tests read: the derivation on its own, one set of facts in
// and one status out. They cover the reasons the two conditions carry
// and the rule that keeps a settled Library quiet.

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// The time every derived status is stamped with, so a test compares
// two derivations without the clock between them.
var testNow = time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)

// boundVolume is the binding a bound claim produces, the state the
// Ready condition is read against.
func boundVolume() binding {
	return binding{
		volume:  &LibraryVolume{Name: "pv-movies", Type: "nfs"},
		reason:  reasonBound,
		message: "the claim movies is bound to the PersistentVolume pv-movies",
	}
}

// scanning is the whole path working: the storage bound, the
// namespace's reporter pod up, and the reporter on the bus. Every case
// below changes one thing about it.
func scanning() libraryObservation {
	return libraryObservation{
		bound:             boundVolume(),
		choice:            standingCatalog(),
		online:            true,
		operatorNamespace: testOperatorNamespace,
	}
}

// a running reporter pod, a standing schedule, and a report on the desk
// is the whole path working, and the status carries the reporter's
// counts, times, and runs as it published them.
func TestDeriveStatusCarriesTheReport(t *testing.T) {
	walked := time.Date(2026, 8, 29, 11, 30, 0, 0, time.UTC)
	changed := time.Date(2026, 8, 29, 11, 45, 0, 0, time.UTC)
	seen := scanning()
	seen.report = &libraryReport{Titles: 412, Unidentified: 3, RemovedLastSweep: 5,
		Items: 1204, Files: 6621, LastWalk: walked, LastChange: changed,
		Runs: []libraryRun{{Worker: workerScan, Job: "movies-scan-29380000", Finished: walked}}}

	status := deriveLibraryStatus(studioMovies(), seen, testNow)

	if status.Titles != 412 || status.Unidentified != 3 {
		t.Errorf("counts = %d and %d, want 412 and 3", status.Titles, status.Unidentified)
	}
	if status.Items != 1204 || status.Files != 6621 {
		t.Errorf("catalog counts = %d items and %d files, want 1204 and 6621", status.Items, status.Files)
	}
	if status.RemovedLastSweep != 5 {
		t.Errorf("removedLastSweep = %d, want the count the sweep removed", status.RemovedLastSweep)
	}
	if !status.LastWalk.Equal(walked) || !status.LastChange.Equal(changed) {
		t.Errorf("times = %v and %v, want %v and %v",
			status.LastWalk, status.LastChange, walked, changed)
	}
	if len(status.Runs) != 1 || status.Runs[0].Job != "movies-scan-29380000" {
		t.Errorf("runs = %+v, want the run the reporter published", status.Runs)
	}
	ready := conditionOf(t, status, conditionReady)
	if ready.Status != ConditionTrue || ready.Reason != reasonReady {
		t.Errorf("Ready = %+v, want True", ready)
	}
	if ready.ObservedGeneration != 3 {
		t.Errorf("observedGeneration = %d, want the Library's generation", ready.ObservedGeneration)
	}
}

// A restarted operator writes the status before the reporter's retained
// report reaches it. The walk the status records stays, because the next
// pass reads it to decide whether a walk is due.
func TestDeriveStatusWithNoReportKeepsTheLastWalk(t *testing.T) {
	library := studioMovies()
	library.Status = walkedStatus(testNow.Add(-10 * time.Minute))

	status := deriveLibraryStatus(library, scanning(), testNow)

	if !status.LastWalk.Equal(library.Status.LastWalk) || !slices.Equal(status.Runs, library.Status.Runs) {
		t.Errorf("lastWalk = %v and runs = %+v, want %v and %+v",
			status.LastWalk, status.Runs, library.Status.LastWalk, library.Status.Runs)
	}
}

// The catalog keeps one runs row for each worker, and a walk that starts
// writes its start over the last walk's row, with no finish. So the
// report of a running walk has no lastWalk, and the status keeps the
// finish of the last walk until the new one finishes.
func TestDeriveStatusKeepsTheLastWalkWhileAWalkRuns(t *testing.T) {
	library := studioMovies()
	library.Status = walkedStatus(testNow.Add(-time.Hour))
	seen := scanning()
	seen.report = &libraryReport{Titles: 412, Walking: true,
		Runs: []libraryRun{{Worker: workerScan, Job: "movies-walk-2", Started: testNow}}}

	status := deriveLibraryStatus(library, seen, testNow)

	if !status.LastWalk.Equal(library.Status.LastWalk) {
		t.Errorf("lastWalk = %v, want the last finished walk at %v", status.LastWalk, library.Status.LastWalk)
	}
}

// the address is reported on the condition the schedule is written on:
// the storage is bound, and the namespace holds one Catalog. It does
// not wait on the reporter pod, so a roll of that pod leaves it in
// place.
func TestDeriveStatusReportsTheWebhookAddress(t *testing.T) {
	unbound := scanning()
	unbound.bound = binding{reason: reasonClaimUnbound}
	noCatalog := scanning()
	noCatalog.choice = singleCatalog(nil)
	rolling := scanning()
	rolling.choice = catalogChoice{catalog: testNamespaceCatalog()}

	cases := []struct {
		name    string
		seen    libraryObservation
		webhook string
	}{
		{name: "a library that is scanned", seen: scanning(),
			webhook: "http://library-operator.liken-system.svc/webhook/house/movies"},
		{name: "a reporter pod this pass replaced", seen: rolling,
			webhook: "http://library-operator.liken-system.svc/webhook/house/movies"},
		{name: "storage that is not bound", seen: unbound},
		{name: "a namespace with no Catalog", seen: noCatalog},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			status := deriveLibraryStatus(studioMovies(), one.seen, testNow)

			if status.Webhook != one.webhook {
				t.Errorf("webhook = %q, want %q", status.Webhook, one.webhook)
			}
		})
	}
}

// each reason names the step that has not happened, so a person reads
// the condition and knows where to look.
func TestReadyConditionNamesTheStepThatIsMissing(t *testing.T) {
	unbound := scanning()
	unbound.bound = binding{reason: reasonClaimUnbound}

	noCatalog := scanning()
	noCatalog.choice = singleCatalog(nil)

	twoCatalogs := scanning()
	twoCatalogs.choice = singleCatalog([]*NamespaceCatalog{
		{Metadata: ObjectMeta{Name: "one"}}, {Metadata: ObjectMeta{Name: "two"}},
	})

	noPod := scanning()
	noPod.choice = catalogChoice{catalog: testNamespaceCatalog()}

	failedPod := scanning()
	failed := readyReporter(testNamespaceCatalog())
	failed.Status.Phase = podFailed
	failed.Status.Reason = "Evicted"
	failedPod.choice = catalogChoice{catalog: testNamespaceCatalog(), pod: failed}

	succeededPod := scanning()
	succeeded := readyReporter(testNamespaceCatalog())
	succeeded.Status.Phase = podSucceeded
	succeeded.Status.Reason = "Terminated"
	succeededPod.choice = catalogChoice{catalog: testNamespaceCatalog(), pod: succeeded}

	startingPod := scanning()
	starting := readyReporter(testNamespaceCatalog())
	starting.Status.ContainerStatuses[0].Ready = false
	startingPod.choice = catalogChoice{catalog: testNamespaceCatalog(), pod: starting}

	_, unparsed := parseScanSchedule("every hour")

	offline := scanning()
	offline.online = false

	cases := []struct {
		name     string
		seen     libraryObservation
		schedule string
		reason   string
		message  string
	}{
		{
			name: "no volume", seen: unbound,
			reason: reasonNotBound, message: "the library's storage is not bound",
		},
		{
			name: "no Catalog in the namespace", seen: noCatalog,
			reason: reasonNoCatalog, message: "the namespace has no Catalog",
		},
		{
			name: "more than one Catalog in the namespace", seen: twoCatalogs,
			reason: reasonManyCatalogs,
			message: "the namespace has 2 Catalogs (one, two); " +
				"the operator stands none until one remains",
		},
		{
			name: "no reporter pod", seen: noPod,
			reason: reasonCatalogPending, message: "there is no reporter pod yet",
		},
		{
			name: "a reporter pod the kubelet gave up on", seen: failedPod,
			reason: reasonCatalogPending, message: "the kubelet ended the reporter pod: Evicted",
		},
		{
			name: "a reporter pod the kubelet ended as Succeeded", seen: succeededPod,
			reason: reasonCatalogPending, message: "the kubelet ended the reporter pod: Terminated",
		},
		{
			name: "a reporter pod whose containers are not ready", seen: startingPod,
			reason:  reasonCatalogPending,
			message: "the reporter pod runs and not every container is ready",
		},
		{
			name: "a schedule that does not parse", seen: scanning(), schedule: "every hour",
			reason: reasonScheduleInvalid, message: unparsed.Error(),
		},
		{
			name: "a reporter that left the bus", seen: offline,
			reason: reasonOffline, message: "the namespace's reporter is not on the bus",
		},
		{
			name: "a library the reporter has not reported", seen: scanning(),
			reason: reasonNoReport, message: "the reporter has not reported this library yet",
		},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Scan.Schedule = one.schedule
			status := deriveLibraryStatus(library, one.seen, testNow)

			ready := conditionOf(t, status, conditionReady)
			if ready.Status != ConditionFalse {
				t.Errorf("Ready = %+v, want False", ready)
			}
			if ready.Reason != one.reason {
				t.Errorf("reason = %q, want %q", ready.Reason, one.reason)
			}
			if ready.Message != one.message {
				t.Errorf("message = %q, want %q", ready.Message, one.message)
			}
		})
	}
}

// the phase takes the first of the four values that holds, read from
// the Ready condition the same derivation built.
func TestThePhaseSaysWhatTheLibraryIsDoing(t *testing.T) {
	walking := &libraryReport{Titles: 412, Walking: true,
		Runs: []libraryRun{{Worker: workerScan, Job: "movies-scan-7", Started: testNow}}}
	walkJobs := []Job{runningJob("movies-scan-7", "house", workerLabels("movies", jobModeWalk))}
	between := &libraryReport{Titles: 412}

	cases := []struct {
		name   string
		change func(seen *libraryObservation)
		phase  string
	}{
		{
			name: "a reporter pod that has not started",
			change: func(seen *libraryObservation) {
				seen.choice = catalogChoice{catalog: testNamespaceCatalog()}
				seen.report = between
			},
			phase: phasePending,
		},
		{
			name:   "a library the reporter has not reported",
			change: func(seen *libraryObservation) {},
			phase:  phasePending,
		},
		{
			name: "a reporter that left the bus",
			change: func(seen *libraryObservation) {
				seen.report = between
				seen.online = false
			},
			phase: phaseOffline,
		},
		{
			name: "a walk in flight",
			change: func(seen *libraryObservation) {
				seen.report, seen.jobs = walking, walkJobs
			},
			phase: phaseScanning,
		},
		{
			name:   "a walk whose Job is gone",
			change: func(seen *libraryObservation) { seen.report = walking },
			phase:  phaseIdle,
		},
		{
			name:   "between walks",
			change: func(seen *libraryObservation) { seen.report = between },
			phase:  phaseIdle,
		},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			seen := scanning()
			one.change(&seen)

			status := deriveLibraryStatus(studioMovies(), seen, testNow)

			if status.Phase != one.phase {
				t.Errorf("phase = %q, want %q", status.Phase, one.phase)
			}
		})
	}
}

// a reporter pod that reports no container at all is still starting, so
// it is not ready.
func TestReadyConditionRefusesAPodTheKubeletHasNotSpokenFor(t *testing.T) {
	seen := scanning()
	seen.choice = catalogChoice{
		catalog: testNamespaceCatalog(),
		pod: &Pod{
			Metadata: ObjectMeta{Name: "house-catalog"},
			Status:   PodStatus{Phase: podRunning},
		},
	}

	condition := readyCondition(seen, defaultScanSchedule, 1)

	if condition.Status != ConditionFalse || condition.Reason != reasonCatalogPending {
		t.Errorf("Ready = %+v, want False with CatalogPending", condition)
	}
}

// A failure the kubelet describes in its own words is reported in
// those words, because they are the part a person acts on.
func TestPodFailureMessagePrefersTheKubeletsWords(t *testing.T) {
	cases := []struct {
		name   string
		status PodStatus
		want   string
	}{
		{
			name:   "a message",
			status: PodStatus{Message: "the node is out of memory"},
			want:   "the kubelet ended the reporter pod: the node is out of memory",
		},
		{
			name:   "a reason alone",
			status: PodStatus{Reason: "Evicted"},
			want:   "the kubelet ended the reporter pod: Evicted",
		},
		{
			name:   "a message that ends a sentence",
			status: PodStatus{Message: "The node was low on resource: memory."},
			want:   "the kubelet ended the reporter pod: The node was low on resource: memory",
		},
		{name: "neither", status: PodStatus{}, want: "the kubelet ended the reporter pod"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			if got := podFailureMessage(&Pod{Status: one.status}, "reporter"); got != one.want {
				t.Errorf("message = %q, want %q", got, one.want)
			}
		})
	}
}

// the ordinary hold on a pending pod is the volume, so the kubelet's
// own sentence is preferred over this operator's.
func TestPodPendingMessagePrefersTheKubeletsWords(t *testing.T) {
	pending := &Pod{Status: PodStatus{Phase: podPending, Message: "no node can mount the volume"}}

	if got := podPendingMessage(pending, "reporter"); got != "no node can mount the volume" {
		t.Errorf("message = %q, want the kubelet's own words", got)
	}
	if got := podPendingMessage(&Pod{Status: PodStatus{Phase: podPending}}, "reporter"); got != "the reporter pod has not started" {
		t.Errorf("message = %q, want the bare fact", got)
	}
}

// A condition's lastTransitionTime moves only when the verdict flips,
// which is what lets a reader ask how long a library has been Ready.
func TestDeriveStatusKeepsTheTimeOfTheLastFlip(t *testing.T) {
	library := studioMovies()
	seen := scanning()
	seen.report = &libraryReport{Titles: 12}
	library.Status = deriveLibraryStatus(library, seen, testNow)

	later := deriveLibraryStatus(library, seen, testNow.Add(time.Hour))

	if got := conditionOf(t, later, conditionReady).LastTransitionTime; !got.Equal(testNow) {
		t.Errorf("lastTransitionTime = %v, want the time of the flip %v", got, testNow)
	}
}

// The derivation reads the Library and writes nothing through it, so
// the comparison that decides whether to write reads the status the
// Library still carries.
func TestDeriveStatusLeavesTheLibraryAlone(t *testing.T) {
	library := studioMovies()
	seen := scanning()
	seen.report = &libraryReport{Titles: 12}
	library.Status = deriveLibraryStatus(library, seen, testNow)
	before := conditionOf(t, library.Status, conditionReady)

	unbound := scanning()
	unbound.bound = binding{reason: reasonClaimNotFound}
	deriveLibraryStatus(library, unbound, testNow)

	if got := conditionOf(t, library.Status, conditionReady); got != before {
		t.Errorf("the Library's own condition changed to %+v", got)
	}
}

// A status that says what the Library already says is not written at
// all, and a status that differs is.
func TestWriteLibraryStatusWritesOnlyAChange(t *testing.T) {
	cluster := newFakeCluster()
	library := boundHouse(cluster)
	client := testOperator(t, cluster).client
	seen := scanning()
	seen.report = &libraryReport{Titles: 12}
	settled := deriveLibraryStatus(library, seen, testNow)

	if err := writeLibraryStatus(t.Context(), nil, client, nil, library, func(*Library) LibraryStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if err := writeLibraryStatus(t.Context(), nil, client, nil, library, func(*Library) LibraryStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "libraries"); got != 1 {
		t.Fatalf("status writes = %d, want one", got)
	}

	settled.Titles = 13
	if err := writeLibraryStatus(t.Context(), nil, client, nil, library, func(*Library) LibraryStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "libraries"); got != 2 {
		t.Errorf("status writes = %d, want two", got)
	}
}

// A write from a copy that another writer changed since is refused with a
// 409. The write reads the Library again, derives the status from the
// fresh copy, and writes once more. A write the API server refuses for any
// other reason is a failure the pass reports.
func TestWriteLibraryStatusSettlesAConflictAndReportsAFailure(t *testing.T) {
	cases := []struct {
		name     string
		broken   int
		wantErr  bool
		wantPuts int
	}{
		{name: "a conflict writes again from the fresh copy", wantPuts: 2},
		{name: "any other refusal is a failure", broken: http.StatusInternalServerError, wantErr: true, wantPuts: 1},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			boundHouse(cluster).Metadata.ResourceVersion = "7"
			if one.broken != 0 {
				cluster.broken["/apis/"+libraryAPIVersion+"/namespaces/house/libraries/movies/status"] = one.broken
			}
			client := testOperator(t, cluster).client
			older := *cluster.heldLibrary("movies")
			older.Metadata.ResourceVersion = "6"

			err := writeLibraryStatus(t.Context(), nil, client, nil, &older,
				func(held *Library) LibraryStatus { return deriveLibraryStatus(held, scanning(), testNow) })

			if (err != nil) != one.wantErr {
				t.Fatalf("err = %v, want an error: %v", err, one.wantErr)
			}
			if got := cluster.countRequests(http.MethodPut, "libraries"); got != one.wantPuts {
				t.Errorf("status writes = %d, want %d", got, one.wantPuts)
			}
		})
	}
}

// A scan that failed leaves the tables as they were, and the phase says so
// until the next scan succeeds.
func TestDeriveStatusReadsFailedWhileTheScanRunCarriesAFailure(t *testing.T) {
	seen := scanning()
	seen.report = &libraryReport{Runs: []libraryRun{{
		Worker: workerScan, Job: "franchises-scan-2", Finished: testNow,
		Failure: "could not read the checkout",
	}}}

	status := deriveLibraryStatus(studioMovies(), seen, testNow)

	if status.Phase != phaseFailed {
		t.Errorf("phase = %q, want %q", status.Phase, phaseFailed)
	}
}

// The providers these two tests resolve against: one that answered its check,
// and one that refused the key.
func checkedSources() providerSet {
	return providerSet{
		libraryKey("house", "tmdb"):   checkedProvider("tmdb", []string{factIdentity}, reasonReachable),
		libraryKey("house", "second"): checkedProvider("second", []string{factIdentity}, reasonRefused),
	}
}

// The status names every source the spec names, in spec order, and the
// summary counts the ready ones against them.
func TestDeriveStatusReportsWhatEachSourceResolvedTo(t *testing.T) {
	cases := []struct {
		name    string
		sources []string
		summary string
		want    []librarySource
	}{
		{name: "a library that names no source"},
		{name: "one ready source of the three named",
			sources: []string{"tmdb", "second", "tvdb"}, summary: "1/3",
			want: []librarySource{
				{Name: "tmdb", Block: providerBlockTMDb, Ready: true, Reason: reasonReachable},
				{Name: "second", Block: providerBlockTMDb, Reason: reasonRefused},
				{Name: "tvdb", Reason: reasonMissing},
			}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Sources = one.sources
			seen := scanning()
			seen.resolved = resolveSources(library, checkedSources())

			status := deriveLibraryStatus(library, seen, testNow)

			if !slices.Equal(status.Sources, one.want) {
				t.Errorf("sources = %+v, want %+v", status.Sources, one.want)
			}
			if status.SourcesSummary != one.summary {
				t.Errorf("sourcesSummary = %q, want %q", status.SourcesSummary, one.summary)
			}
		})
	}
}

// The resolved sources take part in the comparison that decides whether the
// status is written, so a pass that resolves the same sources writes nothing,
// and a pass that resolves a changed one writes.
func TestWriteLibraryStatusWritesOnlyASourceThatChanged(t *testing.T) {
	cluster := newFakeCluster()
	library := boundHouse(cluster)
	library.Spec.Sources = []string{"tmdb"}
	client := testOperator(t, cluster).client
	seen := scanning()
	seen.resolved = resolveSources(library, checkedSources())

	if err := writeLibraryStatus(t.Context(), nil, client, nil, library,
		func(held *Library) LibraryStatus { return deriveLibraryStatus(held, seen, testNow) }); err != nil {
		t.Fatal(err)
	}
	if err := writeLibraryStatus(t.Context(), nil, client, nil, library,
		func(held *Library) LibraryStatus { return deriveLibraryStatus(held, seen, testNow) }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "libraries"); got != 1 {
		t.Fatalf("status writes = %d, want one", got)
	}

	refused := scanning()
	refused.resolved = resolveSources(library, providerSet{
		libraryKey("house", "tmdb"): checkedProvider("tmdb", []string{factIdentity}, reasonRefused)})
	if err := writeLibraryStatus(t.Context(), nil, client, nil, library,
		func(held *Library) LibraryStatus { return deriveLibraryStatus(held, refused, testNow) }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "libraries"); got != 2 {
		t.Errorf("status writes = %d, want two", got)
	}
}

// A Library that named a source once and names none now has no list to report.
func TestALibraryThatLostItsSourcesLosesTheCondition(t *testing.T) {
	library := studioMovies()
	library.Status.Conditions = []Condition{{Type: conditionSources, Status: "False", Reason: "FactNotServed"}}

	status := deriveLibraryStatus(library, scanning(), testNow)

	if slices.ContainsFunc(status.Conditions, func(c Condition) bool { return c.Type == conditionSources }) {
		t.Errorf("conditions = %+v, want no Sources condition", status.Conditions)
	}
}

// The status reports the request of the pod of the newest Job, so a person
// who changes spec.containers reads the number the scheduler will place the
// next pod by.
func TestTheStatusReportsTheNewestJobsRequests(t *testing.T) {
	library := studioMovies()
	older := testEnrichJob(library, "")
	older.Metadata.CreationTimestamp = testNow.Add(-time.Hour)
	newer := testEnrichJob(library, "")
	newer.Metadata.CreationTimestamp = testNow

	// The walk pod of a Library with no source: the scan, the probe, the
	// arrival, the color, the dialogue, and the close.
	requests := podRequestsOf([]Job{*newer, *older})
	if requests == nil {
		t.Fatal("the status reports no request with two Jobs")
	}
	if requests.CPU != "60m" || requests.Memory != "336Mi" {
		t.Errorf("the pod asks for %s and %s, want 60m and 336Mi", requests.CPU, requests.Memory)
	}
	if podRequestsOf(nil) != nil {
		t.Error("a Library with no Job reports a request")
	}
}
