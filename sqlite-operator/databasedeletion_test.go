package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// aProgram is a pod that mounts the Database.
func aProgram(name, node string, phase core.PodPhase) core.Pod {
	return core.Pod{
		TypeMeta:   meta.TypeMeta{Kind: "Pod", APIVersion: "v1"},
		ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "test"},
		Spec: core.PodSpec{NodeName: node, Volumes: []core.Volume{{Name: "db", VolumeSource: core.VolumeSource{
			CSI: &core.CSIVolumeSource{Driver: sqlite.Group, VolumeAttributes: map[string]string{"database": "example"}}}}}},
		Status: core.PodStatus{Phase: phase},
	}
}

// delete is what a person does with kubectl.
func (a *controlAPI) delete(t *testing.T, path string) {
	t.Helper()
	server := apiservertest.Start(t, a)
	check(t, apiclient.New(apiservertest.Host, server.Client(), "").RequestJSON(http.MethodDelete, path, nil, nil))
	synctest.Wait()
}

func TestADeletedDatabaseWaitsForItsPods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"), node("b", "x"))
		d := only[sqlite.Database](t, a, "databases")
		equal(t, slices.Contains(d.Finalizers, mountProtection), true)
		a.ready(only[apps.Deployment](t, a, "deployments"), "a", "b")
		a.change("pods", aProgram("player", "a", core.PodRunning))
		a.change("pods", aProgram("scanner", "b", core.PodPending)) // The kubelet can be at its mount.
		a.change("pods", aProgram("report", "a", core.PodSucceeded))
		a.change("pods", aProgram("later", "", core.PodPending))

		a.delete(t, databasePath("test", "example"))
		ready := condition(t, only[sqlite.Database](t, a, "databases"), "Ready")
		equal(t, ready.Reason, "DeletionWaitsForPods")
		equal(t, strings.HasSuffix(ready.Message, ": player, scanner"), true)
		equal(t, slices.Contains(a.reasons(), "DeletionWaitsForPods"), true)

		a.remove("pods", "player")
		equal(t, strings.HasSuffix(condition(t, only[sqlite.Database](t, a, "databases"), "Ready").Message, ": scanner"), true)
		a.remove("pods", "scanner")
		equal(t, len(a.all("databases")), 0)
	})
}

func TestTheFinalizersOfOthersStay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Finalizers = []string{"example.com/backup"}
		a := startControl(t, d, node("a", "x"))
		equal(t, only[sqlite.Database](t, a, "databases").Finalizers, []string{"example.com/backup", mountProtection})
		a.delete(t, databasePath("test", "example"))
		equal(t, only[sqlite.Database](t, a, "databases").Finalizers, []string{"example.com/backup"})
	})
}

func asObject(t *testing.T, v any) *unstructured.Unstructured {
	t.Helper()
	raw, err := json.Marshal(v)
	check(t, err)
	u := new(unstructured.Unstructured)
	check(t, json.Unmarshal(raw, u))
	return u
}

func TestThePodWatchKeepsOnlyTheMounts(t *testing.T) {
	full := aProgram("player", "a", core.PodRunning)
	full.Annotations = map[string]string{"example.com/note": "long"}
	full.Spec.Volumes = append(full.Spec.Volumes, core.Volume{Name: "tmp"})
	full.Spec.Containers = []core.Container{{Name: "player"}}
	full.Status.Conditions = []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}, {Type: core.PodScheduled, Status: core.ConditionTrue}}
	other := full
	other.Spec.Volumes = full.Spec.Volumes[1:]
	for _, tc := range []struct {
		name   string
		in     core.Pod
		mounts bool
	}{{"a pod that mounts one", full, true}, {"another pod", other, false}} {
		t.Run(tc.name, func(t *testing.T) {
			u := asObject(t, tc.in)
			trimPod(u)
			equal(t, mountsDatabase(u), tc.mounts)
			_, spec := u.Object["spec"]
			equal(t, spec, tc.mounts)
			equal(t, len(u.GetAnnotations()), 0)
		})
	}
	u := asObject(t, full)
	trimPod(u)
	trimmed, err := informer.Convert[core.Pod](u)
	check(t, err)
	equal(t, podReady(trimmed), true)
	equal(t, trimmed.Spec.NodeName, "a")
	equal(t, len(trimmed.Spec.Volumes)+len(trimmed.Spec.Containers)+len(trimmed.Status.Conditions), 2)
}
