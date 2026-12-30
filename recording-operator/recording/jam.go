package recording

// What a session knows about the clock that somebody played to. The conductor of a
// Recorder with spec.clock sends that clock (clock.go).

// ClockOf says whose clock a session belongs to.
type ClockOf struct {
	// Recorder is the name of a Recorder in the same namespace.
	Recorder string `json:"recorder"`
}

// TempoChange is a beat of the clock from which on the session has a tempo. The
// first one of a session is the first bar that begins in its files. Each of the
// others is a start of the clock, a beat with another tempo or meter, or a beat of the
// same tempo from which on the bars are at another place in the files. That happens
// when the interface was silent for a moment.
type TempoChange struct {
	// Frame is the frame of the files with that beat.
	Frame int64 `json:"frame"`

	Tempo

	// StartAt names the start of the clock: the spec.clock.startAt of the
	// Recorder.
	StartAt string `json:"startAt"`

	// Bar counts the bars since that start, where 0 is the count-in, and Beat the
	// beats of the bar from 1.
	Bar  int `json:"bar"`
	Beat int `json:"beat"`

	// EndFrame is where the clock stopped, with no beat at it or later. Only the
	// last entry of a start has it. Without it, the beats go on until the next
	// entry or the end of the files.
	EndFrame *int64 `json:"endFrame,omitempty"`
}

// OneTempo returns the only tempo that a session has from its first sound on, and
// nil when it has none or several. Where only the place of the bars changed, the first
// entry counts, with the end of the last one.
func (s Status) OneTempo(sound int64) *TempoChange {
	entries := s.OneClock(sound)
	if len(entries) == 0 {
		return nil
	}
	only := entries[0]
	only.EndFrame = entries[len(entries)-1].EndFrame
	return &only
}

// OneClock returns the entries of that tempo. All after the first are places at which
// the bars moved, because the files have less sound than time passed, or more. A second
// start of the clock counts as another tempo, because its bars don't follow from the
// first. A start that somebody stopped before the first sound doesn't count: nobody
// played to it. A sound of 0 leaves none out.
func (s Status) OneClock(sound int64) []TempoChange {
	unplayed := map[string]bool{}
	for _, change := range s.Tempo {
		if change.EndFrame != nil && *change.EndFrame <= sound {
			unplayed[change.StartAt] = true
		}
	}
	var only []TempoChange
	for _, held := range s.Tempo {
		switch {
		case unplayed[held.StartAt]:
		case len(only) == 0 || held.StartAt == only[0].StartAt && held.Tempo == only[0].Tempo:
			only = append(only, held)
		case s.Frames == 0 || held.Frame < s.Frames:
			return nil
		}
	}
	return only
}
