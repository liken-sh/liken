package main

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The image of frames/ comes from the image of the container named operator
// in the operator's own pod, and the image of plate-solver from its variable.
func TestTheImagesOfTheSolverAndOutboxPods(t *testing.T) {
	const own, plateSolver = "ghcr.io/liken-sh/astrophotography-operator:dev", "ghcr.io/liken-sh/plate-solver:dev"
	const byDigest, mirrored = "ghcr.io/liken-sh/astrophotography-operator@sha256:c0ffee", "registry.lab/frames@sha256:c0ffee"
	derived := podImages{frames: "ghcr.io/liken-sh/astrophotography-operator-frames:dev", plateSolver: plateSolver}
	cases := []struct {
		name        string
		pod         string
		container   string
		image       string
		plateSolver string
		frames      string
		want        podImages
		fails       bool
	}{
		{"both", operatorPodName, "operator", own, plateSolver, "", derived, false},
		{"no container named operator", operatorPodName, "sidecar", own, plateSolver, "", podImages{}, true},
		{"no pod of the operator", "another", "operator", own, plateSolver, "", podImages{}, true},
		{"no variable of plate-solver", operatorPodName, "operator", own, "", "", podImages{}, true},
		{"an operator by digest", operatorPodName, "operator", byDigest, plateSolver, "", podImages{}, true},
		{"an operator by digest, and a variable", operatorPodName, "operator", byDigest, plateSolver, mirrored, podImages{frames: mirrored, plateSolver: plateSolver}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(plateSolverImageVariable, c.plateSolver)
			t.Setenv(framesImageVariable, c.frames)
			synctest.Test(t, func(t *testing.T) {
				api := startFakeAPI(t)
				api.put(podsPath, object(operatorNS, c.pod, nil, map[string]any{"containers": []any{
					map[string]any{"name": c.container, "image": c.image},
				}}))
				got, err := imagesOf(apiclient.New(apiservertest.Host, api.server.Client(), ""), operatorNS, operatorPodName)
				if got != c.want || (err != nil) != c.fails {
					t.Errorf("imagesOf = %+v, %v, want %+v error %v", got, err, c.want, c.fails)
				}
			})
		})
	}
}

func TestTheImageOfFramesHasTheOperatorsTag(t *testing.T) {
	cases := []struct{ operator, want string }{
		{"ghcr.io/liken-sh/astrophotography-operator:2026.12.27-001", "ghcr.io/liken-sh/astrophotography-operator-frames:2026.12.27-001"},
		{"registry.lab:5000/astrophotography-operator:dev", "registry.lab:5000/astrophotography-operator-frames:dev"},
		{"registry.lab:5000/astrophotography-operator", ""},
		{"ghcr.io/liken-sh/astrophotography-operator:", ""},
		{"ghcr.io/liken-sh/astrophotography-operator:dev@sha256:c0ffee", "ghcr.io/liken-sh/astrophotography-operator-frames:dev"},
		{"registry.lab:5000/astrophotography-operator:dev@sha256:c0ffee", "registry.lab:5000/astrophotography-operator-frames:dev"},
		{"ghcr.io/liken-sh/astrophotography-operator@sha256:c0ffee", ""},
		{"registry.lab:5000/astrophotography-operator@sha256:c0ffee", ""},
	}
	for _, c := range cases {
		got, err := framesImage(c.operator)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("framesImage(%q) = %q, %v, want %q", c.operator, got, err, c.want)
		}
		if err != nil && !strings.Contains(err.Error(), framesImageVariable) {
			t.Errorf("framesImage(%q) = %v, want an error that names %s", c.operator, err, framesImageVariable)
		}
	}
}
