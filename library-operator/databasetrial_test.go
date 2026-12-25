package main

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const testTrialDatabase = "films-trial"

// A house with a Library whose walks post webhooks, a Catalog, and a Player.
// The Catalog has a trial when database is not empty.
func houseOfTrial(t *testing.T, database string) (*fakeCluster, *operator) {
	t.Helper()
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, brokerState{found: true, address: testBusAddress})
	cluster.libraries["movies"].Spec.Webhooks = webhookMovies().Spec.Webhooks[:1]
	setTrial(cluster, database)
	return cluster, operator
}

func setTrial(cluster *fakeCluster, database string) {
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	cluster.catalogs["house"].Metadata.Annotations = nil
	if database != "" {
		cluster.catalogs["house"].Metadata.Annotations = map[string]string{databaseTrialAnnotation: database}
	}
}

// reported gives the operator a report, on the topics that begin with base.
func reported(t *testing.T, operator *operator, base string, runs ...libraryRun) {
	t.Helper()
	reportedGaps(t, operator, base, nil, runs...)
}

func reportedGaps(t *testing.T, operator *operator, base string, gaps map[string]int, runs ...libraryRun) {
	t.Helper()
	payload, err := json.Marshal(libraryReport{Items: 3, Gaps: gaps, Runs: runs})
	if err != nil {
		t.Fatal(err)
	}
	operator.handleBusMessage(libraryStatusTopic(base, "house", "movies"), payload)
}

func trialBase(database string) string { return defaultTopicBase + "-database-trial/" + database }

// builtObjects is each pod and each Job of the cluster as JSON.
func builtObjects(t *testing.T, cluster *fakeCluster) map[string]string {
	t.Helper()
	built := map[string]string{}
	add := func(name string, object any) {
		text, err := json.MarshalIndent(object, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		built[name] = string(text)
	}
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	for name, pod := range cluster.pods {
		// The API server writes this field. The trial replaces a screen, so its
		// time differs.
		built := *pod
		built.Metadata.CreationTimestamp = time.Time{}
		add("pod "+name, built)
	}
	for name, job := range cluster.jobs {
		add("job "+name, job)
	}
	return built
}

// passes runs passes until the pods of the last change are built: one pass
// deletes a pod, and the next one makes it.
func passes(operator *operator) {
	for range 3 {
		operator.pass()
		synctest.Wait()
	}
}

func deleteJobs(cluster *fakeCluster) {
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	clear(cluster.jobs)
}

func TestATrialMovesTheJobsAndTheScreens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := houseOfTrial(t, testTrialDatabase)
		operator.pass()
		reported(t, operator, trialBase(testTrialDatabase))
		passes(operator)

		jobs := cluster.heldJobs()
		screen := cluster.heldPod("den-media-browser")
		if len(jobs) != 1 || screen == nil {
			t.Fatalf("the operator built %d Jobs and the screen %v, want one of each", len(jobs), screen)
		}
		specs := map[string]PodSpec{"the walk": jobs[0].Spec.Template.Spec, "the screen": screen.Spec,
			"the reporter": cluster.heldPod("house-catalog-trial").Spec}
		for name, spec := range specs {
			volume := slices.IndexFunc(spec.Volumes, func(volume Volume) bool { return volume.CSI != nil })
			if volume < 0 || spec.Volumes[volume].CSI.VolumeAttributes["database"] != testTrialDatabase {
				t.Errorf("%s has the volumes %+v, want the one of the Database", name, spec.Volumes)
			}
			if slices.ContainsFunc(spec.InitContainers, func(each Container) bool { return each.Name == catalogContainer }) {
				t.Errorf("%s runs an agent of the Corrosion catalog", name)
			}
		}
		// A Job writes, and nothing else does.
		for name, readOnly := range map[string]bool{"the walk": false, "the screen": true, "the reporter": true} {
			for _, mount := range specs[name].Containers[0].VolumeMounts {
				if mount.Name == databaseVolumeName && mount.ReadOnly != readOnly {
					t.Errorf("%s mounts the Database with readOnly %v, want %v", name, mount.ReadOnly, readOnly)
				}
			}
		}
		for _, container := range jobs[0].Spec.Template.Spec.Containers {
			env := envOf(container)
			if env[catalogDatabaseVariable] != databaseMountPath || env[catalogAPIVariable] != "" ||
				env[walkMarksVariable] != path.Join(phasesMountPath, walkMarksFile) ||
				env[handoffTimeoutVariable] != "" && env[handoffTimeoutVariable] != "30m0s" {
				t.Errorf("%s of the walk has the environment %v, want the Database and the marks", container.Name, env)
			}
		}
		totals := envOf(screen.Spec.Containers[0])[libraryCatalogTotalsTopicVariable]
		if want := catalogTotalsTopic(trialBase(testTrialDatabase), "house"); totals != want {
			t.Errorf("the browser reads the totals on %q, want %q", totals, want)
		}
		args := strings.Join(screen.Spec.Containers[0].Args, " ")
		for _, want := range []string{
			"--catalog /var/lib/library-catalog/database.sqlite --catalog-socket /var/lib/library-catalog/notify.sock --progress ",
			"--dialogue-index /var/lib/corrosion/dialogue-database.db",
		} {
			if !strings.Contains(args, want) {
				t.Errorf("the browser runs with %s, want %s", args, want)
			}
		}
		if cluster.heldPod("house-catalog-0") == nil {
			t.Error("the trial stopped the Corrosion catalog")
		}
	})
}

