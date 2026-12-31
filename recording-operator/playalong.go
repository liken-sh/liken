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

// settlePlayback takes the splitter, the player, the conductor, the tuner, and the
// chord finder of a Recorder one step further. After that, it removes the claims for a
// Sink that none of them needs.
func (o *operator) settlePlayback(r *recording.Recorder, c *cluster, mutes muteAccess) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	ofSplitter, splitting := o.settlePlayAlong(r, c, mutes)
	ofPlayer, playing := o.settleLayers(r, c, mutes)
	ofConductor, conducting := o.settleClock(r, c)
	ofTuner, tuning := tunerPod.settle(o, r, c)
	ofChords, naming := chordsPod.settle(o, r, c)
	if err := errors.Join(splitting, playing, conducting, tuning, naming); err != nil {
		// What the programs need isn't known now.
		return err
	}
	return o.removeClaims(r, componentSplitter, slices.Concat(ofSplitter, ofPlayer, ofConductor, ofTuner, ofChords)...)
}

// settlePlayAlong takes the splitter of a Recorder one step further, and
// returns the claims that it needs.
func (o *operator) settlePlayAlong(r *recording.Recorder, c *cluster, mutes muteAccess) ([]string, error) {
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
	if mutes.missing != nil {
		note := "The key S can't change between the phone and the split song: " + mutes.missing.message
		report.notes = strings.Join(slices.DeleteFunc([]string{report.notes, note}, func(each string) bool { return each == "" }), ". ")
	}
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
	at := slices.IndexFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == play.BackingTrack })
	if at < 0 {
		return because(reasonBackingTrackNotFound, "The Studio %s has no backing track named %s", r.Spec.Studio, play.BackingTrack)
	}
	const effect = "the song can't come back to the mixer"
	if from.Spec.BackingTracks[at].Playback == "" {
		return because(reasonNoPlayback, "The backing track %s of the Studio %s has no playback, so %s", play.BackingTrack, r.Spec.Studio, effect)
	}
	out, mixer, why := playbackOf(&from, from.Spec.BackingTracks[at].Playback, effect)
	if why != nil {
		return splitterWish{}, why
	}
	tracks, err := from.CurrentBackingTracks()
	if err != nil {
		return splitterWish{}, &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	var channels []studio.BackingChannel
	if at := slices.IndexFunc(tracks, func(t studio.BackingTrackStatus) bool { return t.Name == play.BackingTrack }); at >= 0 {
		channels = tracks[at].Channels
	}
	if len(channels) == 0 || slices.ContainsFunc(channels, func(c studio.BackingChannel) bool { return c.Source != mixer }) {
		ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady)
		return because(reasonBackingTrackNotReady, "The splitter can't hear the song. The Studio %s says: %s", r.Spec.Studio, ready.Message)
	}
	wish := splitterWish{sinkWish: sinkWish{out.Class, out.Selector}, returns: out.Channels, model: play.Model.Image}
	for _, channel := range channels {
		wish.captures = append(wish.captures, channel.Number)
	}
	resolved, _ := from.Status.SourceFor(mixer)
	wish.sourceNode = c.sources[resolved.Source].Status.NodeName
	if wish.sourceNode == "" {
		return splitterWish{}, &missing{waiting{reasonSourceNotReady, fmt.Sprintf("The Source of the backing track %s has no PipeWire node now, so the song can't be heard. Check that the mixer is on", play.BackingTrack)}, true}
	}
	return wish, nil
}

// playbackOf finds an entry of the Studio's playback that a pod can have, and
// the name of its Mixer. effect is what doesn't work without it.
func playbackOf(from *studio.Studio, name, effect string) (studio.PlaybackStatus, string, *missing) {
	because := func(reason, message string, values ...any) (studio.PlaybackStatus, string, *missing) {
		return studio.PlaybackStatus{}, "", &missing{waiting: waiting{reason, fmt.Sprintf(message, values...)}}
	}
	wanted := from.Spec.PlaybackNamed(name)
	if wanted == nil {
		return because(reasonPlaybackNotFound, "The Studio %s has no playback named %s, so %s", from.Metadata.Name, name, effect)
	}
	entries, err := from.CurrentPlayback()
	if err != nil {
		return studio.PlaybackStatus{}, "", &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	at := slices.IndexFunc(entries, func(p studio.PlaybackStatus) bool { return p.Name == name })
	if at < 0 || entries[at].Selector == "" {
		// The condition is about all entries. Its message names each one that has a
		// fault.
		ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionPlaybackReady)
		return because(reasonPlaybackNotReady, "%s. The Studio %s says: %s", sentence(effect), from.Metadata.Name, ready.Message)
	}
	return entries[at], wanted.Mixer, nil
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
	return strings.Join(append(notes, c.studioNotes(r, studio.ConditionBackingTracksReady, studio.ConditionPlaybackReady)...), ". ")
}

// studioNotes returns what some conditions of the Studio say while the parts that
// they are about work.
func (c *cluster) studioNotes(r *recording.Recorder, kinds ...string) []string {
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	var notes []string
	for _, kind := range kinds {
		if ready, _ := conditions.Find(from.Status.Conditions, kind); ready.Message != "" {
			notes = append(notes, ready.Message)
		}
	}
	if len(notes) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("The Studio %s says: %s", r.Spec.Studio, strings.Join(notes, ". "))}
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
