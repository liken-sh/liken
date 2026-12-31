package main

// The operator starts pods from five images, and all of them have to be
// of its own release. It reads its image from its pod. The recorder's
// pods, the archive's Jobs, the screens with their control, the splitters, and
// the container follow-clock of a conductor run images beside it at the same tag,
// so one tag in a kustomization sets all of them. RECORDER_IMAGE, SCREEN_IMAGE,
// SPLITTER_IMAGE, and CONTROL_IMAGE override that. A cluster
// that sets the operator's image by digest needs them, because a digest has
// no tag to copy.

import (
	"fmt"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const (
	recorderImageVariable = "RECORDER_IMAGE"
	screenImageVariable   = "SCREEN_IMAGE"
	splitterImageVariable = "SPLITTER_IMAGE"
	controlImageVariable  = "CONTROL_IMAGE"

	// operatorContainer is the name of the container in
	// deploy/operator.yaml that runs this program.
	operatorContainer = "operator"
)

// images are the images of the pods that the operator creates.
type images struct {
	// own is the operator's image. The names of the others come from it.
	own string
	// recorder is also the one of the player, the tuner, and the chord finder.
	recorder string
	screen   string
	// screenProblem is why screen is empty. It only keeps the screens from
	// starting, so that a cluster that sets RECORDER_IMAGE alone keeps
	// recording.
	screenProblem error

	// splitter takes the parts out of a song, and splitterProblem is why it
	// is empty.
	splitter        string
	splitterProblem error

	// control has the programs of a studio that talk to the API server, and
	// controlProblem is why it is empty. Without it, no screen and no clock can
	// start.
	control        string
	controlProblem error
}

// findImages reads the operator's own pod. The operator calls it once,
// because the image of a running pod can't change.
func findImages(client *apiclient.Client, namespace, name string) (images, error) {
	pod, err := apiclient.Get[corev1.Pod](client, podsPath(namespace)+"/"+name)
	if err != nil {
		return images{}, fmt.Errorf("reading the operator's pod %s/%s: %w", namespace, name, err)
	}
	found := images{}
	for _, container := range pod.Spec.Containers {
		if container.Name == operatorContainer {
			found.own = container.Image
		}
	}
	if found.own == "" {
		return images{}, fmt.Errorf("the operator's pod %s/%s has no container named %s", namespace, name, operatorContainer)
	}
	if found.recorder, err = imageBeside(found.own, "recorder", recorderImageVariable); err != nil {
		return images{}, err
	}
	found.screen, found.screenProblem = imageBeside(found.own, "screen", screenImageVariable)
	found.splitter, found.splitterProblem = imageBeside(found.own, "splitter", splitterImageVariable)
	found.control, found.controlProblem = imageBeside(found.own, "control", controlImageVariable)
	return found, nil
}

// imageBeside returns the value of the variable, or the operator's image
// with a suffix after its name. Only the part after the last slash can have
// a tag. An @ there marks a digest, and a colon before that slash is the
// port of a registry.
func imageBeside(own, suffix, variable string) (string, error) {
	if image := os.Getenv(variable); image != "" {
		return image, nil
	}
	name := own[strings.LastIndex(own, "/")+1:]
	colon := strings.LastIndex(name, ":")
	if strings.Contains(name, "@") || colon <= 0 || colon == len(name)-1 {
		return "", fmt.Errorf("the operator's image %q has no tag, so set %s to the image of the %s", own, variable, suffix)
	}
	at := len(own) - len(name) + colon
	return own[:at] + "-" + suffix + own[at:], nil
}
