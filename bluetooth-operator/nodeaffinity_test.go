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

// daemonSetIn returns the first DaemonSet in the manifest at path.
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
	t.Fatalf("%s holds no DaemonSet", path)
	return nil
}

// A node with no Bluetooth adapter gets no pod. liken labels it
// liken.sh/bluetooth=absent, and the old key with the value none still
// works for a liken that doesn't write the new label. NotIn also
// matches a node that has no such label, so a node with neither label
// gets a pod. The requirements must be in the only term, because
// Kubernetes ORs terms and a second term would let the pod onto a
// labeled node. Expressions in one term are ANDed, so either label
// keeps the pod off, and any third expression would restrict which
// unlabeled nodes the pod can run on.
func TestTheDaemonSetStaysOffANodeWithoutAnAdapter(t *testing.T) {
	daemonSet := daemonSetIn(t, "deploy/operator.yaml")
	affinity := daemonSet.Spec.Template.Spec.Affinity
	if affinity == nil || affinity.NodeAffinity == nil ||
		affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		t.Fatalf("the DaemonSet %s has no required node affinity", daemonSet.Name)
	}
	terms := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	want := []corev1.NodeSelectorRequirement{
		{Key: "bluetooth.liken.sh/bluetooth", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"none"}},
		{Key: "liken.sh/bluetooth", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"absent"}},
	}
	if len(terms) != 1 || !equality.Semantic.DeepEqual(terms[0].MatchExpressions, want) {
		t.Errorf("the node affinity is %+v, want one term that holds only %+v", terms, want)
	}
}
