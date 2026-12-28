package main

// What the operator does for a Recorder that takes parts out of a song. It
// finds the backing track in the Studio, runs the splitter (splitter.go), lets
// the keys change the Recorder (partsaccess.go), and writes PlayAlongReady.
//
// No session waits for any of it.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// reasonSinkNotReady is a reason of studio-operator's BackingTracksReady. The
// status then has a Sink that no pod can have.
const reasonSinkNotReady = "SinkNotReady"

// settlePlayAlong takes the splitter of a Recorder one step further.
func (o *operator) settlePlayAlong(r *recording.Recorder, c *cluster) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	play := r.Spec.PlaysAlong()
	if play == nil {
		if err := o.removeSplitter(r); err != nil {
			return err
		}
		if err := o.removePartsAccess(r); err != nil {
			return err
		}
		return o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.SplitterAddress, s.PlayAlong = "", nil
			dropCondition(s, conditionPlayAlongReady)
		})
	}
	wish, why := c.splitterWish(r, play)
	if why == nil && o.images.splitterProblem != nil {
		why = &missing{waiting: waiting{reasonSplitterImageUnknown, sentence(o.images.splitterProblem.Error())}}
	}
	if why != nil && why.passing && o.hasSplitter(r) {
		report, err := o.splitterReport(r, c)
		return errors.Join(err, o.reportPlayAlong(r, report))
	}
	if why != nil {
		if err := o.removeSplitter(r); err != nil {
			return err
		}
		return o.reportPlayAlong(r, splitterReport{why: &why.waiting})
	}
	locked, err := o.ensurePlayAlong(r, wish)
	if err != nil {
		return err
	}
	report, err := o.splitterReport(r, c)
	if err != nil {
		return err
	}
	report.why = cmp.Or(locked, report.why)
	return o.reportPlayAlong(r, report)
}

// ensurePlayAlong creates the splitter, and the access of the keys. It returns
// why something is missing that no later pass fixes by itself. A splitter that
// runs without the access still plays the song.
func (o *operator) ensurePlayAlong(r *recording.Recorder, wish splitterWish) (*waiting, error) {
	if o.refusedLately(r.Metadata.UID, conditionPlayAlongReady) {
		// The API server would refuse it again, and the condition says why.
		last, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongReady)
		return &waiting{last.Reason, last.Message}, nil
	}
	taken, err := o.ensureSplitter(r, wish)
	if err == nil && taken == nil {
		taken, err = o.ensurePartsAccess(r)
	}
	if refused := refusalIn(err); refused != nil {
		o.backOff(r.Metadata.UID, conditionPlayAlongReady)
		return refused, nil
	}
	if err == nil && o.refusals[r.Metadata.UID].condition == conditionPlayAlongReady {
		delete(o.refusals, r.Metadata.UID)
	}
	return taken, err
}

// missing is why there can't be a splitter now. passing means that the answer
// is on its way, and a splitter that runs goes on.
type missing struct {
	waiting
	passing bool
}

// splitterWish finds what the splitter needs in the Studio.
func (c *cluster) splitterWish(r *recording.Recorder, play *recording.PlayAlong) (splitterWish, *missing) {
	because := func(reason, message string, values ...any) (splitterWish, *missing) {
		return splitterWish{}, &missing{waiting: waiting{reason, fmt.Sprintf(message, values...)}}
	}
	from, unknown := c.studioNamed(r.Metadata.Namespace, r.Spec.Studio)
	if unknown != nil {
		return splitterWish{}, &missing{waiting: *unknown}
	}
	tracks, err := from.CurrentBackingTracks()
	if err != nil {
		return splitterWish{}, &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	at := slices.IndexFunc(tracks, func(t studio.BackingTrackStatus) bool { return t.Name == play.BackingTrack })
	if at < 0 {
		return because(reasonBackingTrackNotFound, "The Studio %s has no backing track named %s", r.Spec.Studio, play.BackingTrack)
	}
	track := tracks[at]
	if track.Returns == nil {
		return because(reasonNoReturn, "The backing track %s of the Studio %s has no returns, so the song can't come back to the mixer", play.BackingTrack, r.Spec.Studio)
	}
	if len(track.Channels) == 0 && noChannels(&from, play.BackingTrack) {
		return because(reasonNoChannels, "The backing track %s of the Studio %s has no channels, so nobody can play a song on it", play.BackingTrack, r.Spec.Studio)
	}
	ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady)
	if track.Returns.Sink == "" || len(track.Channels) == 0 || ready.Status != conditions.True && ready.Reason == reasonSinkNotReady {
		return because(reasonReturnNotReady, "The song can't come back to the mixer. The Studio %s says: %s", r.Spec.Studio, ready.Message)
	}
	wish := splitterWish{class: track.Returns.Class, selector: track.Returns.Selector, returns: track.Returns.Channels, model: play.Model.Image}
	for _, channel := range track.Channels {
		wish.captures = append(wish.captures, channel.Number)
	}
	resolved, _ := from.Status.SourceFor(track.Channels[0].Source)
	wish.sourceNode = c.sources[resolved.Source].Status.NodeName
	if wish.sourceNode == "" {
		return splitterWish{}, &missing{waiting{reasonSourceNotReady, fmt.Sprintf("The Source of the backing track %s has no PipeWire node now, so the song can't be heard. Check that the mixer is on", play.BackingTrack)}, true}
	}
	return wish, nil
}

