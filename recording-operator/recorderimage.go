package main

// The recorder's pods and the archive's Jobs run the image
// recording-operator-recorder, at the tag of the operator's own image. The
// operator reads its image from its pod, so one tag in a kustomization
// sets both, and the operator always runs with the recorder of its own
// release. RECORDER_IMAGE overrides that. A cluster that sets the
// operator's image by digest needs it, because a digest has no tag to copy.

import (
	"fmt"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const (
	recorderImageVariable = "RECORDER_IMAGE"

	// operatorContainer is the name of the container in
	// deploy/operator.yaml that runs this program.
	operatorContainer = "operator"
)

// recorderImage returns the image of the recorder. The operator calls it
// once, because the image of a running pod can't change.
func recorderImage(client *apiclient.Client, namespace, name string) (string, error) {
	if image := os.Getenv(recorderImageVariable); image != "" {
		return image, nil
	}
	own, err := apiclient.Get[corev1.Pod](client, podsPath(namespace)+"/"+name)
	if err != nil {
		return "", fmt.Errorf("reading the operator's pod %s/%s: %w", namespace, name, err)
	}
	for _, container := range own.Spec.Containers {
		if container.Name == operatorContainer {
			return deriveRecorderImage(container.Image)
		}
	}
	return "", fmt.Errorf("the operator's pod %s/%s has no container named %s", namespace, name, operatorContainer)
}

// deriveRecorderImage adds -recorder to the name of the operator's image.
// Only the part after the last slash can have a tag. An @ there marks a
// digest, and a colon before that slash is the port of a registry.
func deriveRecorderImage(reference string) (string, error) {
	name := reference[strings.LastIndex(reference, "/")+1:]
	colon := strings.LastIndex(name, ":")
	if strings.Contains(name, "@") || colon <= 0 || colon == len(name)-1 {
		return "", fmt.Errorf("the operator's image %q has no tag, so set %s to the recorder's image", reference, recorderImageVariable)
	}
	at := len(reference) - len(name) + colon
	return reference[:at] + "-recorder" + reference[at:], nil
}
