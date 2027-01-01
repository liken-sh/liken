package main

// The tempo of a session. The conductor says on the clock of the Sink when the
// tempo changed (recorder/CONDUCTOR.md), and the recorder which frame of its files
// belongs to a moment (recorder/README.md, The clock in the state). This file joins
// the two and writes status.tempo.
//
// Each change is converted once, soon after it happened, because the crystals of
// the interface and of the machine drift apart. A session needs none of this. When
// something here is missing, status.tempo is shorter or absent, and nothing else
// changes. It never has a bar where the clock had none.

import (
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// tempoReach is how far a moment can be from the one that the recorder told, to be
// converted by the time between them. Two crystals can differ by 100 parts per
// million, so that is wrong by up to 6 ms. A bar has at most 48 seconds.
const tempoReach = time.Minute

// crystals is how much two crystals can differ, as a part of the time.
const crystals = 100e-6

// clocksAgree is how many seconds two moments can be apart on the clocks of the Sink
// and of the machine besides, when the frames between them are of one clock.
const clocksAgree = 0.005

// movedBar is how many seconds the bars have to move at a new clock of the Sink to get
// an entry there. The files can have less sound than time passed, because the interface
// was silent before the new clock.
const movedBar = 0.005

// jam is what the two programs said last.
type jam struct {
	said conductorState
	// files is nil when no recorder answers any more.
	files *filesClock
	// rate is the sample rate of the files.
	rate int64
	// isActive is true while the recorder says more lines.
	isActive bool
}

// noteTempo adds the changes of the tempo that aren't in the status yet.
//
// Somebody can end the session while no operator runs. So it also looks at a session
// that has ended, until the first Job of the archive gets the tempo. Only what follows
// from an entry of the status counts then, because the recorder is going away.
//
// What the status has stays when this process heard the recorder until the end. It
// placed every change then, so one that it can't place came after the last frame.
func (o *operator) noteTempo(r *recording.Recording, c *cluster) error {
	if r.Spec.Clock == nil || len(r.Status.Tempo) >= mostChanges {
		return nil
	}
	active := r.Active()
	if !active && (len(r.Status.Tempo) == 0 || r.Status.Archive.Directory != "" || !hasFinalizer(r)) {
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
	next := r.Status.Tempo
	if active {
		if together, err := o.onOneMachine(r, from); err != nil || !together {
			return err
		}
		if files, rate := o.readers.clock(r.Metadata.UID); files != nil && rate > 0 {
			j := jam{*said, files, rate, true}
			next = j.tempo(j.replay(o.readers.missed(r.Metadata.UID), next))
			held, _ := conditions.Find(r.Status.Conditions, conditionCapturing)
			if held.Status == conditions.True && j.isAhead(len(said.Changes)-1) {
				// A line of the recorder starts no pass, and there is one each second.
				o.wakeAt(time.Now().Add(time.Second))
			}
		}
		if len(next) == 0 && said.runs() && !said.Changes[len(said.Changes)-1].Listening {
			// The first bar of the files begins by itself, and a new bar starts no
			// pass. The end of a count-in without one is a change, which does.
			o.wakeAt(time.Now().Add(lengthOfBar(said.Tempo) + time.Second))
		}
	} else if r.Status.SampleRate > 0 {
		files, _ := o.readers.clock(r.Metadata.UID)
		j := jam{*said, files, r.Status.SampleRate, false}
		next = j.tempo(j.replay(o.readers.missed(r.Metadata.UID), next))
		if len(next) == 0 && o.readers.savedFrames(r.Metadata.UID) > 0 {
			return nil
		}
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

// tempo returns the entries of the status with what is new. It returns none when the
// tempo changed or the clock stopped at a place that nobody can tell any more, because
// the bars would go on from the last entry as if it hadn't.
func (j jam) tempo(held []recording.TempoChange) []recording.TempoChange {
	next, index := slices.Clone(held), j.following(held)
	if len(held) == 0 {
		first, at := j.firstBar()
		if at < 0 {
			return nil
		}
		next, index = append(next, first), at+1
	}
	for ; index < len(j.said.Changes); index++ {
		change, last := j.said.Changes[index], &next[len(next)-1]
		isSameRun := change.Run == last.StartAt
		switch {
		case change.End && (!isSameRun || last.EndFrame != nil), !change.End && change.BeatsPerMinute <= 0, change.Listening:
			continue
		case isSameRun && change.Tempo == last.Tempo:
			// Only the clock of the Sink is another one. The beats go on by time.
			if !j.moved(index, *last) {
				continue
			}
		case j.isAhead(index):
			return next
		}
		frame, known := j.placeOf(index, *last)
		switch {
		case !known && j.recorderIsSilent():
			// Its next line can say where the change is.
			return next
		case !known && last.EndFrame == nil && (isSameRun || j.files != nil):
			return nil
		case !known || rounded(frame) <= last.Frame:
		case change.End:
			last.EndFrame = new(rounded(frame))
		default:
			next = append(next, recording.TempoChange{Frame: rounded(frame), Tempo: change.Tempo, StartAt: change.Run, Bar: change.Bar, Beat: change.Beat})
		}
	}
	return next
}

// isAhead reports whether a change has to wait for the next line of the recorder, because
// a new clock of the Sink came after the last line and no later than the change. The
// interface was silent before that, and the last line may not know yet how much sound is
// missing.
func (j jam) isAhead(index int) bool {
	return j.isActive && slices.ContainsFunc(j.said.Changes[:index+1], func(c conductorChange) bool {
		return c.NewClock && int64(c.Nanoseconds) > j.files.Nanoseconds
	})
}

// recorderIsSilent reports whether the recorder said nothing for longer than tempoReach
// before the newest moment of the conductor.
func (j jam) recorderIsSilent() bool {
	_, at := j.newest()
	return j.files != nil && time.Duration(int64(at)-j.files.Nanoseconds) > tempoReach
}

// newest returns the last moment that the conductor told, on both clocks.
func (j jam) newest() (position, nanoseconds uint64) {
	last := j.said.Changes[len(j.said.Changes)-1]
	if bar := j.said.Bar; bar != nil && bar.Nanoseconds > last.Nanoseconds {
		return bar.Position, bar.Nanoseconds
	}
	return last.Position, last.Nanoseconds
}

// following returns the index of the first change after the last entry of the status.
func (j jam) following(held []recording.TempoChange) int {
	if len(held) == 0 {
		return 0
	}
	return j.changeOf(held[len(held)-1]) + 1
}

// changeOf returns the last change up to the beat of an entry, or -1 when the
// conductor doesn't tell it any more.
func (j jam) changeOf(entry recording.TempoChange) int {
	found := -1
	for index, change := range j.said.Changes {
		if !change.End && change.Run == entry.StartAt && (change.Bar < entry.Bar || change.Bar == entry.Bar && change.Beat <= entry.Beat) {
			found = index
		}
	}
	return found
}

// moved reports whether a new clock of the Sink is at another place in the files than
// the beats say. An operator that was away can ask that long after the break, so the
// place is counted back from the newest bar. One with a later new clock can't show it,
// because the sound that is missing before that one counts too. So replay looks at each
// one with the line right after it. The recorder's gaps don't tell two of them apart: a
// loss that moves the bars is one that it logged no gap for (TOLERANCE in
// recorder/src/clock.rs). The recorder can tell a break before the conductor
// has the new clock for it. Small losses add up later, so the question counts only for a
// while after the break, or after this process came.
func (j jam) moved(index int, last recording.TempoChange) bool {
	change := j.said.Changes[index]
	frame, known := j.frameOf(index)
	if known && time.Duration(j.files.Nanoseconds-max(int64(change.Nanoseconds), j.files.since)) > tempoReach {
		return false
	}
	if !change.NewClock || !known || j.files.whole > int64(change.Nanoseconds) || slices.ContainsFunc(j.said.Changes[index+1:], func(c conductorChange) bool { return c.NewClock }) {
		return false
	}
	beats := float64((change.Bar-last.Bar)*last.Beats + change.Beat - last.Beat)
	byBeats := float64(last.Frame) + beats*float64(j.rate)*60/last.BeatsPerMinute
	return math.Abs(frame-byBeats) >= movedBar*float64(j.rate)
}

// follow notes the line before this one when the files missed sound between the two, and
// the moment of the first line.
func (f *filesClock) follow(last *filesClock, rate int64) {
	if f == nil {
		return
	}
	if last == nil {
		f.since = f.Nanoseconds
		return
	}
	f.whole, f.since = last.whole, last.since
	passed := time.Duration(f.Nanoseconds - last.Nanoseconds).Seconds()
	if passed*float64(rate)-float64(f.Frame-last.Frame) >= movedBar*float64(rate) {
		f.whole = last.Nanoseconds
	}
}

// firstBar returns the first bar that begins in the files, and the change that gave
// it its tempo, or -1 when no bar did. It also returns -1 when the files have other bars
// before it that nobody can place. The session would look as if it began here.
func (j jam) firstBar() (recording.TempoChange, int) {
	for index, change := range j.said.Changes {
		if j.isAhead(index) {
			break
		}
		frame, known := j.frameOf(index)
		if !known || change.BeatsPerMinute <= 0 || change.Listening {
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
			if j.hasOtherBars(index) {
				return recording.TempoChange{}, -1
			}
			return recording.TempoChange{Frame: rounded(frame), Tempo: change.Tempo, StartAt: change.Run, Bar: bar, Beat: 1}, index
		}
	}
	return recording.TempoChange{}, -1
}

// hasOtherBars reports whether the files have a bar of another start or another tempo
// before a change, at a place that nobody can tell.
func (j jam) hasOtherBars(before int) bool {
	at := j.said.Changes[before]
	for index, change := range j.said.Changes[:before] {
		if change.BeatsPerMinute <= 0 || change.Listening || change.Run == at.Run && change.Tempo == at.Tempo {
			continue
		}
		if _, known := j.frameOf(index); known || j.files == nil {
			continue
		}
		// The drift of the crystals can't make a whole bar out of nothing.
		since := time.Duration(int64(j.said.Changes[index+1].Nanoseconds) - j.files.Nanoseconds).Seconds()
		ended := float64(j.files.Frame)/float64(j.rate) + since
		if ended > lengthOfBar(change.Tempo).Seconds()+crystals*math.Abs(since) {
			return true
		}
	}
	return false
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

// placeOf returns the frame of the files at a change. Without the clock of the files,
// it counts on from an entry of the status.
func (j jam) placeOf(index int, last recording.TempoChange) (float64, bool) {
	if frame, known := j.frameOf(index); known {
		return frame, true
	}
	from := j.changeOf(last)
	if from < 0 || from >= index || !j.isOneClock(from, index) {
		return 0, false
	}
	start := j.said.Changes[from]
	rate := float64(start.SampleRate)
	beats := float64((last.Bar-start.Bar)*start.Beats + last.Beat - start.Beat)
	after := float64(int64(j.said.Changes[index].Position-start.Position)) - beats*rate*60/start.BeatsPerMinute
	return float64(last.Frame) + after*float64(j.rate)/rate, true
}

// frameOf returns the frame of the files at a change. The newest bar is only
// seconds old, and an older change of the same clock is counted back from it in
// frames, which the drift doesn't reach.
func (j jam) frameOf(index int) (float64, bool) {
	change := j.said.Changes[index]
	position, at := j.newest()
	frame, known := j.frameAt(at)
	if known && position == change.Position && at == change.Nanoseconds {
		return frame, true
	}
	if !j.isOneClock(index, len(j.said.Changes)-1) {
		return j.frameAt(change.Nanoseconds)
	}
	if !known {
		return 0, false
	}
	return frame - float64(int64(position-change.Position))*float64(j.rate)/float64(j.sinkRate(index)), true
}

// isOneClock reports whether the positions of two changes and of all between them count
// the frames of one clock. The conductor says so within a run. Another run can come
// from another conductor, so its positions have to agree with the time.
func (j jam) isOneClock(from, to int) bool {
	rate := j.sinkRate(from)
	if rate <= 0 {
		return false
	}
	for index := from + 1; index <= to; index++ {
		before, change := j.said.Changes[index-1], j.said.Changes[index]
		if change.NewClock || j.sinkRate(index) != rate {
			return false
		}
		if change.Run == before.Run {
			continue
		}
		frames := float64(int64(change.Position-before.Position)) / float64(rate)
		passed := time.Duration(int64(change.Nanoseconds - before.Nanoseconds)).Seconds()
		if math.Abs(frames-passed) > clocksAgree+crystals*passed {
			return false
		}
	}
	return true
}

// sinkRate returns the sample rate of the Sink at a change, or 0. The end of a run
// doesn't have it.
func (j jam) sinkRate(index int) int64 {
	run := j.said.Changes[index].Run
	for ; index >= 0 && j.said.Changes[index].Run == run; index-- {
		if change := j.said.Changes[index]; !change.End {
			return change.SampleRate
		}
	}
	return 0
}

func (j jam) frameAt(nanoseconds uint64) (float64, bool) {
	if j.files == nil {
		return 0, false
	}
	away := time.Duration(int64(nanoseconds) - j.files.Nanoseconds)
	return float64(j.files.Frame) + away.Seconds()*float64(j.rate), away.Abs() <= tempoReach
}

func rounded(frame float64) int64 { return int64(math.RoundToEven(frame)) }
