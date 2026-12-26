package main

// What a Recorder needs for its live screen: the listener, and the access
// of the screen's pod to the Mixers and Synthesizers. Both kinds belong to
// the cluster, so a RoleBinding in the Recorder's namespace can't give it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// liveRole is the ClusterRole in deploy/rbac.yaml that reads both kinds,
// and also the ClusterRoleBinding of it.
const liveRole = "recorder-live"

func (b *clusterRoleBinding) path() string {
	return "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/" + liveRole
}

// settleLiveAccess lists the accounts of the screens that show something
// live in the one ClusterRoleBinding. An object for each Recorder would
// stay behind when somebody deletes the Recorder, because an object of a
// namespace can't own one of the cluster.
//
// Only an account that belongs to its Recorder is in the list. Somebody else
// can have made one with the same name, and ensureScreen refuses that one.
// The watch of a new account starts the pass that adds it.
func (o *operator) settleLiveAccess(recorders []recording.Recorder) error {
	subjects := []rbacv1.Subject{}
	for index := range recorders {
		each := &recorders[index]
		if each.Spec.Shows() != (recording.Live{}) && each.Metadata.DeletionTimestamp == nil && o.hasAccount(each) {
			subjects = append(subjects, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: screenName(each), Namespace: each.Metadata.Namespace})
		}
	}
	slices.SortFunc(subjects, func(a, b rbacv1.Subject) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	held := o.liveBinding()
	if held == nil || slices.Equal(held.Subjects, subjects) {
		return nil
	}
	held.APIVersion, held.Kind = rbacv1.SchemeGroupVersion.String(), "ClusterRoleBinding"
	held.Subjects = subjects
	body, err := json.Marshal(held)
	if err != nil {
		return err
	}
	// After a conflict, the watch brings the new version and the next pass.
	if err := o.client.RequestJSON(http.MethodPut, held.path(), body, nil); err != nil && !apiclient.Stale(err) {
		return fmt.Errorf("writing the ClusterRoleBinding %s: %w", liveRole, err)
	}
	return nil
}

// hasAccount reports whether the account with the name of a Recorder's screen
// is the one that the operator made for this Recorder.
func (o *operator) hasAccount(r *recording.Recorder) bool {
	return slices.ContainsFunc(informer.CachedList[serviceAccount](o.watched.serviceAccounts.View()), func(each serviceAccount) bool {
		return each.Namespace == r.Metadata.Namespace && each.Name == screenName(r) && ownedBy(&each, r.Metadata.UID)
	})
}

// liveBinding returns nil while the cluster has no such object, as after an
// update of the operator without its other manifests.
func (o *operator) liveBinding() *clusterRoleBinding {
	held := informer.CachedList[clusterRoleBinding](o.watched.liveAccess.View())
	if len(held) == 0 {
		return nil
	}
	return &held[0]
}

// settleLive takes the listener of a Recorder one step further.
func (o *operator) settleLive(r *recording.Recorder, c *cluster) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	shows := r.Spec.Shows()
	if !shows.Notes {
		if err := o.removeListener(r); err != nil {
			return err
		}
		return o.reportLive(r, shows, "", nil)
	}
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	current, err := from.CurrentInstruments()
	ports, away := claimable(heardPorts(current))
	if len(ports) == 0 {
		if removed := o.removeListener(r); removed != nil {
			return removed
		}
		why := waiting{reasonNoPorts, fmt.Sprintf("The Studio %s has no MIDI port that plays an instrument now. The InstrumentsReady condition of the Studio says why", r.Spec.Studio)}
		if err != nil {
			why.message = sentence(err.Error())
		}
		return o.reportLive(r, shows, "", &why)
	}
	if o.refusedLately(r.Metadata.UID, conditionLiveReady) {
		return nil
	}
	taken, err := o.ensureListener(r, ports)
	if refused := refusalIn(err); refused != nil {
		o.backOff(r.Metadata.UID, conditionLiveReady)
		return o.reportLive(r, shows, "", refused)
	}
	if err != nil {
		return err
	}
	if o.refusals[r.Metadata.UID].condition == conditionLiveReady {
		delete(o.refusals, r.Metadata.UID)
	}
	if taken != nil {
		return o.reportLive(r, shows, "", taken)
	}
	address, why := o.listenerState(r)
	if why == nil && len(away) > 0 {
		why = &waiting{reasonPortsMissing, "The screen shows notes, but these ports aren't there or are on another machine: " + strings.Join(away, ", ")}
	}
	return o.reportLive(r, shows, address, why)
}

// listenerState returns the address of the listener's pod, or why there is
// none.
func (o *operator) listenerState(r *recording.Recorder) (string, *waiting) {
	p := o.newestPod(r.Metadata.Namespace, componentListener, listenerName(r))
	if p == nil {
		return "", &waiting{reasonListenerStarting, fmt.Sprintf("The Deployment %s has no pod yet", listenerName(r))}
	}
	if message := unscheduled(p); message != "" {
		return "", &waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", p.Name, message)}
	}
	status := recorderStatus(p)
	if status.State.Running != nil && p.Status.Phase == corev1.PodRunning && p.Status.PodIP != "" {
		return recorderAddress(p), nil
	}
	if stuck := o.cantStart(p, status); stuck != nil {
		return "", stuck
	}
	return "", &waiting{reasonListenerStarting, fmt.Sprintf("The pod %s is starting", p.Name)}
}

// reportLive writes the address of the listener and LiveReady, a condition
// that only a Recorder with a live screen has. why is nil when everything
// that spec.live asks for is there.
func (o *operator) reportLive(r *recording.Recorder, shows recording.Live, address string, why *waiting) error {
	if shows == (recording.Live{}) {
		return o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.ListenerAddress = ""
			s.Conditions = slices.DeleteFunc(s.Conditions, func(c conditions.Condition) bool { return c.Type == conditionLiveReady })
		})
	}
	next := conditions.Condition{Type: conditionLiveReady, Status: conditions.True, Reason: reasonLiveReady, Message: "The screen can show what spec.live asks for"}
	if why == nil && o.liveBinding() == nil {
		why = &waiting{reasonAccessMissing, fmt.Sprintf("The cluster has no ClusterRoleBinding %s, so the screen can't read the Mixer and the Synthesizer. Apply the operator's manifests of this release", liveRole)}
	}
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, func(s *recording.RecorderStatus) { s.ListenerAddress = address }, next)
}

// updateRecorder applies change to the status, sets the wanted conditions,
// and writes the result unless nothing changed.
func (o *operator) updateRecorder(r *recording.Recorder, change func(*recording.RecorderStatus), wanted ...conditions.Condition) error {
	generation := r.Metadata.Generation
	var posts []conditions.Condition
	path := recording.RecorderPath(r.Metadata.Namespace, r.Metadata.Name)
	written, err := informer.SettleStatus[recording.Recorder](o.client, o.recorders, path, r, func(held *recording.Recorder) bool {
		next := held.Status
		next.Conditions = slices.Clone(held.Status.Conditions)
		if change != nil {
			change(&next)
		}
		posts = setConditions(&next.Conditions, wanted, generation)
		if next.ListenerAddress == held.Status.ListenerAddress && slices.Equal(next.Conditions, held.Status.Conditions) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = recording.APIVersion, recording.RecorderKind, next
		return true
	})
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("writing the status: %w", err)
	}
	if written {
		for _, transition := range posts {
			o.announceTo(recorderReference(r), transition)
		}
	}
	return nil
}
