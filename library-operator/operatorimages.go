package main

// The images the operator stamps into the pods and Jobs it creates
// come from its own pod. The Deployment names the operator image
// once, with a tag, and every companion image is that repository at
// the same tag: library-operator itself for the scanner, and
// library-operator-programs, library-operator-media-browser,
// library-operator-ffmpeg, library-operator-appearances, and
// library-operator-titles beside it.
// So one pin in a kustomization moves every image together, and no
// manifest names a version twice. SCANNER_IMAGE, PROGRAMS_IMAGE,
// BROWSER_IMAGE, FFMPEG_IMAGE, APPEARANCES_IMAGE, and TITLES_IMAGE still win
// when set, for a test or for a cluster whose pod names its image by digest,
// which has no tag to share.

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const (
	// The downward API sets this, so the operator can read the pod it
	// runs in. Nothing else tells a container which pod it is.
	podNameVariable = "POD_NAME"
	// The container this binary runs in. Its image is the reference
	// every companion image derives from.
	operatorContainer = "operator"
)

// The six images the operator stamps into the pods and Jobs it creates, and
// the tag they share. Version feeds liken_build_info, the gauge every process
// in the organization carries, so a cluster's dashboard shows this operator's
// release without a second source for it. It is empty where every image
// variable is set by hand, because a pin with no tag names no release to
// report.
type images struct {
	scanner string
	// The image of programs/, which the Jellyfin pod and its backfill run.
	programs string
	browser  string
	// The image the two file facts run on, which carries ffprobe, ffmpeg, and
	// the VA-API drivers.
	ffmpeg string
	// The image the appearances worker runs on, which carries the
	// appearances tool, OpenVINO, and the face models beside ffmpeg.
	appearances string
	// The image the titles worker runs on, which carries the titles tool,
	// OpenVINO, and the two text models beside ffmpeg.
	titles  string
	version string
}

// operatorImages settles each companion image. A variable that is
// set wins. When every variable is set, the operator reads no pod, so
// a cluster with no downward API can still run it. Otherwise it reads
// its own pod and derives the rest from the operator container's
// image.
func operatorImages(ctx context.Context, client *apiclient.Client, namespace string) (images, error) {
	named := images{
		scanner:     os.Getenv(scannerImageVariable),
		programs:    os.Getenv(programsImageVariable),
		browser:     os.Getenv(browserImageVariable),
		ffmpeg:      os.Getenv(ffmpegImageVariable),
		appearances: os.Getenv(appearancesImageVariable),
		titles:      os.Getenv(titlesImageVariable),
	}
	if named.scanner != "" && named.programs != "" && named.browser != "" && named.ffmpeg != "" &&
		named.appearances != "" && named.titles != "" {
		return named, nil
	}
	name := os.Getenv(podNameVariable)
	if name == "" {
		return images{}, fmt.Errorf("%s is unset; the Deployment must name the operator's pod", podNameVariable)
	}
	pod, err := GetPod(ctx, client, namespace, name)
	if err != nil {
		return images{}, fmt.Errorf("reading pod %s/%s: %w", namespace, name, err)
	}
	reference := containerImage(pod, operatorContainer)
	if reference == "" {
		return images{}, fmt.Errorf("pod %s/%s has no container named %s", namespace, name, operatorContainer)
	}
	derived, err := deriveImages(reference)
	if err != nil {
		return images{}, err
	}
	if named.scanner != "" {
		derived.scanner = named.scanner
	}
	if named.programs != "" {
		derived.programs = named.programs
	}
	if named.browser != "" {
		derived.browser = named.browser
	}
	if named.ffmpeg != "" {
		derived.ffmpeg = named.ffmpeg
	}
	if named.appearances != "" {
		derived.appearances = named.appearances
	}
	if named.titles != "" {
		derived.titles = named.titles
	}
	return derived, nil
}

// containerImage returns the image one container of the pod's spec
// names. The spec holds what the manifest stated; the status holds
// what the kubelet resolved, which can differ.
func containerImage(pod *Pod, name string) string {
	for _, container := range pod.Spec.Containers {
		if container.Name == name {
			return container.Image
		}
	}
	return ""
}

// deriveImages names each companion at the operator's repository and
// tag: the scanner is the operator's own image, and the others take a
// suffix. An image with no tag has no version to share, and the error
// says what to set.
func deriveImages(reference string) (images, error) {
	repository, tag, tagged := splitReference(reference)
	if !tagged {
		return images{}, fmt.Errorf("the operator's image %q has no tag; every companion image takes the tag of this one", reference)
	}
	return images{
		scanner:     reference,
		programs:    repository + "-programs:" + tag,
		browser:     repository + "-media-browser:" + tag,
		ffmpeg:      repository + "-ffmpeg:" + tag,
		appearances: repository + "-appearances:" + tag,
		titles:      repository + "-titles:" + tag,
		version:     tag,
	}, nil
}

// splitReference takes the repository and the tag apart. Only the
// part after the last "/" can hold a tag: a "@" there is a digest,
// which names no tag, and the last ":" there splits the tag off. A
// ":" before that "/" is a registry port, so it never splits.
func splitReference(reference string) (repository, tag string, tagged bool) {
	name := reference[strings.LastIndex(reference, "/")+1:]
	if strings.Contains(name, "@") {
		return "", "", false
	}
	colon := strings.LastIndex(name, ":")
	if colon <= 0 || colon == len(name)-1 {
		return "", "", false
	}
	cut := len(reference) - len(name) + colon
	return reference[:cut], reference[cut+1:], true
}
