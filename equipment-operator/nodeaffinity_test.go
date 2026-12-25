package main

import (
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/yaml"
)

// daemonSetIn returns the DaemonSet in the manifest file at path.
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
	t.Fatalf("%s contains no DaemonSet", path)
	return nil
}

// A node that has no CEC adapter gets no pod. liken labels it
// liken.sh/cec=absent, and the old key equipment.liken.sh/cec=none
// still works for a liken that doesn't write the new label. NotIn also
// matches a node with no such label, so a node with neither label runs
// the pod. The affinity must be these two expressions in one term.
// Node selector terms are ORed, so a second term could admit a labeled
// node, and the expressions of a term are ANDed, so either label keeps
// the pod off and a third expression could exclude an unlabeled node.
func TestTheDaemonSetStaysOffANodeWithoutAnAdapter(t *testing.T) {
	t.Parallel()
	daemonSet := daemonSetIn(t, "deploy/cec.yaml")
	affinity := daemonSet.Spec.Template.Spec.Affinity
	if affinity == nil || affinity.NodeAffinity == nil ||
		affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		t.Fatalf("the DaemonSet %s has no required node affinity", daemonSet.Name)
	}
	terms := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	want := []corev1.NodeSelectorRequirement{
		{Key: "equipment.liken.sh/cec", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"none"}},
		{Key: "liken.sh/cec", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"absent"}},
	}
	if len(terms) != 1 || !equality.Semantic.DeepEqual(terms[0].MatchExpressions, want) {
		t.Errorf("the node affinity is %+v, want one term that holds only %+v", terms, want)
	}
}

// The pod watch selects the DaemonSet's pods by their label, and the
// probes call the listener that the DaemonSet's environment sets, so
// the manifest and the code must agree.
func TestTheDaemonSetMatchesThePodWatchAndTheProbe(t *testing.T) {
	t.Parallel()
	daemonSet := daemonSetIn(t, "deploy/cec.yaml")
	key, value, _ := strings.Cut(cecPodSelector, "=")
	mustMatch(t, daemonSet.Spec.Template.Labels[key], value)
	container := daemonSet.Spec.Template.Spec.Containers[0]
	environment := map[string]corev1.EnvVar{}
	for _, variable := range container.Env {
		environment[variable.Name] = variable
	}
	mustMatch(t, environment[cecProbeVariable].Value, ":9200")
	mustMatch(t, environment[podNamespaceVariable].ValueFrom.FieldRef.FieldPath, "metadata.namespace")
	for _, probe := range []*corev1.Probe{container.ReadinessProbe, container.LivenessProbe} {
		mustMatch(t, probe.HTTPGet.Path, "/healthz")
		mustMatch(t, probe.HTTPGet.Port.String(), container.Ports[0].Name)
		if time.Duration(probe.TimeoutSeconds)*time.Second <= cecProbeWait {
			t.Errorf("a probe waits %ds, want more than the handler wait %s", probe.TimeoutSeconds, cecProbeWait)
		}
	}
	window := func(probe *corev1.Probe) time.Duration {
		return time.Duration(probe.PeriodSeconds*probe.FailureThreshold) * time.Second
	}
	// The readiness window is how long a pod whose loop stops answering
	// stays Ready, and cecStartupGrace must equal it. It must cover one
	// 30-second request to the API server and one joinScan of the bus.
	mustMatch(t, window(container.ReadinessProbe), cecStartupGrace)
	if window(container.ReadinessProbe) < time.Minute {
		t.Errorf("the readiness window is %s, want at least 1m to cover a request and a scan", window(container.ReadinessProbe))
	}
	if window(container.LivenessProbe) < 2*window(container.ReadinessProbe) {
		t.Errorf("the liveness window is %s, want at least twice the readiness window %s", window(container.LivenessProbe), window(container.ReadinessProbe))
	}
}
