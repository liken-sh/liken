package main

// What a Recorder needs for its live screen: the listener, and the access
// of the screen's pod to the Mixers and Synthesizers (clusteraccess.go).

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// liveRole is the ClusterRole in deploy/rbac.yaml that reads both kinds,
// and also the ClusterRoleBinding of it.
const liveRole = "recorder-live"

// settleLiveAccess lists the accounts of the screens that show something
// live in the one ClusterRoleBinding.
func (o *operator) settleLiveAccess(recorders []recording.Recorder) error {
	screens := o.screensThat(recorders, func(s recording.RecorderSpec) bool { return s.Shows() != (recording.Live{}) })
	if err := o.bindScreens(o.liveBinding(), screens); !apiclient.Stale(err) {
		return err
	}
	return nil
}

func (o *operator) liveBinding() *clusterRoleBinding {
	return heldAlone[clusterRoleBinding](o.watched.liveAccess)
}

// settleLive takes both listeners of a Recorder one step further. No fault of the one for
// the Sequencers reaches the other, which has the pads.
func (o *operator) settleLive(r *recording.Recorder, c *cluster) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	report := liveReport{shows: r.Spec.Shows(), pads: r.Spec.ReadsPads()}
	var err error
	report.noSequencers, err = o.settleSequencerListener(r, c)
	return errors.Join(err, o.settleKeyboards(r, c, report))
}

// settleKeyboards takes the listener of the keyboards one step further. The notes of the
// screen and the pads share it.
func (o *operator) settleKeyboards(r *recording.Recorder, c *cluster, report liveReport) error {
	if !report.shows.Notes && report.pads == nil {
		if err := o.removeListener(r, componentListener); err != nil {
			return err
		}
		return o.reportLive(r, report)
	}
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	current, err := from.CurrentInstruments()
	wanted := heardPorts(current)
	node := ""
	if report.pads != nil {
		var padsPort heardPort
		padsPort, report.noPads = portOfPads(wanted, r.Spec.Studio, report.pads.Port)
		node = padsPort.node
		if !report.shows.Notes {
			wanted = []heardPort{padsPort}
		}
	}
	ports, away := claimable(wanted, node)
	if len(ports) == 0 {
		if removed := o.removeListener(r, componentListener); removed != nil {
			return removed
		}
		why := waiting{reasonNoPorts, fmt.Sprintf("The Studio %s has no MIDI port that plays an instrument now. The InstrumentsReady condition of the Studio says why", r.Spec.Studio)}
		if err != nil {
			why.message = sentence(err.Error())
			report.noPads = &why
		}
		report.noNotes = &why
		return o.reportLive(r, report)
	}
	condition := conditionLiveReady
	if !report.shows.Notes {
		condition = conditionPadsReady
	}
	if o.refusedLately(r.Metadata.UID, condition) {
		return nil
	}
	taken, err := o.ensureListener(r, ports)
	if refused := refusalIn(err); refused != nil {
		o.backOff(r.Metadata.UID, condition)
		return o.reportLive(r, report.without(refused))
	}
	if err != nil {
		return err
	}
	if o.refusals[r.Metadata.UID].condition == condition {
		delete(o.refusals, r.Metadata.UID)
	}
	if taken != nil {
		return o.reportLive(r, report.without(taken))
	}
	address, why := o.listenerState(r)
	if why != nil {
		return o.reportLive(r, report.without(why))
	}
	report.address = address
	if len(away) > 0 {
		report.noNotes = &waiting{reasonPortsMissing, "The screen shows notes, but these ports aren't there or are on another machine: " + strings.Join(away, ", ")}
	}
	return o.reportLive(r, report)
}

// listenerState returns the address of the listener's pod, or why there is
// none.
func (o *operator) listenerState(r *recording.Recorder) (string, *waiting) {
	p := o.newestPod(r.Metadata.Namespace, componentListener, listenerName(r, componentListener))
	if p == nil {
		return "", &waiting{reasonListenerStarting, fmt.Sprintf("The Deployment %s has no pod yet", listenerName(r, componentListener))}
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

// liveReport is how the listener of a Recorder is doing, and what for.
type liveReport struct {
	shows   recording.Live
	pads    *recording.Pads
	address string
	// noNotes and noPads are nil while there is everything that the notes and the
	// pads need.
	noNotes, noPads *waiting
	// noSequencers is why the screen has no notes of the Sequencers.
	noSequencers *waiting
}

// without is for a listener that isn't there. The pads can have a reason of their own.
func (l liveReport) without(why *waiting) liveReport {
	l.noNotes, l.noPads = why, cmp.Or(l.noPads, why)
	return l
}

// reportLive writes the address of the listener, LiveReady, which only a Recorder
// with a live screen has, and PadsReady, which only one with pads has.
func (o *operator) reportLive(r *recording.Recorder, l liveReport) error {
	var wanted []conditions.Condition
	want := func(kind, reason, message string, why *waiting) {
		next := conditions.Condition{Type: kind, Status: conditions.True, Reason: reason, Message: message}
		if why != nil {
			next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
		}
		wanted = append(wanted, next)
	}
	if l.shows != (recording.Live{}) {
		why := cmp.Or(l.noNotes, l.noSequencers)
		if !l.shows.Notes {
			why = nil
		}
		if why == nil && o.liveBinding() == nil {
			why = &waiting{reasonAccessMissing, fmt.Sprintf("The cluster has no ClusterRoleBinding %s, so the screen can't read the Mixer and the Synthesizer. Apply the operator's manifests of this release", liveRole)}
		}
		want(conditionLiveReady, reasonLiveReady, "The screen can show what spec.live asks for", why)
	}
	if l.pads != nil {
		want(conditionPadsReady, reasonPadsReady, fmt.Sprintf("The listener reads the pads on the port %s", l.pads.Port), l.noPads)
	}
	return o.updateRecorder(r, func(s *recording.RecorderStatus) {
		s.ListenerAddress = l.address
		if l.shows == (recording.Live{}) {
			dropCondition(s, conditionLiveReady)
		}
		if l.pads == nil {
			dropCondition(s, conditionPadsReady)
		}
	}, wanted...)
}

func dropCondition(s *recording.RecorderStatus, kind string) {
	s.Conditions = slices.DeleteFunc(s.Conditions, func(c conditions.Condition) bool { return c.Type == kind })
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
		if reflect.DeepEqual(next, held.Status) {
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
