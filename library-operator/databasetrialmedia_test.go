package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// readMediaOnly sets the annotation of the media on the Catalog of the trial.
func readMediaOnly(cluster *fakeCluster, value string) {
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	cluster.catalogs["house"].Metadata.Annotations[databaseTrialMediaAnnotation] = value
}

func TestATrialThatOnlyReadsTheMediaWalks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := houseOfTrial(t, testTrialDatabase)
		readMediaOnly(cluster, "true")
		operator.pass()
		reported(t, operator, trialBase(testTrialDatabase))

		passes(operator)

		jobs := cluster.heldJobs()
		if len(jobs) != 1 {
			t.Fatalf("the operator made %d Jobs, want the walk", len(jobs))
		}
		if names := jobContainerNames(&jobs[0]); !slices.Equal(names, []string{scanPhase, closeMode}) {
			t.Errorf("the walk has the containers %v, want no phase", names)
		}
		for _, container := range jobs[0].Spec.Template.Spec.Containers {
			for _, mount := range container.VolumeMounts {
				if mount.Name == libraryVolumeName && !mount.ReadOnly {
					t.Errorf("%s can write to the media", container.Name)
				}
			}
		}
		volume := slices.IndexFunc(jobs[0].Spec.Template.Spec.Volumes, func(volume Volume) bool {
			return volume.Name == libraryVolumeName
		})
		if claim := jobs[0].Spec.Template.Spec.Volumes[volume].PersistentVolumeClaim; !claim.ReadOnly {
			t.Error("the kubelet mounts the media writable")
		}
	})
}

// The gaps and the list of the worker would each start a Job that writes.
func TestATrialThatOnlyReadsTheMediaFillsNoGap(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  []string
	}{
		{"with the annotation", "true", nil},
		{"with a misspelled value", "yes", nil},
		{"with the value false", "false", []string{factAppearances, jobModeGaps}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The clock of a bubble starts at a full hour, when a walk is due.
				time.Sleep(10 * time.Minute)
				cluster, operator := houseOfTrial(t, testTrialDatabase)
				readMediaOnly(cluster, c.value)
				operator.pass()
				operator.workLists.fold(workList{namespace: "house", library: "movies", fact: factAppearances,
					run: "movies-walk-1"}, []byte("3"))
				reportedGaps(t, operator, trialBase(testTrialDatabase), map[string]int{factProbe: 2},
					walkedRuns(time.Now())...)

				passes(operator)

				var workers []string
				for _, job := range cluster.heldJobs() {
					workers = append(workers, job.Metadata.Labels[workerLabelKey])
				}
				slices.Sort(workers)
				if !slices.Equal(workers, c.want) {
					t.Errorf("the operator made the Jobs %v, want %v", workers, c.want)
				}
			})
		})
	}
}

// The fit reads the volume and writes its model there.
func TestATrialThatOnlyReadsTheMediaFitsNoTitles(t *testing.T) {
	for readOnly, want := range map[bool]int{true: 0, false: 1} {
		cluster := newFakeCluster()
		library := boundHouse(cluster)
		library.Spec.Titles.Enabled = true
		operator, _ := loggingOperator(t, cluster)
		operator.trials.mediaReadOnly = map[string]bool{"house": readOnly}

		if err := operator.runTitlesFit(t.Context(), library, markedReport(120, 35), nil, testNow); err != nil {
			t.Fatal(err)
		}

		if jobs := cluster.heldJobs(); len(jobs) != want {
			t.Errorf("with read-only media %v the operator made %d fits, want %d", readOnly, len(jobs), want)
		}
	}
}

func TestTheArtOfAFranchiseIsMediaToo(t *testing.T) {
	operator := testOperator(t, newFakeCluster())
	operator.trials.mediaReadOnly = map[string]bool{testLibraryNamespace: true}
	library := studioFranchises()
	job := buildLibraryJob(library, nil, nil, libraryJob{mode: jobModeWalk}, operator.jobImages(), testJobBus, testNow)

	operator.mountMediaReadOnly(job)

	for _, container := range job.Spec.Template.Spec.Containers {
		for _, mount := range container.VolumeMounts {
			if mount.Name == artVolumeName && !mount.ReadOnly {
				t.Errorf("%s can write to the art", container.Name)
			}
		}
	}
}
