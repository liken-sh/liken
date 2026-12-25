package main

import (
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

func keeperPod(d *sqlite.Database, plan keeperPlan, image string, labels map[string]string) core.PodTemplateSpec {
	affinity := &core.Affinity{PodAntiAffinity: &core.PodAntiAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: []core.PodAffinityTerm{{
			// Only the same placement. A new selector can match the nodes
			// that the previous keepers are on.
			LabelSelector: &meta.LabelSelector{MatchLabels: labels}, TopologyKey: core.LabelHostname,
		}},
	}}
	// Each expression in a LabelSelector is ANDed. Separate selector
	// terms here would instead tell the scheduler to OR them.
	if len(plan.selector.MatchExpressions) > 0 {
		var requirements []core.NodeSelectorRequirement
		for _, r := range plan.selector.MatchExpressions {
			requirements = append(requirements, core.NodeSelectorRequirement{Key: r.Key, Operator: core.NodeSelectorOperator(r.Operator), Values: r.Values})
		}
		affinity.NodeAffinity = &core.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &core.NodeSelector{
				NodeSelectorTerms: []core.NodeSelectorTerm{{MatchExpressions: requirements}},
			},
		}
	}
	toleration := func(key string) core.Toleration {
		return core.Toleration{Key: key, Operator: core.TolerationOpExists, Effect: core.TaintEffectNoExecute, TolerationSeconds: new(int64(1800))}
	}
	// When two tolerations match one taint, the shorter time counts, so a
	// blanket toleration does not keep a keeper on a dead node forever.
	tolerations := append([]core.Toleration{toleration(core.TaintNodeUnreachable), toleration(core.TaintNodeNotReady)}, d.Spec.Durable.Tolerations...)
	return core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{
		NodeSelector: plan.selector.MatchLabels, Affinity: affinity,
		Tolerations:                   tolerations,
		AutomountServiceAccountToken:  new(false),
		RestartPolicy:                 core.RestartPolicyAlways,
		DNSPolicy:                     core.DNSClusterFirst,
		SchedulerName:                 core.DefaultSchedulerName,
		TerminationGracePeriodSeconds: new(int64(30)), SecurityContext: &core.PodSecurityContext{},
		Volumes: []core.Volume{{Name: "copy", VolumeSource: core.VolumeSource{CSI: &core.CSIVolumeSource{
			Driver: sqlite.Group, VolumeAttributes: map[string]string{"database": d.Name},
		}}}},
		Containers: []core.Container{{
			Name: "keeper", Image: image, ImagePullPolicy: core.PullIfNotPresent, Args: []string{"keeper"},
			TerminationMessagePath: core.TerminationMessagePathDefault, TerminationMessagePolicy: core.TerminationMessageReadFile,
			Ports:        []core.ContainerPort{{Name: "ready", ContainerPort: keeperPort, Protocol: core.ProtocolTCP}},
			VolumeMounts: []core.VolumeMount{{Name: "copy", MountPath: keeperMount}},
			SecurityContext: &core.SecurityContext{
				RunAsNonRoot: new(true), RunAsUser: new(int64(65534)),
				AllowPrivilegeEscalation: new(false), ReadOnlyRootFilesystem: new(true),
				Capabilities:   &core.Capabilities{Drop: []core.Capability{"ALL"}},
				SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault},
			},
			ReadinessProbe: &core.Probe{
				ProbeHandler: core.ProbeHandler{HTTPGet: &core.HTTPGetAction{Path: "/ready", Port: intstr.FromInt32(keeperPort), Scheme: core.URISchemeHTTP}},
				// A probe before the keeper listens posts a Warning.
				InitialDelaySeconds: 2, TimeoutSeconds: 4, PeriodSeconds: 5, SuccessThreshold: 1, FailureThreshold: 1},
		}},
	}}
}

func keeperDeployment(d *sqlite.Database, p keeperPlan, image string) apps.Deployment {
	labels := map[string]string{keeperLabel: string(d.UID), placementLabel: p.id}
	return apps.Deployment{
		TypeMeta:   meta.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: childMeta(d, "sqlite-keeper-"+p.id),
		Spec: apps.DeploymentSpec{
			Replicas: &p.count, Selector: &meta.LabelSelector{MatchLabels: labels},
			Template:             keeperPod(d, p, image, labels),
			RevisionHistoryLimit: new(int32(10)), ProgressDeadlineSeconds: new(int32(600)),
			Strategy: apps.DeploymentStrategy{Type: apps.RollingUpdateDeploymentStrategyType, RollingUpdate: &apps.RollingUpdateDeployment{
				MaxSurge: new(intstr.FromInt32(0)), MaxUnavailable: new(intstr.FromInt32(1)),
			}},
		},
	}
}
