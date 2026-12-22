package main

// Each Reservation gets a worker: a Deployment with one pod and a
// Service, both named <Reservation>-astrophotography, in the
// Reservation's namespace and owned by it. The pod mounts the outbox
// claim at /outbox and runs this binary in its worker mode, beside
// plate-solver, which finds the stars of a frame. A local-path outbox is
// bound to the node where the camera is attached, so the scheduler starts
// the worker on that node, and the frames never cross the network.
//
// A worker exists while its Reservation is Activating or Ready and its
// session records an outbox. workerPass deletes every other worker. That
// includes the worker of a Reservation that another operator now holds,
// because the Reservation watch reads only the Reservations this
// operator holds.

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/astrophotography-operator/worker"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const roleWorker = "worker"

func workerName(reservation string) string { return reservation + "-astrophotography" }

// maxServiceName is the longest Service name, because a Service name
// is a DNS label.
const maxServiceName = 63

// workerLoop caches, by pod UID, the messages it posted an Event for, so
// a pod that can't start gets one Event for each message instead of one
// for each pass. It keeps all of them, because the kubelet changes between
// ErrImagePull and ImagePullBackOff for as long as an image is missing. A
// new leader starts with an empty cache and posts each message again.
type workerLoop struct {
	mu     sync.Mutex
	posted map[string]map[string]bool
}

func newWorkerLoop() *workerLoop { return &workerLoop{posted: map[string]map[string]bool{}} }

// first records a message about a pod, and returns whether it is new.
func (loop *workerLoop) first(uid, message string) bool {
	loop.mu.Lock()
	defer loop.mu.Unlock()
	if loop.posted[uid][message] {
		return false
	}
	if loop.posted[uid] == nil {
		loop.posted[uid] = map[string]bool{}
	}
	loop.posted[uid][message] = true
	return true
}

