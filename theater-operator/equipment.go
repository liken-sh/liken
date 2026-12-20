package main

import "github.com/liken-sh/liken/kubernetes/conditions"

type receiver = object[struct {
	ControlMode string     `json:"controlMode"`
	Volume      volumeSpec `json:"volume"`
	Inputs      []input    `json:"inputs"`
}, struct {
	Device
	Session      *legacySession `json:"session"`
	Capabilities struct {
		Standby bool `json:"standby"`
		Volume  struct {
			Min  float64 `json:"min"`
			Max  float64 `json:"max"`
			Step float64 `json:"step"`
		} `json:"volume"`
	} `json:"capabilities"`
	Zones struct {
		Main zone `json:"main"`
	} `json:"zones"`
}]
type input struct {
	Name      string `json:"name"`
	Machine   string `json:"machine"`
	Monitor   string `json:"monitor"`
	SoundMode string `json:"soundMode"`
}

type legacySession struct {
	Player string `json:"player"`
	Input  string `json:"input"`
	Activity
}

type zone struct {
	Power     string `json:"power"`
	Input     string `json:"input"`
	Volume    string `json:"volume"`
	VolumeMax string `json:"volumeMax"`
	Mute      bool   `json:"mute"`
}

type television = object[struct {
	ControlMode string `json:"controlMode"`
}, struct {
	Device
	Power         string             `json:"power"`
	ActiveDisplay string             `json:"activeDisplay"`
	Displays      []ref              `json:"displays"`
	Sources       map[string]source  `json:"sources"`
	Requests      map[string]request `json:"requests"`
	Session       *struct {
		Player      string `json:"player"`
		Display     string `json:"display"`
		Awake       bool   `json:"awake"`
		WokeAt      string `json:"wokeAt"`
		ShowAt      string `json:"showAt"`
		StandbyAt   string `json:"standbyAt"`
		PowerReadAt string `json:"powerReadAt"`
	} `json:"session"`
}]
type Device struct {
	ControlMode string                 `json:"controlMode"`
	Conditions  []conditions.Condition `json:"conditions"`
	Commands    map[string]receipt     `json:"commands"`
	Results     map[string]receipt     `json:"results"`
}

func (d Device) condition(name string) conditions.Condition {
	c, _ := conditions.Find(d.Conditions, name)
	return c
}

func (d Device) reachable() bool { return d.condition("Reachable").Status == conditions.True }

func (d Device) direct(mode string, generation int64) bool {
	c := d.condition("ControlReady")
	return mode == "Direct" && d.ControlMode == "Direct" && c.Status == conditions.True && c.ObservedGeneration == generation
}

type source struct {
	Ready bool   `json:"ready"`
	Claim string `json:"claim,omitempty"`
}

type request struct {
	ID     string `json:"id"`
	At     string `json:"at"`
	Cause  string `json:"cause"`
	Action string `json:"action"`
}

type display = object[struct{}, struct {
	Node     string `json:"node"`
	Surfaces []struct {
		Claim  string `json:"claim,omitempty"`
		Region string `json:"region"`
	} `json:"surfaces"`
}]