func TestATrialNeedsAReportBeforeItsFirstJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := houseOfTrial(t, testTrialDatabase)
		// The Corrosion catalog has a report, and it says nothing of the
		// Database.
		reported(t, operator, defaultTopicBase, walkedRuns(time.Now().Add(-48*time.Hour))...)

		passes(operator)

		if jobs := cluster.heldJobs(); len(jobs) != 0 {
			t.Errorf("the operator made %d Jobs, want none before the Database has a report", len(jobs))
		}
	})
}

// The scan notes the videos before the walk only with a target, and the close
// container posts a webhook for each video that the note lacks. A target from
// the Corrosion catalog would make the first walk of an empty Database post
// every video.
func TestTheFirstWalkOfATrialPostsNoWebhook(t *testing.T) {
	hourAgo := func() time.Time { return time.Now().Add(-48 * time.Hour) }
	failed := func(at time.Time) []libraryRun {
		runs := walkedRuns(at)
		runs[0].Failure = "the volume does not answer"
		return runs
	}
	cases := []struct {
		name string
		runs func() []libraryRun
		want string
	}{
		{"an empty Database", func() []libraryRun { return nil }, ""},
		{"a Database whose walk failed", func() []libraryRun { return failed(hourAgo()) }, ""},
		{"a Database whose walk was not handed off", func() []libraryRun { return walkedRuns(hourAgo())[:1] }, ""},
		{"a Database that was walked", func() []libraryRun { return walkedRuns(hourAgo()) }, trialSyncActor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster, operator := houseOfTrial(t, testTrialDatabase)
				old := walkedRuns(hourAgo())
				old[1].Actor, old[1].Version = sqliteAgentActor, 77
				reported(t, operator, defaultTopicBase, old...)
				operator.pass()
				reported(t, operator, trialBase(testTrialDatabase), c.runs()...)
				passes(operator)

				jobs := cluster.heldJobs()
				if len(jobs) != 1 {
					t.Fatalf("the operator made %d Jobs, want the walk", len(jobs))
				}
				env := envOf(*jobContainer(&jobs[0], scanPhase))
				if env[libraryNoteVideosVariable] == "" || env[syncActorVariable] != c.want {
					t.Errorf("the walk has the target %q, want %q", env[syncActorVariable], c.want)
				}
			})
		})
	}
}

func TestATrialFillsGapsOnlyAfterAWalkThatSucceeded(t *testing.T) {
	cases := []struct {
		name    string
		failure string
		want    int
	}{{"a walk that succeeded", "", 1}, {"a walk that failed", "the volume does not answer", 0}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The clock of a bubble starts at a full hour, when a walk is due.
				time.Sleep(10 * time.Minute)
				cluster, operator := houseOfTrial(t, testTrialDatabase)
				operator.pass()
				runs := walkedRuns(time.Now())
				runs[0].Failure = c.failure
				reportedGaps(t, operator, trialBase(testTrialDatabase), map[string]int{factProbe: 2}, runs...)

				passes(operator)

				if jobs := cluster.heldJobs(); len(jobs) != c.want {
					t.Errorf("the operator made %d Jobs for the gaps, want %d", len(jobs), c.want)
				}
			})
		})
	}
}

