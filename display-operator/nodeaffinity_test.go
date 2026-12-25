package main

import (
	"os"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/yaml"
)

func daemonSetIn(t *testing.T, path string) *appsv1.DaemonSet {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	for _, document := range strings.Split(string(raw), "\n---\n") {
		if !strings.Contains(document, "kind: DaemonSet") {
			continue
		}
		found := &appsv1.DaemonSet{}
		if err := yaml.UnmarshalStrict([]byte(document), found); err != nil {
			t.Fatalf("decoding the DaemonSet in %s: %v", path, err)
		}
		return found
	}
	t.Fatalf("%s has no DaemonSet", path)
	return nil
}

// A node with no display gets no pod from either DaemonSet, because
// display-capture captures the screens that display-operator drives.
// liken writes liken.sh/display=absent, and the old key
// display.liken.sh/display=none still works for a liken that doesn't
// write it. NotIn also matches a node with no label, so a node with
// neither gets a pod. The requirements must be in the only term,
// because the scheduler ORs terms and a second term could place the pod
// on a labeled node. Expressions are ANDed, so either label keeps the
// pod off.
func TestDaemonSetAffinityExcludesNodesWithoutADisplay(t *testing.T) {
	for _, manifest := range []string{"deploy/operator.yaml", "deploy/capture.yaml"} {
		t.Run(manifest, func(t *testing.T) {
			daemonSet := daemonSetIn(t, manifest)
			affinity := daemonSet.Spec.Template.Spec.Affinity
			if affinity == nil || affinity.NodeAffinity == nil ||
				affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
				t.Fatalf("the DaemonSet %s has no required node affinity", daemonSet.Name)
			}
			terms := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
			want := []corev1.NodeSelectorRequirement{
				{Key: "display.liken.sh/display", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"none"}},
				{Key: "liken.sh/display", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"absent"}},
			}
			if len(terms) != 1 || !equality.Semantic.DeepEqual(terms[0].MatchExpressions, want) {
				t.Errorf("the node affinity is %+v, want one term with only %+v", terms, want)
			}
		})
	}
}
