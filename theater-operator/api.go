// theater-operator connects a Player to the equipment in one room.
package main

import (
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
)

type Metadata struct {
	Name              string   `json:"name"`
	Namespace         string   `json:"namespace"`
	UID               string   `json:"uid"`
	ResourceVersion   string   `json:"resourceVersion"`
	Generation        int64    `json:"generation"`
	Finalizers        []string `json:"finalizers"`
	DeletionTimestamp string   `json:"deletionTimestamp"`
}

func (m Metadata) GetResourceVersion() string { return m.ResourceVersion }

func (m Metadata) GetName() string { return m.Name }

func (m Metadata) GetNamespace() string { return m.Namespace }

func (m Metadata) key() string { return memo.Key(m) }

func (m Metadata) ref() boundRef { return boundRef{m.Name, m.UID} }

func (m Metadata) live() bool { return m.UID != "" && m.DeletionTimestamp == "" }

type object[S, T any] struct {
	Metadata `json:"metadata"`
	Spec     S `json:"spec"`
	Status   T `json:"status"`
}

func (o *object[S, T]) GetObjectMeta() memo.Meta { return o.Metadata }

type theater = object[theaterSpec, theaterStatus]
type ref struct {
	Name string `json:"name"`
}

type theaterSpec struct {
	Mode       string     `json:"mode"`
	Player     ref        `json:"playerRef"`
	Control    ref        `json:"controlRef"`
	Receiver   ref        `json:"receiverRef"`
	Television ref        `json:"televisionRef"`
	Display    ref        `json:"displayRef"`
	Input      string     `json:"input"`
	Wake       wakeSpec   `json:"wake,omitzero"`
	Volume     volumeSpec `json:"volume"`
}

type wakeSpec struct {
	Strategy      string `json:"strategy,omitempty"`
	SettleSeconds *int   `json:"settleSeconds,omitempty"`
}

type volumeSpec struct {
	Target    string   `json:"target"`
	Max       *float64 `json:"max"`
	Step      float64  `json:"step"`
	Indicator string   `json:"indicator"`
}

type theaterStatus struct {
	ObservedGeneration int64                  `json:"observedGeneration"`
	Conditions         []conditions.Condition `json:"conditions"`
	Binding            binding                `json:"binding,omitzero"`
	Comparison         comparison             `json:"comparison,omitzero"`
	Observed           observations           `json:"observed,omitzero"`
	Commands           map[string]receipt     `json:"commands,omitempty"`
}

type boundRef struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
}

type binding struct {
	Player     boundRef `json:"player"`
	Control    boundRef `json:"control"`
	Receiver   boundRef `json:"receiver"`
	Television boundRef `json:"television,omitzero"`
	Display    boundRef `json:"display,omitzero"`
	Session    string   `json:"session"`
}

type comparison struct {
	Trigger      string `json:"trigger"`
	Legacy       string `json:"legacy,omitempty"`
	Proposed     string `json:"proposed"`
	Verdict      string `json:"verdict,omitempty"`
	LastMismatch string `json:"lastMismatch,omitempty"`
}

type observations struct {
	ReceiverPower   string `json:"receiverPower,omitempty"`
	Input           string `json:"input,omitempty"`
	TelevisionPower string `json:"televisionPower,omitempty"`
	ActiveDisplay   string `json:"activeDisplay,omitempty"`
}

type receipt struct {
	ID        string `json:"id"`
	At        string `json:"at"`
	Power     string `json:"power,omitempty"`
	Input     string `json:"input,omitempty"`
	SoundMode string `json:"soundMode,omitempty"`
	Display   string `json:"display,omitempty"`
	Result    string `json:"result,omitempty"`
	Reason    string `json:"reason,omitempty"`
}
