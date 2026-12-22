package solver

// The operator and the solver are the same binary, but during a rollout
// an old solver can run beside a new operator. These tests pin the JSON
// form of each message so that a change to it fails here.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

func TestTheWireFormOfEachMessage(t *testing.T) {
	cases := []struct {
		name    string
		message any
		want    string
	}{
		{"a question",
			SolveRequest{
				Width: 1280, Height: 1024, Stars: []platesolver.Star{{X: 1.5, Y: 2, Flux: 300}},
				Center: coordinates.Position{RA: 83.822083, Dec: -5.391111}, Radius: 2, ScaleLow: 2.0115, ScaleHigh: 2.4585,
				Time: time.Date(2026, 12, 22, 3, 4, 5, 0, time.UTC),
			},
			`{"width":1280,"height":1024,"stars":[{"x":1.5,"y":2,"flux":300}],"center":{"ra":83.822083,"dec":-5.391111},"radius":2,"scaleLow":2.0115,"scaleHigh":2.4585,"time":"2026-12-22T03:04:05Z"}`},
		{"a solved frame",
			SolveResponse{Solved: true, Center: &coordinates.Position{RA: 83.8, Dec: -5.4}, Scale: 2.2, Rotation: 180, Parity: platesolver.Negative, Matched: 31},
			`{"solved":true,"center":{"ra":83.8,"dec":-5.4},"scale":2.2,"rotation":180,"parity":"negative","matched":31}`},
		{"a frame that ran out of time",
			SolveResponse{Reason: "no match within the limit of 60 seconds", LimitReached: true},
			`{"solved":false,"reason":"no match within the limit of 60 seconds","limitReached":true}`},
		{"a catalog",
			Catalog{Release: "DR4", LimitingMagnitude: 16, Stars: 12000},
			`{"release":"DR4","limitingMagnitude":16,"stars":12000}`},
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
