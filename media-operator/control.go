package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const (
	controlExternal = "External"
	controlLocal    = "Local"
)

type ControlChoice struct {
	Mode string `json:"mode"`
	Name string `json:"name,omitempty"`
}

type ControlStatus struct {
	Mode               string `json:"mode"`
	Name               string `json:"name,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration"`
}

type PlayerControl struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		PlayerRef struct {
			Name string `json:"name"`
		} `json:"playerRef"`
	} `json:"spec"`
	Status struct {
		Player   *PlayerReport   `json:"player,omitempty"`
		Provider *ProviderReport `json:"provider,omitempty"`
	} `json:"status"`
}

type PlayerReport struct {
	UID        string             `json:"uid"`
	Generation int64              `json:"generation"`
	Session    string             `json:"session"`
	Power      string             `json:"power"`
	Awake      bool               `json:"awake"`
	Active     bool               `json:"active"`
	Play       *ControlPlay       `json:"play,omitempty"`
	Screen     *ControlScreen     `json:"screen,omitempty"`
	Sinks      []PlayerSinkStatus `json:"sinks,omitempty"`
	InputAsk   *ControlAction     `json:"inputAsk,omitempty"`
	PowerAsk   *ControlAction     `json:"powerAsk,omitempty"`
	VolumeAsk  *ControlVolumeAsk  `json:"volumeAsk,omitempty"`
}

type ControlPlay struct {
	Name  string `json:"name"`
	UID   string `json:"uid"`
	Phase string `json:"phase"`
}

type ControlScreen struct {
	Node      string `json:"node"`
	Monitor   string `json:"monitor"`
	IdleClaim string `json:"idleClaim,omitempty"`
	PlayClaim string `json:"playClaim,omitempty"`
}

type ControlAction struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	Action string `json:"action"`
	Cause  string `json:"cause,omitempty"`
}

type ControlVolumeAsk struct {
	ID    int64   `json:"id"`
	Level float64 `json:"level"`
	Mute  bool    `json:"mute"`
	At    string  `json:"at"`
}

type ProviderReport struct {
	Session       string           `json:"session"`
	LeaseRef      ProviderLeaseRef `json:"leaseRef"`
	InputSelected bool             `json:"inputSelected"`
	Volume        *ProviderVolume  `json:"volume,omitempty"`
	ScreenAsk     *ControlAction   `json:"screenAsk,omitempty"`
}

type ProviderLeaseRef struct {
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	HolderIdentity string `json:"holderIdentity"`
}

type ProviderVolume struct {
	Reachable bool    `json:"reachable"`
	Level     float64 `json:"level"`
	Mute      bool    `json:"mute"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
	Step      float64 `json:"step"`
	Indicator string  `json:"indicator"`
}

func (p *PlayerControl) GetObjectMeta() informer.Meta { return &p.Metadata }

func controlPath(ns, name string) string { return mediaPrefix + ns + "/playercontrols/" + name }

var controlRule = changeRule[PlayerControl]{
	what: "the PlayerControls",
	mark: func(p PlayerControl) string {
		return identity(p.Metadata) + "|" + strconv.FormatInt(p.Metadata.Generation, 10) + "|" + markOf(p.Status.Provider)
	},
}

// A resumed watch can wake the pass before it delivers changes made
// while disconnected. Record the live versions once so the next
// provider report starts from the latest power, play and screen ask.
func (v *clusterView) refreshControls(client *apiclient.Client) error {
	reopened := v.reopened.Load()
	if reopened <= v.refreshed {
		return nil
	}
	if _, err := memo.ReadList[Play](client, v.plays.Versions, playsPath); err != nil {
		return err
	}
	if _, err := memo.ReadList[Player](client, v.players.Versions, playersPath); err != nil {
		return err
	}
	if _, err := memo.ReadList[PlayerControl](client, v.controls.Versions, collectionPath(controlResource)); err != nil {
		return err
	}
	v.refreshed = reopened
	return nil
}

// The player and provider share one resource version. A report of the
// previous step can race the next one on every repeat of a held key.
func (o *operator) applyControl(control *PlayerControl, b *controlBinding) bool {
	var report *PlayerReport
	if b != nil {
		report = &b.report
	}
	if reflect.DeepEqual(control.Status.Player, report) {
		return true
	}
	err := o.writeControl(control, report)
	if errors.Is(err, apiclient.ErrConflict) && b != nil {
		if next := o.volumeRetry(control, b); next != nil {
			err = o.writeControl(next, report)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "writing PlayerControl %s: %v\n", memo.Key(&control.Metadata), err)
		o.requeueAfter(time.Second)
		return false
	}
	return true
}

func (o *operator) writeControl(control *PlayerControl, report *PlayerReport) error {
	meta := control.Metadata
	body := struct {
		APIVersion string     `json:"apiVersion"`
		Kind       string     `json:"kind"`
		Metadata   ObjectMeta `json:"metadata"`
		Status     struct {
			Player *PlayerReport `json:"player,omitempty"`
		} `json:"status"`
	}{APIVersion: mediaAPIVersion, Kind: "PlayerControl", Metadata: ObjectMeta{Namespace: meta.Namespace, Name: meta.Name, UID: meta.UID, ResourceVersion: meta.ResourceVersion}}
	body.Status.Player = report
	payload, _ := json.Marshal(body)
	path := controlPath(meta.Namespace, meta.Name) + "/status?fieldManager=" + applyFieldManager
	key := namespacedKey(meta.Namespace, meta.Name)
	_, err := memo.Written[PlayerControl](o.view.controls.Versions, key, func() (*PlayerControl, error) {
		answer := &PlayerControl{}
		return answer, o.client.Request(http.MethodPatch, path, applyContentType, payload, answer)
	})
	return err
}
