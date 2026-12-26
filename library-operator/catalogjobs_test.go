package main

// What these tests prove: the Jobs of a Library mount its Database, and what a
// Job waits for that the reporter says of the Database.

import (
	"encoding/json"
	"path"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// webhookHouse is a house with a Library whose walks post webhooks, a Catalog,
// and a Player.
func webhookHouse(t *testing.T) (*fakeCluster, *operator) {
	t.Helper()
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, brokerState{found: true, address: testBusAddress})
	cluster.libraries["movies"].Spec.Webhooks = webhookMovies().Spec.Webhooks[:1]
	return cluster, operator
}

// reported gives the operator a report of a Database.
func reported(t *testing.T, operator *operator, database string, gaps map[string]int, runs ...libraryRun) {
	t.Helper()
	payload, err := json.Marshal(libraryReport{Database: database, Items: 3, Gaps: gaps, Runs: runs})
	if err != nil {
		t.Fatal(err)
	}
	operator.handleBusMessage(libraryStatusTopic(defaultTopicBase, "house", "movies"), payload)
}

// passes runs passes until the pods of the last change are built: one pass
// deletes a pod, and the next one makes it.
func passes(operator *operator) {
	for range 3 {
		operator.pass()
		synctest.Wait()
	}
}

func TestEachContainerOfAWalkOpensTheDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := webhookHouse(t)

		passes(operator)

		jobs := cluster.heldJobs()
		if len(jobs) != 1 {
			t.Fatalf("the operator built %d Jobs, want the walk", len(jobs))
		}
		template := jobs[0].Spec.Template
		if jobs[0].Metadata.Annotations[catalogDatabaseAnnotation] != "house-catalog" {
			t.Errorf("annotations = %v, want the Database of the Job", jobs[0].Metadata.Annotations)
		}
		if volume := podVolume(t, &Pod{Spec: template.Spec}, databaseVolumeName).CSI; volume == nil || volume.VolumeAttributes["database"] != "house-catalog" {
			t.Errorf("the volume of the catalog = %+v, want the Database", volume)
		}
		for _, container := range template.Spec.Containers {
			env := containerEnvironment(container)
			if env[catalogDatabaseVariable] != databaseMountPath || env[walkMarksVariable] != path.Join(phasesMountPath, walkMarksFile) {
				t.Errorf("%s of the walk has the environment %v, want the Database and the marks", container.Name, env)
			}
			for _, mount := range container.VolumeMounts {
				if mount.Name == databaseVolumeName && mount.ReadOnly {
					t.Errorf("%s mounts the Database read-only, and it writes rows", container.Name)
				}
			}
		}
	})
}

// A report of an earlier release names no Database. It is retained on the
// broker, and it says nothing of the rows that this one has.
func TestTheOperatorIgnoresAReportOfAnotherStore(t *testing.T) {
	for name, database := range map[string]string{"a report that names no Database": "", "a report of another Database": "another"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, operator := webhookHouse(t)
				operator.pass()
				reported(t, operator, "house-catalog", nil, walkedRuns(time.Now())...)

				reported(t, operator, database, nil)

				if report := operator.reportOf("house", "movies"); database != "" && report != nil ||
					database == "" && (report == nil || len(report.Runs) != 2) {
					t.Errorf("the report is %+v", report)
				}
			})
		})
	}
}

// The scan notes the videos before the walk only in a Database that was walked,
// and the close container posts a webhook for each video that the note lacks.
// The first walk of an empty Database would post every video otherwise.
func TestTheFirstWalkOfADatabasePostsNoWebhook(t *testing.T) {
	twoDaysAgo := func() []libraryRun { return walkedRuns(time.Now().Add(-48 * time.Hour)) }
	cases := []struct {
		name string
		runs func() []libraryRun
		want string
	}{
		{"an empty Database", func() []libraryRun { return nil }, "false"},
		{"a Database whose walk failed", func() []libraryRun {
			runs := twoDaysAgo()
			runs[0].Failure = "the volume does not answer"
			return runs
		}, "false"},
		{"a Database whose walk was not handed off", func() []libraryRun { return twoDaysAgo()[:1] }, "false"},
		{"a Database that was walked", twoDaysAgo, "true"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster, operator := webhookHouse(t)
				// No walk starts before the operator knows the Database.
				useBroker(operator, brokerState{})
				operator.pass()
				useBroker(operator, brokerState{found: true, address: testBusAddress})
				reported(t, operator, "house-catalog", nil, c.runs()...)

				passes(operator)

				jobs := cluster.heldJobs()
				if len(jobs) != 1 {
					t.Fatalf("the operator made %d Jobs, want the walk", len(jobs))
				}
				env := containerEnvironment(*jobContainer(&jobs[0], scanPhase))
				if env[libraryNoteVideosVariable] == "" || env[walkedBeforeVariable] != c.want {
					t.Errorf("%s = %q, want %q", walkedBeforeVariable, env[walkedBeforeVariable], c.want)
				}
			})
		})
	}
}

func TestGapsAreFilledOnlyAfterAWalkThatSucceeded(t *testing.T) {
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
				cluster, operator := webhookHouse(t)
				runs := walkedRuns(time.Now())
				runs[0].Failure = c.failure
				reported(t, operator, "house-catalog", map[string]int{factProbe: 2}, runs...)

				passes(operator)

				if jobs := cluster.heldJobs(); len(jobs) != c.want {
					t.Errorf("the operator made %d Jobs for the gaps, want %d", len(jobs), c.want)
				}
			})
		})
	}
}

func TestWhichJobsCountForADatabase(t *testing.T) {
	jobs := []Job{
		finishedJob("old-walk", "house", workerLabels("movies", workerScan), nil),
		finishedJob("walk", "house", workerLabels("movies", workerScan), map[string]string{catalogDatabaseAnnotation: "house-catalog"}),
		runningJob("running", "house", workerLabels("movies", workerScan)),
		finishedJob("worker", "house", map[string]string{workerLabelKey: titlesFitMode}, nil),
	}

	var held []string
	for _, job := range jobsOn("house-catalog", jobs) {
		held = append(held, job.Metadata.Name)
	}

	if got := strings.Join(held, " "); got != "walk running worker" {
		t.Errorf("the operator reads the Jobs %q, want those of the Database, the running one, and the worker", got)
	}
}
