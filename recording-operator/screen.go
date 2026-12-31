package main

// The screen of a Recorder. A Deployment runs one pod with the program
// that draws and the program that reads the keyboard (control/), and a
// ServiceAccount with a RoleBinding lets the second one create and end
// Recordings.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// listRecorders returns every Recorder. A copy of the watch that is older than the
// operator's last write is read again. Otherwise a status that went from one value
// to another and back would stay at the other one: the older copy has the wanted
// value already, so the pass would write nothing.
//
// When that read fails, the pass goes on with the older copy, because the sessions
// need the pass, and the error brings the next one.
func (o *operator) listRecorders() ([]recording.Recorder, error) {
	view := o.watched.recorders.View()
	recorders := informer.CachedList[recording.Recorder](view)
	var problems []error
	for index := range recorders {
		held := &recorders[index]
		key := held.Metadata.Namespace + "/" + held.Metadata.Name
		current, err := informer.ReadOne[recording.Recorder](o.client, informer.Held{View: view, Versions: o.recorders}, key, recording.RecorderPath(held.Metadata.Namespace, held.Metadata.Name))
		switch {
		case err == nil:
			*held = *current
		case !errors.Is(err, apiclient.ErrNotFound):
			problems = append(problems, fmt.Errorf("reading the Recorder %s again: %w", key, err))
		}
	}
	return recorders, errors.Join(problems...)
}

func (o *operator) settleScreen(r *recording.Recorder) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	if r.Spec.Screen == nil {
		if err := o.removeScreen(r); err != nil {
			return err
		}
		return o.reportScreen(r, conditions.False, waiting{reasonNoScreen, "The Recorder has no spec.screen, so it has no pod"})
	}
	if o.images.screenProblem != nil {
		return o.reportScreen(r, conditions.False, waiting{reasonScreenImageUnknown, sentence(o.images.screenProblem.Error())})
	}
	if o.images.controlProblem != nil {
		return o.reportScreen(r, conditions.False, waiting{reasonControlImageUnknown, sentence(o.images.controlProblem.Error())})
	}
	if o.refusedLately(r.Metadata.UID, conditionScreenReady) {
		return nil
	}
	taken, err := o.ensureScreen(r)
	if refused := refusalIn(err); refused != nil {
		o.backOff(r.Metadata.UID, conditionScreenReady)
		return o.reportScreen(r, conditions.False, *refused)
	}
	if err != nil {
		return err
	}
	if o.refusals[r.Metadata.UID].condition == conditionScreenReady {
		delete(o.refusals, r.Metadata.UID)
	}
	if taken != nil {
		return o.reportScreen(r, conditions.False, *taken)
	}
	status, why, err := o.screenState(r)
	if err != nil {
		return err
	}
	return o.reportScreen(r, status, why)
}

// ensureScreen creates what is missing and replaces a Deployment that is
// for other settings. It returns why when somebody else's object has a name
// that the screen needs. The access comes first, so that the pod has it
// when it starts.
func (o *operator) ensureScreen(r *recording.Recorder) (*waiting, error) {
	account := newScreenAccount(r)
	if taken, err := ensureOwned(o.serviceAccounts, r, account); taken != nil || err != nil {
		return taken, err
	}
	binding := newScreenBinding(r)
	if taken, err := ensureOwned(o.roleBindings, r, binding); taken != nil || err != nil {
		return taken, err
	}
	return o.ensureDeployment(r, newScreenDeployment(r, o.images))
}

// ensureDeployment creates a Deployment of a Recorder, or replaces one that
// is for other settings.
func (o *operator) ensureDeployment(r *recording.Recorder, wanted *deployment) (*waiting, error) {
	held, err := o.deployments.get(wanted.Namespace, wanted.Name)
	if err != nil {
		return nil, fmt.Errorf("reading the Deployment %s: %w", wanted.Name, err)
	}
	if held == nil {
		return ensureOwned(o.deployments, r, wanted)
	}
	if !ownedBy(held, r.Metadata.UID) {
		return nameTaken("Deployment", held.Name), nil
	}
	if held.DeletionTimestamp != nil || held.Annotations[annotationTemplate] == wanted.Annotations[annotationTemplate] {
		return nil, nil
	}
	wanted.ResourceVersion = held.ResourceVersion
	// After a conflict or a deletion, the watch brings the new version and
	// the next pass.
	if err := o.deployments.replace(wanted); err != nil && !apiclient.Stale(err) {
		return nil, fmt.Errorf("replacing the Deployment %s: %w", wanted.Name, err)
	}
	return nil, nil
}

// screenObject is one of the kinds that a Recorder owns.
type screenObject[T any] interface {
	informer.Object[T]
	metav1.Object
}

// ensureOwned creates an object unless the Recorder has it.
func ensureOwned[T any, P screenObject[T]](kind children[T, P], r *recording.Recorder, wanted P) (*waiting, error) {
	held, err := kind.get(wanted.GetNamespace(), wanted.GetName())
	if err != nil {
		return nil, fmt.Errorf("reading the %s %s: %w", kind.kind, wanted.GetName(), err)
	}
	if held != nil {
		if !ownedBy(P(held), r.Metadata.UID) {
			return nameTaken(kind.kind, wanted.GetName()), nil
		}
		return nil, nil
	}
	created, err := kind.create(wanted)
	if err != nil {
		return nil, fmt.Errorf("creating the %s %s: %w", kind.kind, wanted.GetName(), err)
	}
	if !created {
		return nameTaken(kind.kind, wanted.GetName()), nil
	}
	return nil, nil
}

