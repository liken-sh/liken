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

// daemonSetIn returns the first DaemonSet in the manifest file.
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

// Either label keeps the DaemonSet's pod off a node: liken.sh/sound=absent,
// which liken writes, and audio.liken.sh/sound-card=none, which a person
// writes. NotIn also matches a node that does not have the label, so a
// node with neither label gets a pod.
//
// The scheduler ANDs the expressions in a term, so each label works
// alone. It ORs the terms of a node affinity, so a second term could let
// the pod onto a node that one of the labels excludes.
//
// The capture DaemonSet has the same affinity, so a node that has a
// Sink or a Source also has a capture pod.
func TestTheDaemonSetStaysOffANodeLabeledWithoutSound(t *testing.T) {
	want := []corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{
		{Key: "audio.liken.sh/sound-card", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"none"}},
		{Key: "liken.sh/sound", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"absent"}},
	}}}
	for _, manifest := range []string{"deploy/operator.yaml", "deploy/capture.yaml"} {
		t.Run(manifest, func(t *testing.T) {
			daemonSet := daemonSetIn(t, manifest)
			affinity := daemonSet.Spec.Template.Spec.Affinity
			if affinity == nil || affinity.NodeAffinity == nil ||
				affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
				t.Fatalf("the DaemonSet %s has no required node affinity, want one", daemonSet.Name)
			}
			terms := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
			if !equality.Semantic.DeepEqual(terms, want) {
				t.Errorf("the node affinity is %+v, want only %+v", terms, want)
			}
		})
	}
}