// workerPass creates or updates the worker of each Reservation that
// needs one, and deletes every other worker Deployment.
func (o *operator) workerPass(_ context.Context, loop *workerLoop) error {
	wanted, seen := map[string]bool{}, map[string]bool{}
	var errs []error
	for _, r := range informer.CachedList[observatory.Reservation](o.stores.collections[observatory.ReservationKind.Name].View()) {
		claim := workerClaim(&r)
		if claim == "" {
			continue
		}
		name := workerName(r.Metadata.Name)
		if len(name) > maxServiceName {
			fmt.Fprintf(o.logs, "%s: no worker is created for Reservation %s/%s, because the name %s of its worker's Service is %d characters and a Service name allows %d\n",
				managedBy, r.Metadata.Namespace, r.Metadata.Name, name, len(name), maxServiceName)
			continue
		}
		wanted[r.Metadata.Namespace+"/"+name] = true
		if o.images == (podImages{}) {
			errs = append(errs, errNoImages)
			continue
		}
		if err := o.ensure(workerWorkload(&r, claim, o.images)); err != nil {
			errs = append(errs, fmt.Errorf("creating or updating the worker of Reservation %s/%s: %w", r.Metadata.Namespace, r.Metadata.Name, err))
		}
		loop.warnPending(o, &r, seen)
	}
	loop.forget(seen)
	for _, d := range informer.CachedList[deployment](o.stores.collections["Deployment"].View()) {
		key := d.Metadata.Namespace + "/" + d.Metadata.Name
		if _, isWorker := d.Metadata.Labels[workerLabel]; isWorker && !wanted[key] {
			if err := o.remove(d.Metadata.Namespace, d.Metadata.Name); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

const workerLabel = astrophotography.Group + "/" + roleWorker

// workerClaim returns the outbox claim that the camera's pod mounts, or
// "" when the Reservation needs no worker.
func workerClaim(r *observatory.Reservation) string {
	session := r.Status.Session
	switch {
	case r.Metadata.DeletionTimestamp != nil, session == nil, session.Outbox == nil:
		return ""
	case r.Status.Phase == observatory.ReservationActivating, r.Status.Phase == observatory.ReservationReady:
		return session.Outbox.ClaimName
	}
	return ""
}

// warnPending posts a Warning on the Reservation and logs a line when the
// worker's pod cannot start, once for each pod and message. Common causes
// are a ReadWriteOncePod outbox claim that another pod already mounts, and
// an image that the node can't pull. It adds each pod it reads to seen.
func (loop *workerLoop) warnPending(o *operator, r *observatory.Reservation, seen map[string]bool) {
	for _, p := range o.podsOf(r.Metadata.Namespace, workerLabel, r.Metadata.Name) {
		seen[p.Metadata.UID] = true
		fault := p.cannotStart()
		if fault == "" || !loop.first(p.Metadata.UID, fault) {
			continue
		}
		message := "The worker pod " + p.Metadata.Name + " cannot start: " + fault
		fmt.Fprintf(o.logs, "%s: Reservation %s/%s: %s\n", managedBy, r.Metadata.Namespace, r.Metadata.Name, message)
		o.recorder.Warning(events.ObjectReference{
			APIVersion: observatory.APIVersion, Kind: observatory.ReservationKind.Name,
			Namespace: r.Metadata.Namespace, Name: r.Metadata.Name, UID: r.Metadata.UID,
		}, reasonWorkerPending, message)
	}
}

// forget drops the cached messages of each pod that is not in seen.
func (loop *workerLoop) forget(seen map[string]bool) {
	loop.mu.Lock()
	defer loop.mu.Unlock()
	for uid := range loop.posted {
		if !seen[uid] {
			delete(loop.posted, uid)
		}
	}
}

func workerWorkload(r *observatory.Reservation, claim string, images podImages) workload {
	name, namespace := workerName(r.Metadata.Name), r.Metadata.Namespace
	labels := workloadLabels(roleWorker, r.Metadata.Name)
	owners := owner(observatory.APIVersion, observatory.ReservationKind.Name, r.Metadata.Name, r.Metadata.UID)
	extract := container{
		Name:            "worker",
		Image:           images.operator,
		Args:            []string{"worker", "--plate-solver", plateSolverSocket},
		Ports:           []containerPort{{Name: "http", ContainerPort: worker.Port}},
		SecurityContext: restricted(),
		VolumeMounts: []volumeMount{
			{Name: "outbox", MountPath: outbox.Root},
			plateSolverMount,
		},
		ReadinessProbe: &probe{HTTPGet: &httpGet{Path: worker.PathOutbox, Port: "http"}, PeriodSeconds: 10},
		Resources:      &resources{Requests: map[string]string{"cpu": "50m", "memory": "32Mi"}},
	}
	d := &deployment{
		APIVersion: "apps/v1", Kind: "Deployment",
		Metadata: metaOf(name, namespace, labels, owners),
		Spec: deploymentSpec{
			Replicas: int32Pointer(1),
			Selector: labelSelector{MatchLabels: labels},
			Strategy: strategy{Type: "Recreate"},
			Template: podTemplate{
				Metadata: metaOf("", "", labels, nil),
				Spec: podSpec{
					// The worker keeps no state. Stopping it loses only the
					// extraction in flight, and the operator requests that
					// extraction again.
					TerminationGracePeriodSeconds: int64Pointer(5),
					EnableServiceLinks:            boolPointer(false),
					AutomountServiceAccountToken:  boolPointer(false),
					InitContainers: []container{plateSolverSidecar(images.plateSolver,
						[]string{"--socket", plateSolverSocket, "--frames", outbox.Root},
						volumeMount{Name: "outbox", MountPath: outbox.Root})},
					Containers: []container{extract},
					Volumes: []volume{
						{Name: "outbox", PersistentVolumeClaim: &claimName{ClaimName: claim}},
						plateSolverVolume,
					},
					SecurityContext: workloadSecurity(),
				},
			},
		},
	}
	svc := &service{
		APIVersion: "v1", Kind: "Service",
		Metadata: metaOf(name, namespace, labels, owners),
		Spec: serviceSpec{
			Selector: labels, Ports: []servicePort{{Name: "http", Port: worker.Port, TargetPort: "http"}},
			// A pod is not Ready while plate-solver restarts. The worker still
			// answers then, and the runner needs its report of the outbox
			// before each exposure, so a restart must not cut it off.
			PublishNotReadyAddresses: true,
		},
	}
	return workload{deployment: d, service: svc}
}
