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

	"github.com/liken-sh/liken/recording-operator/recording"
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
	if containers[0].Name != operatorContainer {
		t.Errorf("the container is named %s, want %s, whose image gives the recorder's", containers[0].Name, operatorContainer)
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

// The cluster role has every request that the operator sends, and lets it
// write only the objects of a session.
func TestTheClusterRoleAllowsTheOperatorsRequests(t *testing.T) {
	needs := [][3]string{
		{"", "events", "create"}, {"", "events", "patch"},
		{"", "configmaps", "create"}, {"", "configmaps", "delete"},
		{"", "persistentvolumeclaims", "get"},
		{recording.APIGroup, "recordings", "get"}, {recording.APIGroup, "recordings", "patch"},
		{recording.APIGroup, "recordings/status", "update"},
		{recording.APIGroup, "recorders", "get"}, {recording.APIGroup, "recorders/status", "update"},
		{"apps", "deployments", "update"},
		{"rbac.authorization.k8s.io", "clusterroles", "bind"}, {"rbac.authorization.k8s.io", "clusterrolebindings", "update"},
	}
	for _, watched := range []schema.GroupVersionResource{recordingsResource, studiosResource, sourcesResource, podsResource, jobsResource, claimsResource, recordersResource, deploymentsResource, serviceAccountsResource, roleBindingsResource, synthesizersResource, liveAccessResource} {
		needs = append(needs, [3]string{watched.Group, watched.Resource, "list"}, [3]string{watched.Group, watched.Resource, "watch"})
	}
	for _, created := range []schema.GroupVersionResource{podsResource, jobsResource, claimsResource, deploymentsResource, serviceAccountsResource, roleBindingsResource} {
		for _, verb := range []string{"get", "create", "delete"} {
			needs = append(needs, [3]string{created.Group, created.Resource, verb})
		}
	}
	expectGrants(t, "recording-operator", needs)
}

// Whoever takes over the pod of a screen has these permissions.
func TestTheScreensRoleAllowsWhatControlSends(t *testing.T) {
	expectGrants(t, controlRole, [][3]string{
		{recording.APIGroup, "recorders", "list"}, {recording.APIGroup, "recorders", "watch"},
		{recording.APIGroup, "recordings", "list"}, {recording.APIGroup, "recordings", "watch"},
		{recording.APIGroup, "recordings", "create"}, {recording.APIGroup, "recordings", "patch"},
		{studio.APIGroup, "studios", "list"}, {studio.APIGroup, "studios", "watch"},
	})
	expectGrants(t, liveRole, [][3]string{
		{studio.APIGroup, "mixers", "list"}, {studio.APIGroup, "mixers", "watch"},
		{"midi.liken.sh", "synthesizers", "list"}, {"midi.liken.sh", "synthesizers", "watch"},
	})
}

// The operator writes the subjects. If the manifest had any, each apply
// would take them back.
func TestTheLiveBindingComesWithoutSubjects(t *testing.T) {
	binding := readManifest[rbacv1.ClusterRoleBinding](t, "deploy/rbac.yaml", "kind: ClusterRoleBinding\nmetadata:\n  name: "+liveRole+"\n")
	if binding.RoleRef.Name != liveRole || binding.Subjects != nil {
		t.Errorf("the binding is for %s with the subjects %v, want %s and none", binding.RoleRef.Name, binding.Subjects, liveRole)
	}
}

// The bind verb without a name would let the operator grant any role,
// and so cluster-admin. The same goes for a change of any binding.
func TestTheOperatorCanBindTwoRoles(t *testing.T) {
	role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: recording-operator\n")
	for _, rule := range role.Rules {
		if slices.Contains(rule.Verbs, "bind") && !slices.Equal(rule.ResourceNames, []string{controlRole, liveRole}) {
			t.Errorf("the operator can bind %q, want only %s and %s", rule.ResourceNames, controlRole, liveRole)
		}
		if slices.Contains(rule.Resources, "clusterrolebindings") && !slices.Equal(rule.ResourceNames, []string{liveRole}) {
			t.Errorf("the operator can change the ClusterRoleBindings %q, want only %s", rule.ResourceNames, liveRole)
		}
	}
}

// expectGrants checks that a ClusterRole has these permissions and no
// others. Each one is a group, a resource, and a verb.
func expectGrants(t *testing.T, name string, needs [][3]string) {
	t.Helper()
	role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+name+"\n")
	var allowed [][3]string
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			for _, verb := range rule.Verbs {
				allowed = append(allowed, [3]string{rule.APIGroups[0], resource, verb})
			}
		}
	}
	for _, need := range needs {
		if !slices.Contains(allowed, need) {
			t.Errorf("the ClusterRole %s doesn't allow %s on %s/%s", name, need[2], need[0], need[1])
		}
	}
	for _, grant := range allowed {
		if !slices.Contains(needs, grant) {
			t.Errorf("the ClusterRole %s allows %s on %s/%s, which nothing sends", name, grant[2], grant[0], grant[1])
		}
	}
}
