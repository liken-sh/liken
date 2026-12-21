package mixer

import (
	"testing"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func reading(name string) *Reading {
	return &Reading{Model: "XR18", Supported: true, Inputs: []studio.MixerInput{{Number: 1, Name: name}}}
}

func TestEqualComparesTheContentOfAReading(t *testing.T) {
	state := State{Reachable: conditions.True, Reading: reading("Kick")}
	cases := []struct {
		name  string
		other State
		want  bool
	}{
		{"the same content", State{Reachable: conditions.True, Reading: reading("Kick")}, true},
		{"another input name", State{Reachable: conditions.True, Reading: reading("Snare")}, false},
		{"unreachable", State{Reachable: conditions.False, Reading: reading("Kick")}, false},
		{"no reading", State{Reachable: conditions.True}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := state.Equal(c.other); got != c.want {
				t.Errorf("Equal = %v, want %v", got, c.want)
			}
		})
	}
}
