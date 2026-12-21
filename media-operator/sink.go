package main

import (
	"encoding/json"
	"math"
	"net/http"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const (
	sinkAPIVersion = "audio.liken.sh/v1alpha1"
	sinksPath      = "/apis/audio.liken.sh/v1alpha1/sinks"
)

// Sink declares only the fields this operator reads.
type Sink struct {
	APIVersion string     `json:"apiVersion,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Metadata   ObjectMeta `json:"metadata"`
	Spec       SinkSpec   `json:"spec"`
	Status     SinkStatus `json:"status"`
}

type SinkSpec struct {
	Volume SinkVolume `json:"volume,omitempty"`
}

type SinkVolume struct {
	Max int `json:"max,omitempty"`
}

// Passthrough lists the encoded formats that the sink accepts, by
// PipeWire's IEC958 codec names, such as AC3 and TrueHD (passthrough.go).
type SinkStatus struct {
	Commands    SinkCommands `json:"commands,omitempty"`
	Observed    SinkObserved `json:"observed"`
	Passthrough []string     `json:"passthrough,omitempty"`
}

type SinkCommands struct {
	Volume *VolumeAsk `json:"volume,omitempty"`
}

func (s Sink) maximum() float64 {
	if s.Spec.Volume.Max == 0 {
		return 100
	}
	return float64(s.Spec.Volume.Max)
}

// A command can precede Audio's report by several presses. Only use
// it to recognize a change of client once both settings agree.
func (s Sink) matchedVolumeAt() string {
	command := s.Status.Commands.Volume
	observed := s.Status.Observed
	if command == nil || observed.Volume == nil || observed.Mute == nil ||
		min(command.Level, s.maximum()) != float64(*observed.Volume) || command.Mute != *observed.Mute {
		return ""
	}
	return command.At
}

// SinkObserved is the volume and mute state the sink last reported.
type SinkObserved struct {
	Volume *int  `json:"volume,omitempty"`
	Mute   *bool `json:"mute,omitempty"`
}

// A client can take over after another client muted the sink. Send
// the whole command, including mute when it is false, so the merge
// patch never carries a field over from the preceding command.
func patchSinkVolume(c *apiclient.Client, name string, ask VolumeAsk) error {
	ask.Level = math.Round(ask.Level)
	body, err := json.Marshal(map[string]any{
		"status": map[string]any{"commands": SinkCommands{Volume: &ask}},
	})
	if err != nil {
		return err
	}
	return c.Request(http.MethodPatch, sinksPath+"/"+name+"/status", mergePatchType, body, nil)
}
