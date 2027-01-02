package outbox

// The operator and the outbox pod are the same binary, but during a rollout
// an old outbox pod can run beside a new operator. These tests pin the JSON
// form of each message so that a change to it fails here.

import (
	"encoding/json"
	"testing"

	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

func TestTheWireFormOfEachMessage(t *testing.T) {
	width := 2.7
	cases := []struct {
		name    string
		message any
		want    string
	}{
		{"an extraction of a centering frame",
			ExtractRequest{Frame: "east-main/east-tonight/_centering/0199d3a0-0000-7000-8000-000000000001.fits"},
			`{"frame":"east-main/east-tonight/_centering/0199d3a0-0000-7000-8000-000000000001.fits"}`},
		{"the stars of a frame",
			ExtractResponse{Width: 1280, Height: 1024, Found: 212, Stars: []platesolver.Star{{X: 1.5, Y: 2, Flux: 300}}, MedianFWHM: &width},
			`{"width":1280,"height":1024,"found":212,"stars":[{"x":1.5,"y":2,"flux":300}],"medianFWHM":2.7}`},
		{"a frame whose stars have no width",
			ExtractResponse{Width: 1280, Height: 1024, Stars: []platesolver.Star{}},
			`{"width":1280,"height":1024,"found":0,"stars":[]}`},
		{"the outbox",
			ContentsResponse{FreeBytes: 1073741824, Frames: []string{"east-main/east-tonight/m42/M42_0001.fits"}},
			`{"freeBytes":1073741824,"frames":["east-main/east-tonight/m42/M42_0001.fits"]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.message)
			if err != nil || string(raw) != c.want {
				t.Errorf("the message encodes as\n%s, %v\nwant\n%s", raw, err, c.want)
			}
		})
	}
}
