package main

// The images of the solver and outbox pods. Both run the program of frames/,
// and plate-solver beside it.
//
// The image of frames/ has the operator's repository with the suffix -frames,
// and the operator's tag. So the tag of the operator sets the version of both.
// An operator image that is named by a digest alone has no tag, and then a
// variable gives the image.
//
// plate-solver is a component with a version of its own, so deploy/operator.yaml
// sets its image in an environment variable.

import (
	"fmt"
	"os"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const (
	plateSolverImageVariable = "ASTROPHOTOGRAPHY_PLATE_SOLVER_IMAGE"
	framesImageVariable      = "ASTROPHOTOGRAPHY_FRAMES_IMAGE"
)

// podImages are the images of the solver and outbox pods. Both are empty
// when the leader could not find one of them.
type podImages struct {
	frames      string
	plateSolver string
}

// imagesOf returns the images of the solver and outbox pods. The operator
// calls it once, after it becomes the leader, because neither can change
// while the operator's pod runs.
func imagesOf(client *apiclient.Client, namespace, podName string) (podImages, error) {
	plateSolver := os.Getenv(plateSolverImageVariable)
	if plateSolver == "" {
		return podImages{}, fmt.Errorf("%s is not set, and it names the image of plate-solver", plateSolverImageVariable)
	}
	frames := os.Getenv(framesImageVariable)
	if frames == "" {
		own, err := ownImage(client, namespace, podName)
		if err != nil {
			return podImages{}, err
		}
		if frames, err = framesImage(own); err != nil {
			return podImages{}, err
		}
	}
	return podImages{frames: frames, plateSolver: plateSolver}, nil
}

// framesImage returns the image of frames/ that is of the same release as the
// operator's image. A digest after the tag is the one of the operator's image,
// so it's left out. A colon before the last slash is the one of a registry's
// port, and not of a tag.
func framesImage(operator string) (string, error) {
	name, _, _ := strings.Cut(operator, "@")
	colon := strings.LastIndex(name, ":")
	if colon <= strings.LastIndex(name, "/") || colon == len(name)-1 {
		return "", fmt.Errorf("the operator's image %q has no tag, which the image of these pods would share. Set %s on the operator to the image of these pods, or name the operator's image by a tag", operator, framesImageVariable)
	}
	return name[:colon] + "-frames" + name[colon:], nil
}
