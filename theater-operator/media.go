package main

type player = object[struct {
	Power   string    `json:"power"`
	Control selection `json:"control"`
}, struct {
	Control  selection `json:"control"`
	Screen   screen    `json:"screen"`
	Panel    string    `json:"panel"`
	Receiver struct {
		Name  string `json:"name"`
		Input string `json:"input"`
	} `json:"receiver"`
}]
type selection struct {
	Mode               string `json:"mode"`
	Name               string `json:"name"`
	ObservedGeneration int64  `json:"observedGeneration"`
}

type play = object[struct {
	Players []string `json:"players"`
}, struct {
	Phase string `json:"phase"`
}]
type control = object[struct {
	Player ref `json:"playerRef"`
}, struct {
	Player   playerReport `json:"player"`
	Provider *provider    `json:"provider"`
}]
type screen struct {
	Node      string `json:"node"`
	Monitor   string `json:"monitor"`
	PlayClaim string `json:"playClaim"`
	IdleClaim string `json:"idleClaim"`
}

type playerReport struct {
	UID        string `json:"uid"`
	Generation int64  `json:"generation"`
	Session    string `json:"session"`
	Screen     screen `json:"screen"`
	Power      string `json:"power"`
	Activity
}

type Activity struct {
	Active    bool `json:"active"`
	Awake     bool `json:"awake"`
	PowerAsk  ask  `json:"powerAsk"`
	InputAsk  ask  `json:"inputAsk"`
	VolumeAsk ask  `json:"volumeAsk"`
}

type ask struct {
	ID     int64   `json:"id"`
	At     string  `json:"at"`
	Action string  `json:"action"`
	Cause  string  `json:"cause,omitempty"`
	Level  float64 `json:"level,omitempty"`
	Mute   bool    `json:"mute,omitempty"`
}

type provider struct {
	Session       string   `json:"session"`
	Lease         leaseRef `json:"leaseRef"`
	InputSelected bool     `json:"inputSelected"`
	Volume        *level   `json:"volume,omitempty"`
	ScreenAsk     *ask     `json:"screenAsk,omitempty"`
}

type leaseRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Holder    string `json:"holderIdentity"`
}

type level struct {
	Reachable bool    `json:"reachable"`
	Level     float64 `json:"level"`
	Mute      bool    `json:"mute"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
	Step      float64 `json:"step"`
	Indicator string  `json:"indicator"`
}
