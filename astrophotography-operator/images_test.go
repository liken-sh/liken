package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The operator's image comes from the container named operator in its own
// pod, and the image of plate-solver from the variable.
func TestTheImagesOfTheSolverAndWorkerPods(t *testing.T) {
	const own, plateSolver = "ghcr.io/liken-sh/astrophotography-operator:dev", "ghcr.io/liken-sh/plate-solver:dev"
	cases := []struct {
		name      string
		pod       string
		container string
		variable  string
		want      podImages
		fails     bool
	}{
		{"both", operatorPodName, "operator", plateSolver, podImages{operator: own, plateSolver: plateSolver}, false},
		{"no container named operator", operatorPodName, "sidecar", plateSolver, podImages{}, true},
		{"no pod of the operator", "another", "operator", plateSolver, podImages{}, true},
		{"no variable", operatorPodName, "operator", "", podImages{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(plateSolverImageVariable, c.variable)
			synctest.Test(t, func(t *testing.T) {
				api := startFakeAPI(t)
				api.put(podsPath, object(operatorNS, c.pod, nil, map[string]any{"containers": []any{
					map[string]any{"name": c.container, "image": own},
				}}))
				got, err := imagesOf(apiclient.New(apiservertest.Host, api.server.Client(), ""), operatorNS, operatorPodName)
				if got != c.want || (err != nil) != c.fails {
					t.Errorf("imagesOf = %+v, %v, want %+v error %v", got, err, c.want, c.fails)
				}
			})
		})
	}
}
