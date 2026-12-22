package main

// The images of the solver and worker pods. Both run the operator's own
// image, which the operator reads from its own pod, and the image of
// plate-solver beside it. plate-solver is a component with a version of its
// own, so deploy/operator.yaml sets its image in an environment variable.

import (
	"fmt"
	"os"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const plateSolverImageVariable = "ASTROPHOTOGRAPHY_PLATE_SOLVER_IMAGE"

// podImages are the images of the solver and worker pods. Both are empty
// when the leader could not find one of them.
type podImages struct {
	operator    string
	plateSolver string
}

// imagesOf returns the images of the solver and worker pods. The operator
// calls it once, after it becomes the leader, because neither can change
// while the operator's pod runs.
func imagesOf(client *apiclient.Client, namespace, podName string) (podImages, error) {
	plateSolver := os.Getenv(plateSolverImageVariable)
	if plateSolver == "" {
		return podImages{}, fmt.Errorf("%s is not set, and it names the image of plate-solver", plateSolverImageVariable)
	}
	own, err := ownImage(client, namespace, podName)
	if err != nil {
		return podImages{}, err
	}
	return podImages{operator: own, plateSolver: plateSolver}, nil
}