// Going back is the removal of the annotation. The pods and the Jobs are then
// those of a Catalog that never had one, byte for byte.
func TestTheEndOfATrialGivesTheSamePodsAndJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The clock of a bubble starts at a full hour, when a walk is due.
		time.Sleep(10 * time.Minute)
		never, plain := houseOfTrial(t, "")
		tried, operator := houseOfTrial(t, "")
		both := func() { passes(plain); passes(operator) }
		walked := walkedRuns(time.Now())
		reported(t, plain, defaultTopicBase, walked...)
		reported(t, operator, defaultTopicBase, walked...)
		both()
		setTrial(tried, testTrialDatabase)
		both()
		reported(t, operator, trialBase(testTrialDatabase))
		both()
		if tried.heldPod("house-catalog-trial") == nil || len(tried.heldJobs()) != 1 {
			t.Fatal("there was no trial to end")
		}
		deleteJobs(tried)

		setTrial(tried, "")
		both()
		// The next walk of the schedule is on the Corrosion catalog again.
		time.Sleep(time.Hour)
		both()

		want, got := builtObjects(t, never), builtObjects(t, tried)
		if len(never.heldJobs()) != 1 || len(got) != len(want) {
			t.Errorf("the cluster has %d pods and Jobs after the trial, want %d and a walk", len(got), len(want))
		}
		for name, object := range want {
			if got[name] != object {
				t.Errorf("%s after the trial is\n%s\nwant\n%s", name, got[name], object)
			}
		}
	})
}

func TestWhichJobsATrialReads(t *testing.T) {
	onDatabase := map[string]string{catalogDatabaseAnnotation: testTrialDatabase}
	jobs := []Job{
		finishedJob("walk", "house", workerLabels("movies", workerScan), nil),
		finishedJob("trial-walk", "house", workerLabels("movies", workerScan), onDatabase),
		runningJob("running", "house", workerLabels("movies", workerScan)),
		finishedJob("worker", "house", map[string]string{workerLabelKey: titlesFitMode}, nil),
	}
	names := func(jobs []Job) string {
		var held []string
		for _, job := range jobs {
			held = append(held, job.Metadata.Name)
		}
		return strings.Join(held, " ")
	}

	var none *trialDesk
	if got := names(none.jobsOn(jobs)); got != "walk running worker" {
		t.Errorf("a Catalog without a trial reads %q", got)
	}
	if got := names((&trialDesk{database: testTrialDatabase}).jobsOn(jobs)); got != "trial-walk running worker" {
		t.Errorf("a trial reads %q", got)
	}
}

// A pod of the trial runs no Corrosion agent, so no agent looks for one there.
func TestTheCorrosionAgentsDoNotKnowThePodsOfATrial(t *testing.T) {
	agent := scannerPodAt("movies-walk-1", "house", "10.42.1.7", "node-1")
	moved := scannerPodAt("movies-walk-2", "house", "10.42.1.8", "node-1")
	moved.Metadata.Annotations = map[string]string{catalogDatabaseAnnotation: testTrialDatabase}

	left := catalogAgents([]Pod{agent, moved})

	if len(left) != 1 || left[0].Metadata.Name != agent.Metadata.Name {
		t.Errorf("the agents are %+v, want the first pod alone", left)
	}
}

func TestTheOperatorFoldsTheMessagesOfATrial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, operator := houseOfTrial(t, testTrialDatabase)
		operator.pass()
		base := trialBase(testTrialDatabase)

		reported(t, operator, base, walkedRuns(time.Now())...)
		operator.handleBusMessage(catalogAvailabilityTopic(base, "house"), []byte(availabilityOnline))
		// The broker still has what the reporter of another trial said.
		reported(t, operator, trialBase("another"))
		operator.handleBusMessage(libraryStatusTopic(base, "house", "series"), nil)

		if report := operator.reportOf("house", "movies"); report == nil || len(report.Runs) != 2 {
			t.Errorf("the report is %+v, want the one of the Database", report)
		}
		if !operator.reporterOnline("house") || operator.reporters.onlineFor("house") {
			t.Error("the reporter of the trial is not online, or stands for the one of Corrosion")
		}
		if operator.reports.latestFor("house", "movies") != nil {
			t.Error("a report of the trial reached the desk of the Corrosion catalog")
		}
	})
}
