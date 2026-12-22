package main

// The Ready condition of a Solver. Most of a Solver's faults are in its
// catalog, which the kubelet mounts from an image. The kubelet reports
// them in the status of the container that mounts it, plate-solver, and
// this file finds the reason there.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// errNoImages is the Ready message when imagesOf in images.go failed at
// start. The operator's log has that error.
var errNoImages = errors.New("the operator has no image for the solver's pod, and its log has the reason")

type solverReport struct {
	// image is the Solver's spec.catalog.image.
	image    string
	pod      *podObject
	endpoint observatory.Endpoint
	catalog  *solver.Catalog
	failure  error
}

// ready returns the Ready condition, and the status for which
// events.Recorder.Transition posts a Warning. A Ready that is False only
// because the pod is starting returns "", so its Event is Normal.
func (r solverReport) ready() (conditions.Condition, conditions.Status) {
	if reason, message := r.fault(); reason != "" {
		return notReady(reason, message), conditions.False
	}
	switch {
	case r.pod == nil:
		return notReady(astrophotography.ReasonPodNotReady, "The solver's Deployment has no pod yet"), ""
	case !r.pod.ready():
		return notReady(astrophotography.ReasonPodNotReady, "The solver's pod "+r.pod.Metadata.Name+
			" is not ready. When it stays like this, the Events of the pod say why"), ""
	case r.catalog == nil:
		return notReady(astrophotography.ReasonPodNotReady, "The operator is reading the catalog of the solver's pod "+r.pod.Metadata.Name), ""
	}
	return conditions.Condition{Type: astrophotography.ConditionReady, Status: conditions.True, Reason: astrophotography.ReasonLoaded,
		Message: "The solver has " + catalogText(*r.catalog)}, conditions.False
}

// catalogText describes a catalog in one phrase.
func catalogText(c solver.Catalog) string {
	release := "a catalog of an unknown release of Gaia"
	if c.Release != "" {
		release = "a catalog of Gaia " + c.Release
	}
	return fmt.Sprintf("%s, with %d stars to magnitude %g", release, c.Stars, c.LimitingMagnitude)
}

// fault returns the reason and the message of a Solver that stays not
// ready until something changes, or "".
func (r solverReport) fault() (reason, message string) {
	switch {
	case r.image == "":
		return astrophotography.ReasonNoCatalog, "spec.catalog.image is not set. The solver needs an image that has a star catalog"
	case r.failure != nil && strings.Contains(r.failure.Error(), "must specify a volume type"):
		// The API server drops the image from the volume when its feature
		// gate ImageVolume is off, and then refuses a volume of no type.
		return astrophotography.ReasonCatalogNotMounted, "The API server doesn't accept an image as a volume. The feature gate ImageVolume has to be on: " + r.failure.Error()
	case r.failure != nil:
		return astrophotography.ReasonPodNotReady, r.failure.Error()
	case r.pod == nil || r.pod.ready():
		return "", ""
	}
	if message := r.pod.waiting(); message != "" {
		return astrophotography.ReasonPodNotReady, "The solver's pod cannot start: " + message
	}
	return r.plateSolverFault()
}

// plateSolverFault reads the status of the container plate-solver.
func (r solverReport) plateSolverFault() (reason, message string) {
	status := r.pod.initContainer(plateSolverName)
	if waits := status.State.Waiting; waits != nil {
		text := waits.Reason + ": " + waits.Message
		switch waits.Reason {
		case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull":
			// The kubelet reports the image of the container and the image of
			// its volume with the same reasons, and the message has the name.
			if strings.Contains(waits.Message, r.image) {
				return astrophotography.ReasonCatalogPullFailed, "The node can't pull the catalog's image " + r.image + ": " + text
			}
			return astrophotography.ReasonPodNotReady, "The node can't pull the image of plate-solver: " + text
		case "CreateContainerError":
			// The kubelet accepts an image volume, and the container runtime
			// fails to mount it. A kubelet that doesn't know image volumes
			// gives the container no reason: it posts the Event FailedMount
			// on the pod, and the pod stays in PodInitializing.
			return astrophotography.ReasonCatalogNotMounted, "The node can't mount the catalog's image " + r.image +
				". Its container runtime has to mount an image as a volume: " + text
		}
	}
	ended := status.State.Terminated
	if ended == nil {
		ended = status.LastState.Terminated
	}
	switch {
	case ended == nil:
		return "", ""
	case strings.Contains(ended.Message, "opening the catalog"):
		return astrophotography.ReasonCatalogNotOpened, "The solver can't open " + catalogFile + " of the image " + r.image + ": " + strings.TrimSpace(ended.Message)
	}
	return astrophotography.ReasonPodNotReady, strings.TrimSpace(fmt.Sprintf("plate-solver ended with the reason %s: %s", ended.Reason, ended.Message))
}

func notReady(reason, message string) conditions.Condition {
	return conditions.Condition{Type: astrophotography.ConditionReady, Status: conditions.False, Reason: reason, Message: message}
}
