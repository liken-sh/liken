package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// readManifest decodes the document of a manifest whose text contains a
// phrase.
func readManifest[T any](t *testing.T, path, phrase string) T {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	documents := strings.Split(string(raw), "\n---\n")
	index := slices.IndexFunc(documents, func(document string) bool { return strings.Contains(document, phrase) })
	if index < 0 {
		t.Fatalf("%s has no document with %q", path, phrase)
	}
	var out T
	if err := yaml.UnmarshalStrict([]byte(documents[index]), &out); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	return out
}

func TestTheDeploymentDefinesWhatTheOperatorReads(t *testing.T) {
	containers := readManifest[appsv1.Deployment](t, "deploy/operator.yaml", "kind: Deployment").Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("the pod has %d containers, want 1", len(containers))
	}
	var names []string
	for _, variable := range containers[0].Env {
		names = append(names, variable.Name)
	}
	for _, want := range []string{podNameVariable, podNamespaceVariable} {
		if !slices.Contains(names, want) {
			t.Errorf("the operator's environment %v has no %s", names, want)
		}
	}
}

func TestTheOperatorRunsUnprivileged(t *testing.T) {
	pod := readManifest[appsv1.Deployment](t, "deploy/operator.yaml", "kind: Deployment").Spec.Template.Spec
	held := pod.Containers[0].SecurityContext
	if held == nil || !*held.RunAsNonRoot || *held.Privileged || *held.AllowPrivilegeEscalation || !*held.ReadOnlyRootFilesystem {
		t.Errorf("the security context is %+v, want an unprivileged user and a read-only root", held)
	}
	if drop := held.Capabilities.Drop; len(drop) != 1 || drop[0] != "ALL" || len(held.Capabilities.Add) != 0 {
		t.Errorf("the capabilities are %+v, want all of them dropped", held.Capabilities)
	}
	if pod.HostNetwork || pod.HostPID || len(pod.Volumes) != 0 || len(pod.ResourceClaims) != 0 {
		t.Error("the pod uses the host or a device, want neither")
	}
}

// Every kind that the operator watches needs list and watch, and it can
// write nothing but status and Events.
func TestTheClusterRoleAllowsTheOperatorsRequests(t *testing.T) {
	role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\n")
	allowed := func(group, resource, verb string) bool {
		return slices.ContainsFunc(role.Rules, func(rule rbacv1.PolicyRule) bool {
			return slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) && slices.Contains(rule.Verbs, verb)
		})
	}
	needs := [][3]string{
		{"", "events", "create"}, {"", "events", "patch"},
		{studio.APIGroup, "studios", "get"}, {studio.APIGroup, "mixers", "get"},
		{studio.APIGroup, "studios/status", "update"}, {studio.APIGroup, "mixers/status", "update"},
	}
	for _, watched := range []schema.GroupVersionResource{studiosResource, mixersResource, sourcesResource, classesResource, slicesResource, portsResource, connectionsResource, synthesizersResource} {
		needs = append(needs, [3]string{watched.Group, watched.Resource, "list"}, [3]string{watched.Group, watched.Resource, "watch"})
	}
	for _, need := range needs {
		if !allowed(need[0], need[1], need[2]) {
			t.Errorf("the ClusterRole doesn't allow %s on %s/%s", need[2], need[0], need[1])
		}
	}
	for _, rule := range role.Rules {
		writes := slices.ContainsFunc(rule.Verbs, func(verb string) bool { return !slices.Contains([]string{"get", "list", "watch"}, verb) })
		for _, resource := range rule.Resources {
			if writes && resource != "events" && !strings.HasSuffix(resource, "/status") {
				t.Errorf("the ClusterRole allows %v on %s, want only reads", rule.Verbs, resource)
			}
		}
	}
}
