package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	resourceapi "k8s.io/api/resource/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/dynamic-resource-allocation/cel"
	"sigs.k8s.io/yaml"
)

// readManifest decodes the document of a manifest whose text contains a
// phrase.
func readManifest[T any](t *testing.T, path, phrase string) T {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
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

func matcherPod(t *testing.T) corev1.PodSpec {
	return readManifest[appsv1.Deployment](t, "deploy/operator.yaml", "kind: Deployment").Spec.Template.Spec
}

func nodePod(t *testing.T) corev1.PodSpec {
	return readManifest[appsv1.DaemonSet](t, "deploy/node.yaml", "kind: DaemonSet").Spec.Template.Spec
}

func TestThePodsGetWhatTheProgramReads(t *testing.T) {
	cases := []struct {
		name      string
		pod       corev1.PodSpec
		arguments []string
		variables []string
	}{
		{"the matcher", matcherPod(t), nil, []string{podNameVariable, podNamespaceVariable}},
		{"the node", nodePod(t), []string{nodeCommand}, []string{nodeNameVariable}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			container := c.pod.Containers[0]
			var names []string
			for _, variable := range container.Env {
				names = append(names, variable.Name)
			}
			expectSame(t, "the environment", names, c.variables)
			expectSame(t, "the arguments", container.Args, c.arguments)
		})
	}
}

func TestThePodsAreUnprivileged(t *testing.T) {
	for name, pod := range map[string]corev1.PodSpec{"the matcher": matcherPod(t), "the node": nodePod(t)} {
		t.Run(name, func(t *testing.T) {
			held := pod.Containers[0].SecurityContext
			if *held.Privileged || *held.AllowPrivilegeEscalation || !*held.ReadOnlyRootFilesystem {
				t.Errorf("the security context is %+v, want no privilege and a read-only root", held)
			}
			if drop := held.Capabilities.Drop; len(drop) != 1 || drop[0] != "ALL" || len(held.Capabilities.Add) != 0 {
				t.Errorf("the capabilities are %+v, want all of them dropped", held.Capabilities)
			}
			if pod.HostNetwork || pod.HostPID {
				t.Error("the pod uses the network or the processes of the host, want neither")
			}
		})
	}
}

// The kubelet and the container runtime look for the driver's files at
// these paths of the machine.
func TestThePodsMountOnlyWhatTheDriverNeeds(t *testing.T) {
	cases := []struct {
		name string
		pod  corev1.PodSpec
		want []string
	}{
		{"the matcher", matcherPod(t), nil},
		{"the node", nodePod(t), []string{pluginPath, registryPath, cdiPath}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			onHost := map[string]string{}
			for _, volume := range c.pod.Volumes {
				onHost[volume.Name] = volume.HostPath.Path
			}
			var mounted []string
			for _, mount := range c.pod.Containers[0].VolumeMounts {
				if onHost[mount.Name] != mount.MountPath {
					t.Errorf("%s of the machine is at %s in the container, want the same path", onHost[mount.Name], mount.MountPath)
				}
				mounted = append(mounted, mount.MountPath)
			}
			expectSame(t, "the mounts", mounted, c.want)
		})
	}
}

// liken labels a node with no router liken.sh/midi=absent. NotIn also
// matches a node with no such label. A second term would let the pod
// back onto a labeled node, because terms are ORed.
func TestTheDaemonSetStaysOffANodeWithoutARouter(t *testing.T) {
	terms := nodePod(t).Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	want := []corev1.NodeSelectorRequirement{{Key: "liken.sh/midi", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"absent"}}}
	if len(terms) != 1 || !equality.Semantic.DeepEqual(terms[0].MatchExpressions, want) {
		t.Errorf("the node affinity is %+v, want one term that holds only %+v", terms, want)
	}
}

// The pod's claim reaches the router through the template and the class,
// and the class selects none of liken's other devices.
func TestTheNodeClaimsTheRouter(t *testing.T) {
	class := readManifest[resourceapi.DeviceClass](t, "deploy/deviceclass.yaml", "kind: DeviceClass")
	template := readManifest[resourceapi.ResourceClaimTemplate](t, "deploy/node.yaml", "kind: ResourceClaimTemplate")
	pod := nodePod(t)
	if got := template.Spec.Spec.Devices.Requests[0].Exactly.DeviceClassName; got != class.Name {
		t.Errorf("the template asks for the class %q, want %q", got, class.Name)
	}
	if claim := pod.ResourceClaims[0]; *claim.ResourceClaimTemplateName != template.Name || pod.Containers[0].Resources.Claims[0].Name != claim.Name {
		t.Errorf("the pod's claim is %+v, want one of the template %s that the container uses", claim, template.Name)
	}

	yes, sound := true, "sound"
	router := map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{"midi.liken.sh/router": {BoolValue: &yes}}
	ports := map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{"midi.liken.sh/supportsMidi": {BoolValue: &yes}, "subsystem": {StringValue: &sound}}
	cases := []struct {
		name string
		cel.Device
		want bool
	}{
		{"the router", cel.Device{Driver: "liken.sh", Attributes: router}, true},
		{"a keyboard", cel.Device{Driver: "liken.sh", Attributes: ports}, false},
		{"a device with no attributes", cel.Device{Driver: "liken.sh"}, false},
		{"another driver's", cel.Device{Driver: "example.com", Attributes: router}, false},
	}
	compiled := newSelectors().compile(class.Spec.Selectors[0].CEL.Expression)
	if compiled.Error != nil {
		t.Fatal(compiled.Error)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, _, err := compiled.DeviceMatches(t.Context(), c.Device); err != nil || got != c.want {
				t.Errorf("the class matches: %v, %v, want %v", got, err, c.want)
			}
		})
	}
}

