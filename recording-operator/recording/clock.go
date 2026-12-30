package recording

// Clock lets somebody start a MidiClock that has the speed of an audio
// interface, so that sequencers play in time with what the studio records.
// SendsClock reads it.
//
// Every field is optional. The keys write all but Name and Playback, with a field
// manager of their own, so those stay behind alone when somebody takes clock out
// of the manifest that they applied. That has to be valid.
type Clock struct {
	// Name is the name of a MidiClock.
	Name string `json:"name,omitempty"`
	// Playback is the name of an entry of the Studio's playback, whose
	// interface gives the clock its speed.
	Playback string `json:"playback,omitempty"`

	Tempo

	// Loop has the chords that the Sequencers follow.
	Loop *Loop `json:"loop,omitempty"`

	// StartAt is an RFC 3339 time. The clock starts when it's new and close to
	// the present, and stops when somebody takes it away.
	StartAt string `json:"startAt,omitempty"`
	// StopImmediately stops the clock without waiting for the end of the bar.
	StopImmediately bool `json:"stopImmediately,omitempty"`

	// Sequencers has the names of Sequencers in the order of their rows on the page.
	// The others come after them, by their names.
	Sequencers []string `json:"sequencers,omitempty"`
}

// Tempo is how fast a clock goes, and in which meter. BeatsPerMinute counts the
// beats of the meter, so it counts eighths in 6/8.
type Tempo struct {
	BeatsPerMinute float64 `json:"beatsPerMinute,omitempty"`
	Beats          int     `json:"beats,omitempty"`
	Unit           int     `json:"unit,omitempty"`
}

// Or returns the tempo with the values of another one for what is missing.
func (t Tempo) Or(other Tempo) Tempo {
	if t.BeatsPerMinute == 0 {
		t.BeatsPerMinute = other.BeatsPerMinute
	}
	if t.Beats == 0 {
		t.Beats = other.Beats
	}
	if t.Unit == 0 {
		t.Unit = other.Unit
	}
	return t
}

// UsualTempo is what a clock plays for which nobody chose anything.
var UsualTempo = Tempo{BeatsPerMinute: 100, Beats: 4, Unit: 4}

// SendsClock returns the settings of the clock, and nil when there is none. It
// needs no screen, because kubectl can start a clock too.
func (s RecorderSpec) SendsClock() *Clock {
	if s.Clock == nil || s.Clock.Name == "" || s.Clock.Playback == "" {
		return nil
	}
	return s.Clock
}

// ClockStatus is what the clock does.
type ClockStatus struct {
	Running bool `json:"running"`

	// Tempo is what plays. It is empty while the clock doesn't run.
	Tempo

	// StartAt is the last spec.clock.startAt that was acted on or refused.
	StartAt string `json:"startAt,omitempty"`

	// Reason and Message say why that one doesn't run, when nobody stopped it.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// LastStart is what became of the last start in a ClockStatus.
type LastStart struct {
	StartAt string `json:"startAt"`
	// Running is true when the conductor said last that the clock ran or was about to.
	// Without it and without a reason, somebody stopped the clock.
	Running bool   `json:"running"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}
