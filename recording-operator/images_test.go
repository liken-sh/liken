package main

import (
	"fmt"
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
				got, err := findImages(operatorPodWith(t, operatorContainer, c.own), operatorNS, operatorPodName)
				if got.recorder != c.want {
					t.Errorf("got %q, want %q", got.recorder, c.want)
				}
				if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
					t.Errorf("got the error %v, want one that contains %q", err, c.err)
				}
			})
		})
	}
}

// A cluster that set RECORDER_IMAGE before there was a screen has to keep
// recording after the upgrade.
func TestTheScreensImage(t *testing.T) {
	const digest = "ghcr.io/liken-sh/recording-operator@sha256:0a1b"
	cases := []struct{ name, variable, own, want, problem string }{
		{"the operator's tag", "", "ghcr.io/liken-sh/recording-operator:2026.12.21", "ghcr.io/liken-sh/recording-operator-screen:2026.12.21", ""},
		{"a digest", "", digest, "", screenImageVariable},
		{"the variable", "example.com/screen@sha256:0a1b", digest, "example.com/screen@sha256:0a1b", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(recorderImageVariable, "example.com/recorder@sha256:0a1b")
			t.Setenv(screenImageVariable, c.variable)
			synctest.Test(t, func(t *testing.T) {
				got, err := findImages(operatorPodWith(t, operatorContainer, c.own), operatorNS, operatorPodName)
				if err != nil {
					t.Fatalf("finding the images: %v", err)
				}
				if got.splitter != strings.Replace(c.own, "operator:", "operator-splitter:", 1) && got.splitterProblem == nil {
					t.Errorf("got the splitter %q and no problem, want the operator's tag or why there is none", got.splitter)
				}
				if got.control != strings.Replace(c.own, "operator:", "operator-control:", 1) && !strings.Contains(fmt.Sprint(got.controlProblem), controlImageVariable) {
					t.Errorf("got the image %q of control and the problem %v, want the operator's tag or a problem that names %s", got.control, got.controlProblem, controlImageVariable)
				}
				if got.screen != c.want || got.own != c.own {
					t.Errorf("got the screen %q and the operator's image %q, want %q and %q", got.screen, got.own, c.want, c.own)
				}
				if problem := fmt.Sprint(got.screenProblem); c.problem != "" && !strings.Contains(problem, c.problem) || c.problem == "" && got.screenProblem != nil {
					t.Errorf("the problem is %v, want one with %q", got.screenProblem, c.problem)
				}
			})
		})
	}
}

func TestThePodHasNoOperatorContainer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		if _, err := findImages(operatorPodWith(t, "sidecar", "example.com/sidecar:1"), operatorNS, operatorPodName); err == nil {
			t.Error("got no error for a pod without the operator's container")
		}
		if _, err := findImages(operatorPodWith(t, operatorContainer, "example.com/x:1"), operatorNS, "gone"); err == nil {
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