func (o *operator) hasSplitter(r *recording.Recorder) bool {
	held, err := o.deployments.get(r.Metadata.Namespace, splitterName(r))
	return err == nil && held != nil && ownedBy(held, r.Metadata.UID)
}

// splitterReport is what the status says about the splitter.
type splitterReport struct {
	address string
	// claim is the name of the claim that the splitter's newest pod uses.
	claim string
	state *splitterState
	// why is nil when the splitter can split a song. notes are for a person,
	// and don't change that.
	why   *waiting
	notes string
}

// splitterReport looks at the pod of the splitter, and at what the program in
// it says.
func (o *operator) splitterReport(r *recording.Recorder, c *cluster) (splitterReport, error) {
	claim := ""
	without := func(why waiting) (splitterReport, error) {
		o.splitters.stop(r.Metadata.UID)
		return splitterReport{why: &why, claim: claim}, nil
	}
	name := splitterName(r)
	p := o.newestPod(r.Metadata.Namespace, componentSplitter, name)
	if p == nil {
		refused, err := o.podRefused(r.Metadata.Namespace, name)
		if refused == nil {
			refused = &waiting{reasonSplitterStarting, fmt.Sprintf("The Deployment %s has no pod yet", name)}
		}
		report, _ := without(*refused)
		return report, err
	}
	if claims := p.Spec.ResourceClaims; len(claims) > 0 && claims[0].ResourceClaimName != nil {
		claim = *claims[0].ResourceClaimName
	}
	if message := unscheduled(p); message != "" {
		return without(waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", p.Name, message)})
	}
	status := containerStatus(p, splitterContainer)
	if status.State.Running == nil || p.Status.Phase != corev1.PodRunning || p.Status.PodIP == "" {
		if stuck := o.cantStart(p, status); stuck != nil {
			return without(*stuck)
		}
		return without(waiting{reasonSplitterStarting, fmt.Sprintf("The pod %s is starting", p.Name)})
	}
	report := splitterReport{address: recorderAddress(p), claim: claim}
	said := o.splitters.read(r.Metadata.UID, report.address)
	report.state = said.state
	switch {
	case said.failure != nil:
		report.why = &waiting{reasonSplitterUnreachable, fmt.Sprintf("The splitter in the pod %s doesn't answer the operator: %v", p.Name, said.failure)}
	case said.state == nil:
		report.why = &waiting{reasonSplitterStarting, fmt.Sprintf("The splitter in the pod %s hasn't answered yet", p.Name)}
	case said.state.State == backingLoading:
		report.why = &waiting{reasonSplitterStarting, "The splitter is loading the model"}
	case said.state.State == backingFailed:
		report.why = &waiting{reasonSplitterFailed, "The splitter can't split a song: " + said.state.Message}
	default:
		report.notes = c.playAlongNotes(r, *said.state)
	}
	return report, nil
}

// noChannels tells a backing track that only plays from one whose channels
// the Studio can't find now.
func noChannels(from *studio.Studio, name string) bool {
	return slices.ContainsFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == name && len(t.Channels) == 0 })
}

// playAlongNotes returns what a person has to know although the splitter works.
// studio-operator reads the switches and mutes of the mixer that decide what a
// player hears, and says in its condition when one of them looks wrong.
func (c *cluster) playAlongNotes(r *recording.Recorder, state splitterState) string {
	var notes []string
	for _, name := range r.Spec.PlayAlong.Without {
		if !slices.ContainsFunc(state.Parts, func(p backingPart) bool { return p.Name == name }) {
			notes = append(notes, fmt.Sprintf("The model %s has no part named %q, which playAlong.without has", state.Model, name))
		}
	}
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	if ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady); ready.Message != "" {
		notes = append(notes, fmt.Sprintf("The Studio %s says: %s", r.Spec.Studio, ready.Message))
	}
	return strings.Join(notes, ". ")
}

// reportPlayAlong writes what the splitter said about its model, its address,
// and PlayAlongReady. What it said stays while the splitter restarts, and goes
// when the Recorder has another model.
func (o *operator) reportPlayAlong(r *recording.Recorder, report splitterReport) error {
	next := conditions.Condition{Type: conditionPlayAlongReady, Status: conditions.True, Reason: reasonPlayAlongReady, Message: "The splitter can split a song"}
	if report.notes != "" {
		next.Message += ". " + report.notes
	}
	if report.why != nil {
		next.Status, next.Reason, next.Message = conditions.False, report.why.reason, report.why.message
	}
	image := r.Spec.PlayAlong.Model.Image
	return o.updateRecorder(r, func(s *recording.RecorderStatus) {
		s.SplitterAddress = report.address
		if s.PlayAlong != nil && s.PlayAlong.Image != image {
			s.PlayAlong = nil
		}
		if report.state != nil && report.state.State != backingFailed && len(report.state.Parts) > 0 {
			s.PlayAlong = &recording.PlayAlongStatus{Image: image, Model: report.state.Model, Node: recording.PlayAlongNode, Parts: report.state.ofModel()}
		}
		if s.PlayAlong != nil && report.claim != "" {
			held := *s.PlayAlong
			held.ResourceClaimName = report.claim
			s.PlayAlong = &held
		}
	}, next)
}
