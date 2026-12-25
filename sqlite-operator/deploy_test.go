package main

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	networking "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	storage "k8s.io/api/storage/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func manifestData(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("deploy/" + name + ".yaml")
	check(t, err)
	return raw
}

func manifest[T any](t *testing.T, name string) T {
	t.Helper()
	var obj T
	check(t, yaml.UnmarshalStrict(manifestData(t, name), &obj))
	return obj
}

func TestNodeDeployment(t *testing.T) {
	ds := manifest[apps.DaemonSet](t, "node")
	equal(t, ds.Name, "sqlite-operator-node")
	equal(t, ds.Spec.MinReadySeconds, int32(30))
	equal(t, ds.Spec.UpdateStrategy.RollingUpdate.MaxUnavailable.String(), "25%")
	spec := ds.Spec.Template.Spec
	equal(t, spec.ServiceAccountName, ds.Name)
	equal(t, spec.PriorityClassName, "system-node-critical")
	equal(t, spec.Tolerations[0].Operator, core.TolerationOpExists)
	equal(t, len(spec.Containers), 3)
	agent, plugin, registrar := spec.Containers[0], spec.Containers[1], spec.Containers[2]
	equal(t, agent.Args[0], "agent")
	equal(t, plugin.Args[0], "plugin")
	equal(t, registrar.Name, "registrar")
	equal(t, *agent.SecurityContext.RunAsUser, int64(0))
	equal(t, *agent.SecurityContext.ReadOnlyRootFilesystem, true)
	equal(t, agent.SecurityContext.Capabilities.Drop[0], core.Capability("ALL"))
	equal(t, *plugin.SecurityContext.Privileged, true)
	equal(t, *agent.SecurityContext.Privileged, false)
	equal(t, *agent.SecurityContext.AllowPrivilegeEscalation, false)
	for _, c := range spec.Containers {
		// A probe that starts a program costs CPU time on every node.
		equal(t, c.ReadinessProbe.HTTPGet != nil, true)
		equal(t, slices.ContainsFunc(c.Ports, func(p core.ContainerPort) bool { return p.Name == c.ReadinessProbe.HTTPGet.Port.String() }), true)
	}
	equal(t, plugin.LivenessProbe.HTTPGet != nil, true)
	// The metrics can be off, and the probe still needs its answer.
	equal(t, agent.ReadinessProbe.HTTPGet.Port.String(), "agent-ready")
	equal(t, agent.Ports[2].Name, "agent-ready")
	equal(t, fmt.Sprintf(":%d", agent.Ports[2].ContainerPort), agentAddress)
	equal(t, agent.Ports[0].Name, "peers")
	equal(t, agent.Ports[0].ContainerPort, int32(8443))
	equal(t, agent.Ports[1].Name, "metrics")
	equal(t, agent.Ports[1].ContainerPort, int32(9200))
	vols := map[string]core.Volume{}
	for _, v := range spec.Volumes {
		vols[v.Name] = v
	}
	equal(t, vols["state"].HostPath.Path, "/var/lib/liken/pod-storage/sqlite")
	equal(t, vols["mounts"].HostPath.Path, "/run/sqlite-operator")
	for _, tc := range []struct {
		container  core.Container
		name, path string
	}{
		{agent, "mounts", "/run/sqlite-operator"}, {plugin, "mounts", "/run/sqlite-operator"}, {agent, "peer-tls", "/run/peer-tls"},
		{agent, "state", "/var/lib/sqlite-operator"}, {plugin, "state", "/var/lib/sqlite-operator"},
	} {
		t.Run(tc.container.Name+tc.name, func(t *testing.T) {
			equal(t, slices.ContainsFunc(tc.container.VolumeMounts, func(v core.VolumeMount) bool { return v.Name == tc.name && v.MountPath == tc.path }), true)
		})
	}
	equal(t, slices.ContainsFunc(registrar.VolumeMounts, func(v core.VolumeMount) bool { return v.Name == "mounts" }), false)
	sources := vols["peer-tls"].Projected.Sources
	equal(t, sources[0].PodCertificate.SignerName, peerSignerName)
	equal(t, sources[0].PodCertificate.KeyType, "ECDSAP384")
	equal(t, sources[0].PodCertificate.CredentialBundlePath, "credentials.pem")
	equal(t, sources[1].ClusterTrustBundle.Path, "ca.pem")
	equal(t, sources[1].ClusterTrustBundle.LabelSelector.MatchLabels["sqlite.liken.sh/peer-ca"], "true")
	equal(t, *sources[0].PodCertificate.MaxExpirationSeconds, int32(7776000))
	equal(t, *sources[1].ClusterTrustBundle.SignerName, peerSignerName)
	service := manifest[core.Service](t, "peers")
	equal(t, service.Name, "sqlite-operator-peers")
	equal(t, service.Spec.Selector["app"], ds.Spec.Template.Labels["app"])
	equal(t, service.Spec.ClusterIP, "None")
	equal(t, service.Spec.PublishNotReadyAddresses, true)
	equal(t, len(service.Spec.Ports), 1)
	equal(t, service.Spec.Ports[0].Port, int32(8443))
	equal(t, service.Spec.Ports[0].Name, "peers")
}