// Each role allows what its part of the operator sends, and nothing else.
func TestTheClusterRolesAllowExactlyTheRequests(t *testing.T) {
	cases := []struct {
		role string
		want []string
	}{
		{"midi-operator", []string{
			"/events create", "/events patch", "/nodes list", "/nodes watch",
			"midi.liken.sh/midiconnections get", "midi.liken.sh/midiconnections list", "midi.liken.sh/midiconnections watch",
			"midi.liken.sh/midiconnections/status update",
			"midi.liken.sh/midiports list", "midi.liken.sh/midiports watch",
			"midi.liken.sh/synthesizers get", "midi.liken.sh/synthesizers list", "midi.liken.sh/synthesizers watch",
			"midi.liken.sh/synthesizers/status patch",
			"midi.liken.sh/midiclocks get", "midi.liken.sh/midiclocks list", "midi.liken.sh/midiclocks watch",
			"midi.liken.sh/midiclocks/status patch",
			"midi.liken.sh/sequencers get", "midi.liken.sh/sequencers list", "midi.liken.sh/sequencers watch",
			"midi.liken.sh/sequencers/status update",
			"/pods get", "/pods list", "/pods watch", "/pods create", "/pods delete",
			"resource.k8s.io/resourceclaims get", "resource.k8s.io/resourceclaims list", "resource.k8s.io/resourceclaims watch",
			"resource.k8s.io/resourceclaims create", "resource.k8s.io/resourceclaims delete", "resource.k8s.io/resourceclaims patch",
			"resource.k8s.io/resourceslices list", "resource.k8s.io/resourceslices watch",
		}},
		{"midi-operator-node", []string{
			"/events create", "/events patch", "/nodes get",
			"midi.liken.sh/midiconnections list", "midi.liken.sh/midiconnections watch",
			"midi.liken.sh/midiclocks get", "midi.liken.sh/midiclocks list", "midi.liken.sh/midiclocks watch",
			"midi.liken.sh/midiclocks/status patch",
			"midi.liken.sh/sequencers get", "midi.liken.sh/sequencers list", "midi.liken.sh/sequencers watch",
			"midi.liken.sh/midiports create", "midi.liken.sh/midiports delete", "midi.liken.sh/midiports get", "midi.liken.sh/midiports list", "midi.liken.sh/midiports watch",
			"midi.liken.sh/midiports/status update",
			"midi.liken.sh/synthesizers get", "midi.liken.sh/synthesizers list", "midi.liken.sh/synthesizers watch",
			"midi.liken.sh/synthesizers/status patch",
			"/pods list", "/pods watch",
			"resource.k8s.io/resourceclaims get",
			"resource.k8s.io/resourceslices create", "resource.k8s.io/resourceslices delete", "resource.k8s.io/resourceslices get",
			"resource.k8s.io/resourceslices list", "resource.k8s.io/resourceslices update", "resource.k8s.io/resourceslices watch",
		}},
	}
	for _, c := range cases {
		t.Run(c.role, func(t *testing.T) {
			role := readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+c.role+"\n")
			var got []string
			for _, rule := range role.Rules {
				for _, verb := range rule.Verbs {
					got = append(got, rule.APIGroups[0]+"/"+rule.Resources[0]+" "+verb)
				}
			}
			slices.Sort(got)
			slices.Sort(c.want)
			expectSame(t, "the ClusterRole allows", got, c.want)
		})
	}
}

// A program that plays along must not take the place of a recording, or
// of anything else.
func TestTheProgramsHaveTheirClasses(t *testing.T) {
	priority := readManifest[schedulingv1.PriorityClass](t, "deploy/priorityclass.yaml", "kind: PriorityClass")
	if priority.Name != programPriority || priority.Value >= 0 || priority.GlobalDefault || *priority.PreemptionPolicy != corev1.PreemptNever {
		t.Errorf("the PriorityClass is %+v, want %s below 0, which preempts nothing", priority, programPriority)
	}
	class := readManifest[resourceapi.DeviceClass](t, "deploy/deviceclass.yaml", "name: "+programClass)
	compiled := newSelectors().compile(class.Spec.Selectors[0].CEL.Expression)
	for driver, want := range map[string]bool{domain: true, "liken.sh": false} {
		if got, _, err := compiled.DeviceMatches(t.Context(), cel.Device{Driver: driver}); err != nil || got != want {
			t.Errorf("the DeviceClass matches a device of %s: %t with the error %v, want %t", driver, got, err, want)
		}
	}
}
