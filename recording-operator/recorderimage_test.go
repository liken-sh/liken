package main

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestTheRecordersImage(t *testing.T) {
	cases := []struct{ name, variable, own, want, err string }{
		{"the operator's tag", "", "ghcr.io/liken-sh/recording-operator:2026.12.21", "ghcr.io/liken-sh/recording-operator-recorder:2026.12.21", ""},
		{"a registry with a port", "", "registry.example.com:5000/recording-operator:dev", "registry.example.com:5000/recording-operator-recorder:dev", ""},
		{"no tag", "", "registry.example.com:5000/recording-operator", "", "has no tag"},
		{"a digest", "", "ghcr.io/liken-sh/recording-operator@sha256:0a1b", "", recorderImageVariable},
		{"the variable", "example.com/recorder@sha256:0a1b", "ghcr.io/liken-sh/recording-operator@sha256:0a1b", "example.com/recorder@sha256:0a1b", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(recorderImageVariable, c.variable)
			synctest.Test(t, func(t *testing.T) {
				got, err := recorderImage(operatorPodWith(t, operatorContainer, c.own), operatorNS, operatorPodName)
				if got != c.want {
					t.Errorf("got %q, want %q", got, c.want)
				}
				if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
					t.Errorf("got the error %v, want one that contains %q", err, c.err)
				}
			})
		})
	}
}

func TestThePodHasNoOperatorContainer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if _, err := recorderImage(operatorPodWith(t, "sidecar", "example.com/sidecar:1"), operatorNS, operatorPodName); err == nil {
			t.Error("got no error for a pod without the operator's container")
		}
		if _, err := recorderImage(operatorPodWith(t, operatorContainer, "example.com/x:1"), operatorNS, "gone"); err == nil {
			t.Error("got no error for a pod that doesn't exist")
		}
	})
}

// operatorPodWith returns a client of an API server that has the operator's
// own pod.
func operatorPodWith(t *testing.T, container, image string) *apiclient.Client {
	t.Helper()
	api := startFakeAPI(t)
	api.put(podsKind, object{
		"metadata": object{"name": operatorPodName, "namespace": operatorNS},
		"spec":     object{"containers": []any{object{"name": container, "image": image}}},
	})
	return apiclient.New(apiservertest.Host, api.server.Client(), "")
}
