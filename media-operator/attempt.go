package main

import (
	"strconv"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// clockAnnotation is the version of the position that a Play starts at, set
// by the program that created the Play.
const clockAnnotation = "media.liken.sh/clock"

// The command container's environment is immutable and survives an
// operator restart between creating the pod and writing the Play's status.
// An older pod without an attempt keeps its existing wire format.
func podAttempt(pod *Pod) int64 {
	if pod == nil {
		return 0
	}
	for _, container := range pod.Spec.InitContainers {
		if container.Name != commandContainer {
			continue
		}
		for _, env := range container.Env {
			if env.Name != attemptVariable {
				continue
			}
			n, err := strconv.ParseInt(env.Value, 10, 64)
			if err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

type playbackAttempt struct {
	play, pod string
	number    int64
}

func assignment(play *Play, pod *Pod) playbackAttempt {
	a := playbackAttempt{play.Metadata.UID, play.Status.ActivePodUID, play.Status.Attempt}
	if n := podAttempt(pod); n > 0 && pod.Metadata.UID != "" {
		a.pod, a.number = pod.Metadata.UID, n
	}
	return a
}

func (a playbackAttempt) accepts(report playReport) bool {
	if report.PlayUID != "" && a.play != "" && report.PlayUID != a.play {
		return false
	}
	if a.number == 0 {
		return a.play == "" || report.Attempt == 0
	}
	// A pod running an older sidecar may report only the pod UID.
	if report.PlayUID == "" && report.Attempt == 0 && report.PositionVersion == "" {
		return report.Pod == a.pod
	}
	return report.PlayUID == a.play && report.Pod == a.pod && report.Attempt == a.number
}

// The MQTT reader starts before the first watch list. Verify any report
// that arrived during that gap before deriving Idle or resuming playback.
func (r *reports) assign(play *Play, pod *Pod) {
	key := runKey(play.Metadata.Namespace, play.Metadata.Name)
	a := assignment(play, pod)
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.assignments[key] = a
	if held, ok := r.latest[key]; ok && !a.accepts(held) {
		delete(r.latest, key)
		delete(r.ended, key)
	}
}

func playClock(play *Play) string {
	seed := play.Metadata.Annotations[clockAnnotation]
	if !progressclock.Acceptable(seed, time.Now()) {
		seed = ""
	}
	return max(seed, play.Status.PositionVersion)
}

// A retry can find a newer sample than the pass read. Never splice the
// old item's duration or position onto the newer observation.
func (s *PlayStatus) keepPosition(held PlayStatus) {
	if held.PositionVersion == "" {
		return
	}
	if held.PositionVersion > s.PositionVersion ||
		(held.PositionVersion == s.PositionVersion && (held.Item != s.Item || held.Position != s.Position)) {
		s.Item, s.Position, s.Duration, s.PositionVersion = held.Item, held.Position, held.Duration, held.PositionVersion
	}
}

// Save the observation while it still belongs to this attempt. Its
// replacement may take the same pod name and send its first report before
// the operator sees the pod through the watch.
func (o *operator) checkpoint(play *Play) error {
	latest := o.reports.latestFor(play.Metadata.Namespace, play.Metadata.Name)
	if latest == nil || latest.PositionVersion <= play.Status.PositionVersion || !assignment(play, nil).accepts(*latest) {
		return nil
	}
	status := play.Status
	foldReport(&status, latest)
	return writePlayStatus(o.client, o.view.plays.Versions, play, status)
}
