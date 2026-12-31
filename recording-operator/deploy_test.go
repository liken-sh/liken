package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	needs := [][3]string{
		{"", "events", "create"}, {"", "events", "patch"},
		{"", "configmaps", "create"}, {"", "configmaps", "delete"},
		{"", "persistentvolumeclaims", "get"}, {"resource.k8s.io", "resourceslices", "get"},
		{recording.APIGroup, "recordings", "get"}, {recording.APIGroup, "recordings", "patch"},
		{recording.APIGroup, "recordings/status", "update"},
		{recording.APIGroup, "recorders", "get"}, {recording.APIGroup, "recorders", "patch"}, {recording.APIGroup, "recorders/status", "update"},
		{"apps", "deployments", "update"},
		{"rbac.authorization.k8s.io", "clusterroles", "bind"}, {"rbac.authorization.k8s.io", "clusterrolebindings", "update"},
		{"rbac.authorization.k8s.io", "clusterroles", "update"},
		{recording.APIGroup, "songs", "get"}, {recording.APIGroup, "songs/status", "update"},
		{studio.APIGroup, "mixers", "get"}, {studio.APIGroup, "mixers/status", "get"}, {studio.APIGroup, "mixers/status", "patch"},
		{"audio.liken.sh", "sources/audio", "get"},
		// The operator gives these to the pod of a screen, so it has to have them.
		{sequencersGroup, "sequencers", "patch"}, {"rbac.authorization.k8s.io", "roles", "update"},
	}
	for _, watched := range []schema.GroupVersionResource{recordingsResource, studiosResource, sourcesResource, podsResource, jobsResource, claimsResource, recordersResource, deploymentsResource, serviceAccountsResource, roleBindingsResource, rolesResource, synthesizersResource, liveAccessResource, clusterRolesResource, songsResource, mixersResource, midiClocksResource, sequencersResource} {
		needs = append(needs, [3]string{watched.Group, watched.Resource, "list"}, [3]string{watched.Group, watched.Resource, "watch"})
	}
	for _, created := range []schema.GroupVersionResource{podsResource, jobsResource, claimsResource, deploymentsResource, serviceAccountsResource, roleBindingsResource, rolesResource} {
		for _, verb := range []string{"get", "create", "delete"} {
			needs = append(needs, [3]string{created.Group, created.Resource, verb})
		}
	}
	expectGrants(t, "recording-operator", needs)
}

// Whoever takes over the pod of a screen has these permissions.
func TestTheScreensRoleAllowsWhatControlSends(t *testing.T) {
	t.Parallel()
	expectGrants(t, controlRole, [][3]string{
		{recording.APIGroup, "recorders", "list"}, {recording.APIGroup, "recorders", "watch"},
		{recording.APIGroup, "recordings", "list"}, {recording.APIGroup, "recordings", "watch"},
		{recording.APIGroup, "recordings", "create"}, {recording.APIGroup, "recordings", "patch"},
		{studio.APIGroup, "studios", "list"}, {studio.APIGroup, "studios", "watch"},
	})
	expectGrants(t, liveRole, [][3]string{
		{studio.APIGroup, "mixers", "list"}, {studio.APIGroup, "mixers", "watch"},
		{"midi.liken.sh", "synthesizers", "list"}, {"midi.liken.sh", "synthesizers", "watch"},
		{"midi.liken.sh", "midiclocks", "list"}, {"midi.liken.sh", "midiclocks", "watch"},
	})
	expectGrants(t, layersRole, [][3]string{
		{recording.APIGroup, "songs", "get"}, {recording.APIGroup, "songs", "list"}, {recording.APIGroup, "songs", "watch"},
		{recording.APIGroup, "songs", "create"}, {recording.APIGroup, "songs", "patch"},
		{recording.APIGroup, "songs/status", "patch"},
	})
}

// The operator writes the subjects. If the manifest had any, each apply
// would take them back.
func TestTheLiveBindingComesWithoutSubjects(t *testing.T) {
	t.Parallel()
	binding := readManifest[rbacv1.ClusterRoleBinding](t, "deploy/rbac.yaml", "kind: ClusterRoleBinding\nmetadata:\n  name: "+liveRole+"\n")
	if binding.RoleRef.Name != liveRole || binding.Subjects != nil {
		t.Errorf("the binding is for %s with the subjects %v, want %s and none", binding.RoleRef.Name, binding.Subjects, liveRole)
	}
}