func TestBase(t *testing.T) {
	driver := manifest[storage.CSIDriver](t, "csidriver")
	equal(t, driver.Name, "sqlite.liken.sh")
	equal(t, *driver.Spec.PodInfoOnMount, true)
	equal(t, len(driver.Spec.VolumeLifecycleModes), 1)
	equal(t, driver.Spec.VolumeLifecycleModes[0], storage.VolumeLifecycleEphemeral)
	dep := manifest[apps.Deployment](t, "operator")
	c := dep.Spec.Template.Spec.Containers[0]
	equal(t, c.Name, "operator")
	equal(t, c.Args[0], "operator")
	equal(t, c.Env[0].Name, "POD_NAME")
	equal(t, c.Env[1].Name, "POD_NAMESPACE")
	base := string(manifestData(t, "kustomization"))
	for _, line := range []string{"kind: NamespaceTransformer", "unsetOnly: true", "network-policy.yaml", "admission-policy.yaml",
		"node.yaml", "peers.yaml", "operator.yaml", "rbac.yaml", "signer.yaml", "csidriver.yaml", "databases-crd.yaml", "databasecopies-crd.yaml"} {
		equal(t, strings.Contains(base, line), true)
	}
}

// writesOf lists what a ClusterRole lets its account change.
func writesOf(t *testing.T, name string) string {
	t.Helper()
	var role rbac.ClusterRole
	for _, doc := range bytes.Split(manifestData(t, "rbac"), []byte("\n---\n")) {
		var candidate rbac.ClusterRole
		check(t, yaml.Unmarshal(doc, &candidate))
		if candidate.Kind == "ClusterRole" && candidate.Name == name {
			role = candidate
		}
	}
	equal(t, len(role.Rules) > 0, true)
	var writes []string
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			equal(t, resource == "secrets" || resource == "*", false)
			for _, verb := range rule.Verbs {
				if !slices.Contains([]string{"get", "list", "watch"}, verb) {
					writes = append(writes, resource+"/"+verb)
				}
			}
		}
	}
	slices.Sort(writes)
	return strings.Join(writes, " ")
}

func TestPermissions(t *testing.T) {
	for name, want := range map[string]string{
		nodeAccount: "databasecopies/create databasecopies/status/update events/create events/patch",
		"sqlite-operator": "clustertrustbundles/create clustertrustbundles/delete databasecopies/delete databases/patch databases/status/update " +
			"deployments/create deployments/delete deployments/update events/create events/patch podcertificaterequests/status/update " +
			"poddisruptionbudgets/create poddisruptionbudgets/update pods/eviction/create signers/attest signers/sign",
	} {
		t.Run(name, func(t *testing.T) { equal(t, writesOf(t, name), want) })
	}
}

func TestCertificatePolicies(t *testing.T) {
	docs := bytes.Split(manifestData(t, "signer"), []byte("\n---\n"))
	for i, required := range []string{"system:node:", "sqlite.liken.sh/peer-ca"} {
		var p admission.ValidatingAdmissionPolicy
		check(t, yaml.UnmarshalStrict(docs[2*i], &p))
		equal(t, *p.Spec.FailurePolicy, admission.Fail)
		equal(t, strings.Contains(p.Spec.Validations[0].Expression, required), true)
		var binding admission.ValidatingAdmissionPolicyBinding
		check(t, yaml.UnmarshalStrict(docs[2*i+1], &binding))
		equal(t, binding.Spec.PolicyName, p.Name)
		equal(t, binding.Spec.ValidationActions[0], admission.Deny)
	}
}

// TestTheMonitorsFindTheirPods follows each PodMonitor to a port of its pods.
func TestTheMonitorsFindTheirPods(t *testing.T) {
	node := manifest[apps.DaemonSet](t, "node").Spec.Template
	operator := manifest[apps.Deployment](t, "operator").Spec.Template
	for name, pod := range map[string]core.PodTemplateSpec{"node": node, "operator": operator} {
		t.Run(name, func(t *testing.T) {
			monitor := manifest[struct {
				meta.TypeMeta   `json:",inline"`
				meta.ObjectMeta `json:"metadata"`
				Spec            struct {
					Selector            meta.LabelSelector `json:"selector"`
					PodMetricsEndpoints []struct {
						Port        string `json:"port"`
						Relabelings []any  `json:"relabelings"`
					} `json:"podMetricsEndpoints"`
				} `json:"spec"`
			}](t, "monitoring/podmonitor-"+name)
			equal(t, monitor.Spec.Selector.MatchLabels["app"], pod.Labels["app"])
			ports := pod.Spec.Containers[0].Ports
			i := slices.IndexFunc(ports, func(p core.ContainerPort) bool { return p.Name == monitor.Spec.PodMetricsEndpoints[0].Port })
			equal(t, ports[i].ContainerPort, int32(9200))
			equal(t, slices.Contains(pod.Spec.Containers[0].Env, core.EnvVar{Name: metricsAddress, Value: ":9200"}), true)
		})
	}
}

func TestAgentNetworkPolicy(t *testing.T) {
	policy := manifest[networking.NetworkPolicy](t, "network-policy")
	equal(t, policy.Spec.PodSelector.MatchLabels["app"], nodeAccount)
	equal(t, len(policy.Spec.Ingress), 2)
	peer := policy.Spec.Ingress[0]
	equal(t, peer.From[0].PodSelector.MatchLabels["app"], nodeAccount)
	equal(t, peer.Ports[0].Port.String(), "peers")
	equal(t, policy.Spec.Ingress[1].Ports[0].Port.String(), "metrics")
	equal(t, len(policy.Spec.Ingress[1].From), 0)
}
