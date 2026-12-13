package main

import (
	"testing"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

func TestLocalAPIEndpointByRole(t *testing.T) {
	seed := &cluster.Cluster{}
	seed.Spec.Leaders = []string{"node-1", "node-2", "node-3"}
	const leader = "https://127.0.0.1:6443"
	const follower = "https://127.0.0.1:6444"
	cases := []struct {
		scenario string
		name     string
		facts    *machine.MachineStatus
		want     string
	}{
		{"demoted", "node-3", &machine.MachineStatus{Role: api.RoleFollower}, follower},
		{"promoted", "node-4", &machine.MachineStatus{Role: api.RoleLeader}, leader},
		{"missing facts", "node-1", nil, leader},
		{"missing role", "node-4", &machine.MachineStatus{}, follower},
		{"invalid role", "node-3", &machine.MachineStatus{Role: "unknown"}, leader},
	}
	for _, c := range cases {
		t.Run(c.scenario, func(t *testing.T) {
			if got := localAPIEndpoint(seed, c.name, c.facts); got != c.want {
				t.Errorf("localAPIEndpoint(%s) = %s, want %s", c.name, got, c.want)
			}
		})
	}
}

func TestLocalAPIEndpointWithoutACluster(t *testing.T) {
	facts := &machine.MachineStatus{Role: api.RoleLeader}
	if got := localAPIEndpoint(nil, "node-1", facts); got != "" {
		t.Errorf("localAPIEndpoint with no Cluster = %q, want empty so that a standalone machine uses the environment's endpoint", got)
	}
}
