package main

// The fields of a Job, a pod, and a PersistentVolumeClaim that the
// operator reads and writes. informer.Convert decodes these types from
// the watch caches and drops every field not declared here without an
// error, so a field that the operator reads must be added here first.

import (
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

type objectMeta struct {
	observatory.ObjectMeta `json:",inline"`
	OwnerReferences        []ownerReference `json:"ownerReferences,omitempty"`
}

type ownerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller,omitempty"`
}

// ownedBy reports whether the object has an owner reference with this UID.
func (m objectMeta) ownedBy(uid string) bool {
	for _, owner := range m.OwnerReferences {
		if owner.UID == uid {
			return true
		}
	}
	return false
}

type jobObject struct {
	APIVersion string     `json:"apiVersion"`
	Kind       string     `json:"kind"`
	Metadata   objectMeta `json:"metadata"`
	Spec       jobSpec    `json:"spec"`
	Status     jobStatus  `json:"status,omitzero"`
}

// GetObjectMeta lets memo record the promotion Jobs that the loop
// creates.
func (j *jobObject) GetObjectMeta() memo.Meta { return &j.Metadata.ObjectMeta }

type jobSpec struct {
	BackoffLimit            int32             `json:"backoffLimit"`
	ActiveDeadlineSeconds   int64             `json:"activeDeadlineSeconds"`
	TTLSecondsAfterFinished int32             `json:"ttlSecondsAfterFinished"`
	PodFailurePolicy        *podFailurePolicy `json:"podFailurePolicy,omitempty"`
	Template                podTemplate       `json:"template"`
}

type podFailurePolicy struct {
	Rules []podFailurePolicyRule `json:"rules"`
}

type podFailurePolicyRule struct {
	Action          string              `json:"action"`
	OnPodConditions []podConditionMatch `json:"onPodConditions"`
}

type podConditionMatch struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

type jobStatus struct {
	Conditions []objectCondition `json:"conditions,omitempty"`
}

// objectCondition is a condition of a built-in kind.
type objectCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// condition returns the condition with this type and status, and false
// when the list has none.
func condition(list []objectCondition, conditionType, status string) (objectCondition, bool) {
	for _, c := range list {
		if c.Type == conditionType && c.Status == status {
			return c, true
		}
	}
	return objectCondition{}, false
}

type podTemplate struct {
	Metadata objectMeta `json:"metadata"`
	Spec     podSpec    `json:"spec"`
}

type podSpec struct {
	RestartPolicy                 string       `json:"restartPolicy,omitempty"`
	TerminationGracePeriodSeconds *int64       `json:"terminationGracePeriodSeconds,omitempty"`
	EnableServiceLinks            *bool        `json:"enableServiceLinks,omitempty"`
	AutomountServiceAccountToken  *bool        `json:"automountServiceAccountToken,omitempty"`
	SecurityContext               *podSecurity `json:"securityContext,omitempty"`
	InitContainers                []container  `json:"initContainers,omitempty"`
	Containers                    []container  `json:"containers"`
	Volumes                       []volume     `json:"volumes,omitempty"`
}

type podSecurity struct {
	RunAsUser           int64           `json:"runAsUser"`
	RunAsGroup          int64           `json:"runAsGroup"`
	RunAsNonRoot        bool            `json:"runAsNonRoot"`
	FSGroup             int64           `json:"fsGroup,omitempty"`
	FSGroupChangePolicy string          `json:"fsGroupChangePolicy,omitempty"`
	SeccompProfile      *seccompProfile `json:"seccompProfile,omitempty"`
}

type seccompProfile struct {
	Type string `json:"type"`
}

type container struct {
	Name            string             `json:"name"`
	Image           string             `json:"image"`
	Args            []string           `json:"args,omitempty"`
	Ports           []containerPort    `json:"ports,omitempty"`
	VolumeMounts    []volumeMount      `json:"volumeMounts,omitempty"`
	SecurityContext *containerSecurity `json:"securityContext,omitempty"`
	StartupProbe    *probe             `json:"startupProbe,omitempty"`
	ReadinessProbe  *probe             `json:"readinessProbe,omitempty"`
	Resources       *resources         `json:"resources,omitempty"`
	// RestartPolicy is Always on a native sidecar, an init container that
	// keeps running.
	RestartPolicy            string `json:"restartPolicy,omitempty"`
	TerminationMessagePolicy string `json:"terminationMessagePolicy,omitempty"`
}

type containerSecurity struct {
	AllowPrivilegeEscalation bool          `json:"allowPrivilegeEscalation"`
	ReadOnlyRootFilesystem   bool          `json:"readOnlyRootFilesystem"`
	Capabilities             *capabilities `json:"capabilities,omitempty"`
}

type capabilities struct {
	Drop []string `json:"drop"`
}

type resources struct {
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

type volumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

type volume struct {
	Name                  string     `json:"name"`
	PersistentVolumeClaim *claimName `json:"persistentVolumeClaim,omitempty"`
	EmptyDir              *emptyDir  `json:"emptyDir,omitempty"`
	// Image mounts the files of an image, read-only.
	Image *imageVolume `json:"image,omitempty"`
}

type imageVolume struct {
	Reference string `json:"reference"`
}

type claimName struct {
	ClaimName string `json:"claimName"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

type podObject struct {
	Metadata objectMeta `json:"metadata"`
	Spec     podSpec    `json:"spec"`
	Status   podStatus  `json:"status,omitzero"`
}

type podStatus struct {
	Conditions            []objectCondition `json:"conditions,omitempty"`
	PodIP                 string            `json:"podIP,omitempty"`
	InitContainerStatuses []containerStatus `json:"initContainerStatuses,omitempty"`
	ContainerStatuses     []containerStatus `json:"containerStatuses,omitempty"`
}

type containerStatus struct {
	Name  string         `json:"name"`
	State containerState `json:"state"`
	// LastState is how the container last ended, while it waits for its
	// next start.
	LastState containerState `json:"lastState,omitzero"`
}

type containerState struct {
	Waiting    *waiting    `json:"waiting,omitempty"`
	Terminated *terminated `json:"terminated,omitempty"`
}

type waiting struct {
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type terminated struct {
	ExitCode int32  `json:"exitCode"`
	Reason   string `json:"reason,omitempty"`
	Message  string `json:"message,omitempty"`
}

type claimObject struct {
	Metadata objectMeta `json:"metadata"`
}