// The operator writes the rules and the subjects of these.
func TestTheRolesThatTheOperatorWritesComeEmpty(t *testing.T) {
	t.Parallel()
	for _, name := range []string{tunerRole, muteRole} {
		t.Run(name, func(t *testing.T) {
			role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+name)
			if role.Rules != nil || role.AggregationRule != nil {
				t.Errorf("the role has the rules %+v, want none", role.Rules)
			}
			binding := readManifest[rbacv1.ClusterRoleBinding](t, "deploy/rbac.yaml", "kind: ClusterRoleBinding\nmetadata:\n  name: "+name)
			if binding.RoleRef.Kind != "ClusterRole" || binding.RoleRef.Name != name || binding.Subjects != nil {
				t.Errorf("the binding is for %s with the subjects %v, want %s and none", binding.RoleRef.Name, binding.Subjects, name)
			}
		})
	}
}

// A recorder's pod has no class, so its priority is 0.
func TestTheOtherPodsOfARecorderGoBehindASession(t *testing.T) {
	t.Parallel()
	for _, name := range []string{playerPriority, soundPriority, conductorPriority} {
		class := readManifest[schedulingv1.PriorityClass](t, "deploy/priority.yaml", "kind: PriorityClass\nmetadata:\n  name: "+name+"\n")
		if class.Value >= 0 || class.GlobalDefault || *class.PreemptionPolicy != corev1.PreemptNever {
			t.Errorf("the class is %+v, want %s with a value below 0 that no other pod gets", class, name)
		}
	}
}

// Flux applies the manifests every few minutes. With a field that the
// operator writes in them, even an empty one, each apply would take the
// access of every tuner away.
func TestApplyingTheManifestsAgainKeepsTheAccess(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("deploy/rbac.yaml")
	if err != nil {
		t.Fatalf("reading the manifests: %v", err)
	}
	documents := strings.Split(string(raw), "\n---\n")
	manifest := func(kind string) []byte {
		index := slices.IndexFunc(documents, func(d string) bool { return strings.Contains(d, "kind: "+kind+"\nmetadata:\n  name: "+tunerRole) })
		body, err := yaml.YAMLToJSON([]byte(documents[index]))
		if err != nil {
			t.Fatalf("converting the %s: %v", kind, err)
		}
		return body
	}
	always := true
	flux, operator := metav1.PatchOptions{FieldManager: "kustomize-controller", Force: &always}, metav1.UpdateOptions{FieldManager: componentName}
	client := fake.NewClientset().RbacV1()

	role, err := client.ClusterRoles().Patch(t.Context(), tunerRole, types.ApplyPatchType, manifest("ClusterRole"), flux)
	if err != nil {
		t.Fatalf("applying the role: %v", err)
	}
	role.Rules = soundRules([]string{sourceName})
	if _, err := client.ClusterRoles().Update(t.Context(), role, operator); err != nil {
		t.Fatalf("writing the rules: %v", err)
	}
	role, err = client.ClusterRoles().Patch(t.Context(), tunerRole, types.ApplyPatchType, manifest("ClusterRole"), flux)
	if err != nil || len(role.Rules) != 1 {
		t.Errorf("after the second apply, the role has the rules %+v, %v, want the operator's", role.Rules, err)
	}

	binding, err := client.ClusterRoleBindings().Patch(t.Context(), tunerRole, types.ApplyPatchType, manifest("ClusterRoleBinding"), flux)
	if err != nil {
		t.Fatalf("applying the binding: %v", err)
	}
	binding.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "practice-chords", Namespace: namespace}}
	if _, err := client.ClusterRoleBindings().Update(t.Context(), binding, operator); err != nil {
		t.Fatalf("writing the subjects: %v", err)
	}
	binding, err = client.ClusterRoleBindings().Patch(t.Context(), tunerRole, types.ApplyPatchType, manifest("ClusterRoleBinding"), flux)
	if err != nil || len(binding.Subjects) != 1 {
		t.Errorf("after the second apply, the binding has the subjects %+v, %v, want the operator's", binding.Subjects, err)
	}
}

// The bind verb without a name would let the operator grant any role,
// and so cluster-admin. The same goes for a change of any role or binding,
// and with escalate for a change of one.
func TestTheOperatorCanGrantOnlyItsOwnRoles(t *testing.T) {
	t.Parallel()
	role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: recording-operator\n")
	for _, rule := range role.Rules {
		var want []string
		switch {
		case slices.Contains(rule.Verbs, "escalate") || slices.Contains(rule.Verbs, "*"):
			t.Errorf("the rule %+v lets the operator grant what it doesn't have", rule)
		case slices.Contains(rule.Verbs, "bind"):
			want = []string{controlRole, liveRole, tunerRole, layersRole, muteRole}
		case slices.Contains(rule.Resources, "clusterroles"):
			want = []string{tunerRole, muteRole}
		case slices.Contains(rule.Resources, "clusterrolebindings"):
			want = []string{liveRole, tunerRole, muteRole}
		}
		if want != nil && !slices.Equal(rule.ResourceNames, want) {
			t.Errorf("the operator can %q the %q named %q, want only %q", rule.Verbs, rule.Resources, rule.ResourceNames, want)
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