// removeScreen deletes the objects of a Recorder that has no screen any
// more.
func (o *operator) removeScreen(r *recording.Recorder) error {
	err := errors.Join(removeOwned(o.deployments, r, screenName(r)), removeOwned(o.roleBindings, r, screenName(r)), removeOwned(o.serviceAccounts, r, screenName(r)))
	if err != nil {
		return fmt.Errorf("removing the screen: %w", err)
	}
	return nil
}

func removeOwned[T any, P screenObject[T]](kind children[T, P], r *recording.Recorder, name string) error {
	found, err := kind.get(r.Metadata.Namespace, name)
	if err != nil || found == nil {
		return err
	}
	held := P(found)
	if !ownedBy(held, r.Metadata.UID) || held.GetDeletionTimestamp() != nil {
		return nil
	}
	return kind.remove(metav1.ObjectMeta{Namespace: held.GetNamespace(), Name: held.GetName(), UID: held.GetUID()}, metav1.DeletePropagationBackground)
}

// screenState returns the status and the reason of ScreenReady from the
// Deployment and its newest pod.
func (o *operator) screenState(r *recording.Recorder) (conditions.Status, waiting, error) {
	name := screenName(r)
	refused, err := o.podRefused(r.Metadata.Namespace, name)
	if err != nil {
		return "", waiting{}, err
	}
	if refused != nil {
		return conditions.False, *refused, nil
	}
	p := o.newestPod(r.Metadata.Namespace, componentScreen, name)
	if p == nil {
		return conditions.False, waiting{reasonScreenStarting, fmt.Sprintf("The Deployment %s has no pod yet", name)}, nil
	}
	if message := o.unplaced(p); message != "" {
		return conditions.False, waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", p.Name, message)}, nil
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return conditions.True, waiting{reasonScreenReady, fmt.Sprintf("The pod %s runs on the node %s", p.Name, p.Spec.NodeName)}, nil
		}
	}
	for _, container := range []string{controlContainer, screenContainer} {
		if stuck := o.cantStart(p, containerStatus(p, container)); stuck != nil {
			return conditions.False, *stuck, nil
		}
	}
	if p.Spec.NodeName == "" && len(p.Status.Conditions) == 0 {
		// The scheduler doesn't look at a pod before its claim exists, and the
		// claim can't exist without its template. Only an Event of the pod says
		// that the template is missing.
		return conditions.False, waiting{reasonScreenStarting, fmt.Sprintf("The pod %s waits for a claim from the ResourceClaimTemplate %s. If it keeps waiting, the events of the pod say why", p.Name, r.Spec.Screen.ResourceClaimTemplateName)}, nil
	}
	return conditions.False, waiting{reasonScreenStarting, fmt.Sprintf("The pod %s is starting", p.Name)}, nil
}

// podRefused returns why the API server refuses the pod of a Deployment, or
// nil.
func (o *operator) podRefused(namespace, name string) (*waiting, error) {
	held, err := o.deployments.get(namespace, name)
	if err != nil {
		return nil, fmt.Errorf("reading the Deployment %s: %w", name, err)
	}
	if held != nil {
		for _, c := range held.Status.Conditions {
			if c.Type == "ReplicaFailure" && c.Status == corev1.ConditionTrue {
				return &waiting{reasonCreateRefused, fmt.Sprintf("The Deployment %s can't create its pod: %s", name, c.Message)}, nil
			}
		}
	}
	return nil, nil
}

// newestPod returns the pod of a Deployment. It leaves out a pod that is
// ending or that the kubelet ended, because the Deployment replaces it.
func (o *operator) newestPod(namespace, component, instance string) *pod {
	var newest *pod
	for _, each := range informer.CachedList[pod](o.watched.pods.View()) {
		if each.Namespace != namespace || each.Labels[labelComponent] != component || each.Labels[labelInstance] != instance ||
			each.DeletionTimestamp != nil || endedpods.Ended(string(each.Status.Phase)) {
			continue
		}
		if newest == nil || cmp.Or(each.CreationTimestamp.Compare(newest.CreationTimestamp.Time), cmp.Compare(each.Name, newest.Name)) > 0 {
			newest = &each
		}
	}
	return newest
}

func containerStatus(p *pod, name string) corev1.ContainerStatus {
	at := slices.IndexFunc(p.Status.ContainerStatuses, func(s corev1.ContainerStatus) bool { return s.Name == name })
	if at < 0 {
		return corev1.ContainerStatus{}
	}
	return p.Status.ContainerStatuses[at]
}

// reportScreen writes ScreenReady unless nothing changed.
func (o *operator) reportScreen(r *recording.Recorder, status conditions.Status, why waiting) error {
	return o.updateRecorder(r, nil, conditions.Condition{Type: conditionScreenReady, Status: status, Reason: why.reason, Message: why.message})
}

func recorderReference(r *recording.Recorder) events.ObjectReference {
	return events.ObjectReference{
		APIVersion: recording.APIVersion, Kind: recording.RecorderKind,
		Namespace: r.Metadata.Namespace, Name: r.Metadata.Name, UID: r.Metadata.UID,
	}
}
