// Package resourceslice publishes one ResourceSlice per driver and node.
// Each driver defines the devices it advertises and how to compare them.
package resourceslice

import "github.com/liken-sh/liken/kubernetes/memo"

// Path is the cluster-scoped ResourceSlice collection.
const Path = "/apis/resource.k8s.io/v1/resourceslices"

// Slice holds the fields of a ResourceSlice that the device drivers write.
type Slice[D any] struct {
	APIVersion string  `json:"apiVersion"`
	Kind       string  `json:"kind"`
	Metadata   Meta    `json:"metadata"`
	Spec       Spec[D] `json:"spec"`
}

type Meta struct {
	Name            string           `json:"name"`
	ResourceVersion string           `json:"resourceVersion,omitempty"`
	OwnerReferences []OwnerReference `json:"ownerReferences,omitempty"`
}

func (s *Slice[D]) GetObjectMeta() memo.Meta { return &s.Metadata }
func (m *Meta) GetName() string              { return m.Name }
func (m *Meta) GetNamespace() string         { return "" }
func (m *Meta) GetResourceVersion() string   { return m.ResourceVersion }

// OwnerReference identifies the Node by UID so a Node registered again
// with the same name does not keep its predecessor's slice.
type OwnerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
}

type Spec[D any] struct {
	Driver   string `json:"driver"`
	Pool     Pool   `json:"pool"`
	NodeName string `json:"nodeName,omitempty"`
	Devices  []D    `json:"devices,omitempty"`
}

type Pool struct {
	Name               string `json:"name"`
	Generation         int64  `json:"generation"`
	ResourceSliceCount int64  `json:"resourceSliceCount"`
}
