// Package sqlite has the Go types of the API group sqlite.liken.sh.
package sqlite

import (
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const (
	Group             = "sqlite.liken.sh"
	APIVersion        = Group + "/v1alpha1"
	SchemaAccepted    = "SchemaAccepted"
	InsufficientNodes = "InsufficientNodes"
	EvictionSafe      = "EvictionSafe"
	Ready             = "Ready"
)

type Condition = conditions.Condition

type Database struct {
	meta.TypeMeta   `json:",inline"`
	meta.ObjectMeta `json:"metadata"`
	Spec            DatabaseSpec   `json:"spec"`
	Status          DatabaseStatus `json:"status,omitzero"`
}

func (d *Database) GetObjectMeta() memo.Meta { return &d.ObjectMeta }

type DatabaseSpec struct {
	Schema  string  `json:"schema"`
	Durable Durable `json:"durable,omitempty"`
	// PageSize is how many bytes a page of each file has. The CRD gives it a default.
	PageSize int32 `json:"pageSize,omitempty"`
}

type Durable struct {
	Copies       int32               `json:"copies,omitempty"`
	NodeSelector *meta.LabelSelector `json:"nodeSelector,omitempty"`
	Tolerations  []core.Toleration   `json:"tolerations,omitempty"`
}

type DatabaseStatus struct {
	Schema             string      `json:"schema,omitempty"`
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
	ReadyKeepers       int32       `json:"readyKeepers"`
	Conditions         []Condition `json:"conditions,omitempty"`
}
