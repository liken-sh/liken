package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

const testProgressDatabase = "house-progress"

func annotateProgress(cluster *fakeCluster, database string) {
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	cluster.catalogs["house"].Metadata.Annotations = nil
	if database != "" {
		cluster.catalogs["house"].Metadata.Annotations = map[string]string{progressDatabaseAnnotation: database}
	}
}

func reportedStore(operator *operator, report progressStoreReport) {
	operator.handleBusMessage(progressStoreTopic(operator.topicBase, "house"), report.payload())
}

func progressCondition(cluster *fakeCluster) Condition {
	cluster.mutex.Lock()
	defer cluster.mutex.Unlock()
	for _, condition := range cluster.catalogs["house"].Status.Conditions {
		if condition.Type == catalogConditionProgressDatabase {
			return condition
		}
	}
	return Condition{}
}

func containerCalled(t *testing.T, containers []Container, name string) Container {
	t.Helper()
	at := slices.IndexFunc(containers, func(each Container) bool { return each.Name == name })
	if at < 0 {
		t.Fatalf("no container %s", name)
	}
	return containers[at]
}

// The whole move and the way back, as a person sees them.
func TestTheProgressStoreMovesAndGoesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := houseOfTrial(t, "")
		passes(operator)
		before := builtObjects(t, cluster)

		annotateProgress(cluster, testProgressDatabase)
		passes(operator)
		pod := cluster.heldPod("house-progress-0")
		recorder := containerCalled(t, pod.Spec.Containers, recorderContainer)
		if !slices.Contains(recorder.Env, EnvVar{Name: progressDatabaseVariable, Value: progressDatabaseMountPath}) ||
			progressDatabaseOf(pod) != testProgressDatabase {
			t.Errorf("the recorder is not on the Database: %+v", recorder.Env)
		}
		containerCalled(t, pod.Spec.InitContainers, progressContainer)
		if got := progressCondition(cluster); got.Status != ConditionUnknown || got.Reason != catalogReasonProgressNoReport {
			t.Errorf("before a report the condition is %+v", got)
		}

		reportedStore(operator, progressStoreReport{Database: testProgressDatabase})
		passes(operator)
		if got := progressCondition(cluster); got.Status != ConditionFalse || got.Reason != catalogReasonProgressNotImported ||
			!strings.Contains(got.Message, "kubectl exec -n house house-progress-0 -c recorder -- /library-operator-pod progress-import") {
			t.Errorf("before the import the condition is %+v", got)
		}
		if got := progressDatabaseOf(cluster.heldPod("den-media-browser")); got != "" {
			t.Errorf("the screen reads the Database %q before the import", got)
		}

		reportedStore(operator, progressStoreReport{Database: testProgressDatabase, Imported: true})
		passes(operator)
		if got := progressCondition(cluster); got.Status != ConditionTrue || got.Reason != catalogReasonProgressImported {
			t.Errorf("after the import the condition is %+v", got)
		}
		screen := cluster.heldPod("den-media-browser")
		browser := containerCalled(t, screen.Spec.Containers, browserContainer)
		if args := strings.Join(browser.Args, " "); !strings.Contains(args, "--progress /var/lib/library-progress/database.sqlite "+
			"--progress-socket /var/lib/library-progress/notify.sock") || strings.Contains(args, "--progress-updates") {
			t.Errorf("the browser does not read the Database: %s", args)
		}
		if slices.ContainsFunc(screen.Spec.InitContainers, func(each Container) bool { return each.Name == progressContainer }) ||
			screen.Metadata.Labels[progressMemberLabelKey] != "" {
			t.Error("the screen is a member of the store in Corrosion still")
		}

		annotateProgress(cluster, "")
		passes(operator)
		if got := progressCondition(cluster); got.Type != "" {
			t.Errorf("after the way back the condition is %+v", got)
		}
		if after := builtObjects(t, cluster); !maps.Equal(after, before) {
			t.Error("after the way back the objects are not those from before the move")
		}
	})
}

// The operator knows no report until the broker has sent it, and the report of
// another Database says nothing of this one.
func TestAScreenKeepsItsStoreWithoutAReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster, operator := houseOfTrial(t, "")
		annotateProgress(cluster, testProgressDatabase)
		reportedStore(operator, progressStoreReport{Database: "another", Imported: true})
		passes(operator)
		if got := progressDatabaseOf(cluster.heldPod("den-media-browser")); got != "" {
			t.Errorf("the screen reads the Database %q by the report of another one", got)
		}
		reportedStore(operator, progressStoreReport{Database: testProgressDatabase, Imported: true})
		passes(operator)

		operator.progressStores = newProgressStoreDesk(operator.progressStores.wake)
		passes(operator)

		if got := progressDatabaseOf(cluster.heldPod("den-media-browser")); got != testProgressDatabase {
			t.Errorf("without a report the screen reads the Database %q, want it to stay on %s", got, testProgressDatabase)
		}
	})
}
