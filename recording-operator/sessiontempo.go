package main

// The tempo of a session. The conductor says on the clock of the Sink when the
// tempo changed (recorder/CONDUCTOR.md), and the recorder which frame of its files
// belongs to a moment (recorder/README.md, The clock in the state). This file joins
// the two and writes status.tempo.
//
// Each change is converted once, soon after it happened, because the crystals of
// the interface and of the machine drift apart. A session needs none of this. When
// something here is missing, status.tempo is shorter, and nothing else changes.

import (
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// tempoReach is how far a moment can be from the one that the recorder told, to be
// converted by the time between them. Two crystals can differ by 100 parts per
// million, so that is wrong by up to 6 ms. A bar has at most 48 seconds.
const tempoReach = time.Minute

// jam is what the two programs said last.
type jam struct {
	said  conductorState
	files filesClock
	// rate is the sample rate of the files.
	rate int64
}

// noteTempo adds the changes of the tempo that aren't in the status yet.
func (o *operator) noteTempo(r *recording.Recording, c *cluster) error {
	if r.Spec.Clock == nil || !r.Active() || len(r.Status.Tempo) >= mostChanges {
		return nil
	}
	from := c.recorders[r.Metadata.Namespace+"/"+r.Spec.Clock.Recorder]
	if from == nil {
		return nil
	}
	said := o.conductors.newest(from.Metadata.UID)
	if said == nil || len(said.Changes) == 0 {
		return nil
	}
	if together, err := o.onOneMachine(r, from); err != nil || !together {
		return err
	}
	files, rate := o.readers.clock(r.Metadata.UID)
	next := r.Status.Tempo
	if files != nil && rate > 0 {
		next = jam{*said, *files, rate}.tempo(next)
	}
	if len(next) == 0 && said.runs() {
		// The first bar of the files begins by itself, and a new bar starts no
		// pass.
		o.wakeAt(time.Now().Add(lengthOfBar(said.Tempo) + time.Second))
	}
	return o.update(r, func(s *recording.Status) { s.Tempo = next[:min(len(next), mostChanges)] })
}

// onOneMachine reports whether the times of the two programs come from one clock.
// CLOCK_MONOTONIC is another one on each machine.
func (o *operator) onOneMachine(r *recording.Recording, from *recording.Recorder) (bool, error) {
	recorder, err := o.pods.get(r.Metadata.Namespace, childName(r, componentRecorder))
	conductor := o.newestPod(from.Metadata.Namespace, componentConductor, conductorName(from))
	if err != nil || recorder == nil || conductor == nil {
		return false, err
	}
	return recorder.Spec.NodeName == conductor.Spec.NodeName, nil
}

func lengthOfBar(t recording.Tempo) time.Duration {
	if t.BeatsPerMinute <= 0 {
		return 0
	}
	return time.Duration(float64(t.Beats) * 60 / t.BeatsPerMinute * float64(time.Second))
}

// tempo returns the entries of the status with what is new.
func (j jam) tempo(held []recording.TempoChange) []recording.TempoChange {
	next := append(slices.Clone(held), j.after(held)...)
	for index, change := range j.said.Changes {
		if !change.End {
			continue
		}
		at := len(next) - 1
		for at >= 0 && next[at].StartAt != change.Run {
			at--
		}
		if at < 0 || next[at].EndFrame != nil {
			continue
		}
		if frame, known := j.frameOf(index); known && rounded(frame) > next[at].Frame {
			next[at].EndFrame = new(rounded(frame))
		}
	}
	return next
}

// after returns the entries that follow the ones in the status.
func (j jam) after(held []recording.TempoChange) []recording.TempoChange {
	var found []recording.TempoChange
	var last recording.TempoChange
	next := 0
	if len(held) > 0 {
		last = held[len(held)-1]
		for index, change := range j.said.Changes {
			if !change.End && change.Run == last.StartAt && (change.Bar < last.Bar || change.Bar == last.Bar && change.Beat <= last.Beat) {
				next = index + 1
			}
		}
	} else {
		first, index := j.firstBar()
		if index < 0 {
			return nil
		}
		found, last, next = append(found, first), first, index+1
	}
	for index := next; index < len(j.said.Changes); index++ {
		change := j.said.Changes[index]
		if change.BeatsPerMinute <= 0 || change.Run == last.StartAt && change.Tempo == last.Tempo {
			// The first is the end of a run. In the second case, only the clock of
			// the Sink is another one, and the beats go on by time.
			continue
		}
		frame, known := j.frameOf(index)
		if !known || rounded(frame) <= last.Frame {
			continue
		}
		last = recording.TempoChange{Frame: rounded(frame), Tempo: change.Tempo, StartAt: change.Run, Bar: change.Bar, Beat: change.Beat}
		found = append(found, last)
	}
	return found
}

// firstBar returns the first bar that begins in the files, and the change that gave
// it its tempo, or -1 when no bar did.
func (j jam) firstBar() (recording.TempoChange, int) {
	for index, change := range j.said.Changes {
		frame, known := j.frameOf(index)
		if !known || change.BeatsPerMinute <= 0 {
			continue
		}
		beat := float64(j.rate) * 60 / change.BeatsPerMinute
		bar := change.Bar
		if change.Beat > 1 {
			frame += float64(change.Beats-change.Beat+1) * beat
			bar++
		}
		if missing := -frame - 0.5; missing > 0 {
			bars := math.Ceil(missing / (float64(change.Beats) * beat))
			frame += bars * float64(change.Beats) * beat
			bar += int(bars)
		}
		if j.began(index, bar, frame+beat/2) {
			return recording.TempoChange{Frame: rounded(frame), Tempo: change.Tempo, StartAt: change.Run, Bar: bar, Beat: 1}, index
		}
	}
	return recording.TempoChange{}, -1
}

// began reports whether a bar began before the next change or the end of the run.
// When nobody said where an earlier run ended, only its start counts.
func (j jam) began(index, bar int, before float64) bool {
	change := j.said.Changes[index]
	if bar == change.Bar {
		return true
	}
	if index == len(j.said.Changes)-1 {
		return j.said.Bar != nil && bar <= j.said.Bar.Number
	}
	next, known := j.frameOf(index + 1)
	return j.said.Changes[index+1].Run == change.Run && known && before < next
}

// frameOf returns the frame of the files at a change. The newest bar is only
// seconds old, and an older change of the same clock is counted back from it in
// frames, which the drift doesn't reach.
func (j jam) frameOf(index int) (float64, bool) {
	changes := j.said.Changes
	change, newest := changes[index], changes[len(changes)-1]
	for _, later := range changes[index+1:] {
		if later.Run != change.Run || later.NewClock {
			return j.frameAt(change.Nanoseconds)
		}
	}
	position, at := newest.Position, newest.Nanoseconds
	if bar := j.said.Bar; bar != nil && bar.Nanoseconds > at {
		position, at = bar.Position, bar.Nanoseconds
	}
	frame, known := j.frameAt(at)
	if known && position == change.Position {
		return frame, true
	}
	if !known || change.SampleRate <= 0 {
		return 0, false
	}
	return frame - float64(int64(position-change.Position))*float64(j.rate)/float64(change.SampleRate), true
}

func (j jam) frameAt(nanoseconds uint64) (float64, bool) {
	away := time.Duration(int64(nanoseconds) - j.files.Nanoseconds)
	return float64(j.files.Frame) + away.Seconds()*float64(j.rate), away.Abs() <= tempoReach
}

func rounded(frame float64) int64 { return int64(math.RoundToEven(frame)) }
