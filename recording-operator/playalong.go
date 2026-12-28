package main

// What the operator does for a Recorder that takes parts out of a song. It
// finds the backing track in the Studio, runs the splitter (splitter.go), lets
// the keys change the Recorder (partsaccess.go), and writes PlayAlongReady.
// layers.go does the same for the player of a song in layers.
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

// settleReturns takes the splitter and the player of a Recorder one step
// further. After that, it removes the claims for a Sink that neither of them
// needs.
func (o *operator) settleReturns(r *recording.Recorder, c *cluster, mutes muteAccess) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	ofSplitter, splitting := o.settlePlayAlong(r, c)
	ofPlayer, playing := o.settleLayers(r, c, mutes)
	if err := errors.Join(splitting, playing); err != nil {
		// What the programs need isn't known now.
		return err
	}
	return o.removeClaims(r, componentSplitter, append(ofSplitter, ofPlayer...)...)
}

// settlePlayAlong takes the splitter of a Recorder one step further, and
// returns the claims that it needs.
func (o *operator) settlePlayAlong(r *recording.Recorder, c *cluster) ([]string, error) {
	play := r.Spec.PlaysAlong()
	if play == nil {
		if err := o.removeSplitter(r); err != nil {
			return nil, err
		}
		if err := o.removePartsAccess(r); err != nil {
			return nil, err
		}
		return nil, o.updateRecorder(r, func(s *recording.RecorderStatus) {
			s.SplitterAddress, s.PlayAlong = "", nil
			dropCondition(s, conditionPlayAlongReady)
		})
	}
	wish, why := c.splitterWish(r, play)
	if why == nil && o.images.splitterProblem != nil {
		why = &missing{waiting: waiting{reasonSplitterImageUnknown, sentence(o.images.splitterProblem.Error())}}
	}
	used := o.claimsUsedBy(r, splitterName(r))
	if why != nil && why.passing && len(used) > 0 {
		report, err := o.splitterReport(r, c)
		return used, errors.Join(err, o.reportPlayAlong(r, report))
	}
	if why != nil {
		if err := o.removeSplitter(r); err != nil {
			return nil, err
		}
		return nil, o.reportPlayAlong(r, splitterReport{why: &why.waiting})
	}
	needed := []string{newSinkClaim(r, wish.sinkWish).Name}
	locked, err := o.ensurePlayAlong(r, wish)
	if err != nil {
		return nil, err
	}
	if locked != nil {
		needed = append(needed, used...)
	}
	report, err := o.splitterReport(r, c)
	if err != nil {
		return nil, err
	}
	report.why = cmp.Or(locked, report.why)
	return needed, o.reportPlayAlong(r, report)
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
	const effect = "the song can't come back to the mixer"
	track, why := returnsOf(&from, play.BackingTrack, effect)
	if why != nil {
		return splitterWish{}, why
	}
	if len(track.Channels) == 0 && noChannels(&from, play.BackingTrack) {
		return because(reasonNoChannels, "The backing track %s of the Studio %s has no channels, so nobody can play a song on it", play.BackingTrack, r.Spec.Studio)
	}
	if why := returnNotReady(&from, track, effect, len(track.Channels) == 0); why != nil {
		return splitterWish{}, why
	}
	wish := splitterWish{sinkWish: sinkWish{track.Returns.Class, track.Returns.Selector}, returns: track.Returns.Channels, model: play.Model.Image}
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

// returnsOf finds a backing track that has returns. effect is what doesn't work
// without them.
func returnsOf(from *studio.Studio, name, effect string) (studio.BackingTrackStatus, *missing) {
	tracks, err := from.CurrentBackingTracks()
	if err != nil {
		return studio.BackingTrackStatus{}, &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	at := slices.IndexFunc(tracks, func(t studio.BackingTrackStatus) bool { return t.Name == name })
	if at < 0 {
		return studio.BackingTrackStatus{}, &missing{waiting: waiting{reasonBackingTrackNotFound, fmt.Sprintf("The Studio %s has no backing track named %s", from.Metadata.Name, name)}}
	}
	if tracks[at].Returns == nil {
		return studio.BackingTrackStatus{}, &missing{waiting: waiting{reasonNoReturn, fmt.Sprintf("The backing track %s of the Studio %s has no returns, so %s", name, from.Metadata.Name, effect)}}
	}
	return tracks[at], nil
}

// returnNotReady returns why no pod can have the Sink of a backing track, or
// nil. incomplete is true when something else of the track is missing, which the
// condition of the Studio explains too.
func returnNotReady(from *studio.Studio, track studio.BackingTrackStatus, effect string, incomplete bool) *missing {
	ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady)
	if track.Returns.Sink != "" && !incomplete && (ready.Status == conditions.True || ready.Reason != reasonSinkNotReady) {
		return nil
	}
	return &missing{waiting: waiting{reasonReturnNotReady, fmt.Sprintf("%s. The Studio %s says: %s", sentence(effect), from.Metadata.Name, ready.Message)}}
}

// claimsUsedBy returns the claims in the template of a Recorder's Deployment,
// and none when there is no such Deployment.
func (o *operator) claimsUsedBy(r *recording.Recorder, name string) []string {
	held, err := o.deployments.get(r.Metadata.Namespace, name)
	if err != nil || held == nil || !ownedBy(held, r.Metadata.UID) {
		return nil
	}
	return claimNames(held.Spec.Template.Spec)
}

func claimNames(spec corev1.PodSpec) []string {
	var names []string
	for _, each := range spec.ResourceClaims {
		if each.ResourceClaimName != nil {
			names = append(names, *each.ResourceClaimName)
		}
	}
	return names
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
	p, why, err := o.programPod(r, componentSplitter, splitterName(r), splitterContainer, reasonSplitterStarting)
	claim := ""
	if p != nil {
		if claims := claimNames(p.Spec); len(claims) > 0 {
			claim = claims[0]
		}
	}
	if why != nil {
		o.splitters.stop(r.Metadata.UID)
		return splitterReport{why: why, claim: claim}, err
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
	return strings.Join(append(notes, c.studioNotes(r)...), ". ")
}

// studioNotes returns what the Studio says about its backing tracks while they
// work.
func (c *cluster) studioNotes(r *recording.Recorder) []string {
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	if ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady); ready.Message != "" {
		return []string{fmt.Sprintf("The Studio %s says: %s", r.Spec.Studio, ready.Message)}
	}
	return nil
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
