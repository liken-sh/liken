package main

// NotesCaptured, the condition of a session whose Studio has instruments.
// It says what is missing from the notes. Neither the phase nor any other
// condition depends on it.

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// These are reasons of the recorder that every session has for a moment.
const (
	recorderStarting = "Starting"
	recorderStopped  = "Stopped"
)

func notesCaptured(status conditions.Status, why waiting) conditions.Condition {
	return conditions.Condition{Type: conditionNotesCaptured, Status: status, Reason: why.reason, Message: why.message}
}

// noteState is what the recorder says about the notes of one instrument.
type noteState struct {
	Capturing bool   `json:"capturing"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
	Count     int64  `json:"count"`
	// Lost is how often messages were lost, because a cable overflowed.
	Lost int64 `json:"lost"`
}

// notesDiffer reports whether a person would care about the change from one
// list to the next. The count grows with each key.
func notesDiffer(a, b map[string]noteState) bool {
	return !maps.EqualFunc(a, b, func(x, y noteState) bool {
		return x.Capturing == y.Capturing && x.Reason == y.Reason && (x.Lost > 0) == (y.Lost > 0)
	})
}

// notesNow returns the condition of an armed session. It is empty for a
// session without instruments, and when the last condition still holds.
// now is the session's Capturing condition.
func notesNow(r *recording.Recording, now conditions.Condition, heard reading) []conditions.Condition {
	if r.Status.Snapshot == nil || len(r.Status.Snapshot.Instruments) == 0 {
		return nil
	}
	if len(heard.claimed) == 0 && gaveUp(r) {
		return nil
	}
	if heard.state == nil && heard.failure == nil && !unanswered[now.Reason] {
		// The operator has just started, and keeps what the last process
		// heard from this recorder (lastHeard).
		return nil
	}
	next := judgeNotes(r, heard)
	if next.Reason == recorderStopped {
		// The end of a session is no fault of its notes.
		return nil
	}
	return []conditions.Condition{next}
}

func judgeNotes(r *recording.Recording, heard reading) conditions.Condition {
	if heard.failure != nil {
		return notesCaptured(conditions.Unknown, waiting{reasonNotesPending, "The operator can't read the state of the recorder. It may still be saving notes"})
	}
	if heard.state == nil {
		return notesCaptured(conditions.Unknown, waiting{reasonNotesPending, "No recorder has reported about the notes yet"})
	}
	missing := portNames(r, func(p recording.Port) bool { return !slices.Contains(heard.claimed, p.Request) })
	saved := portNames(r, func(p recording.Port) bool { return slices.Contains(heard.claimed, p.Request) })
	switch {
	case saved == "" && missing == "":
		return notesCaptured(conditions.False, waiting{reasonNoPorts, "The Studio had no MIDI port for its instruments when the session started. Its InstrumentsReady condition says why. The audio isn't affected"})
	case saved == "":
		return notesCaptured(conditions.False, waiting{reasonNoPorts, fmt.Sprintf("The recorder has no MIDI port, because these couldn't be claimed when it started: %s. The audio isn't affected", missing)})
	case len(heard.state.Notes) == 0:
		return notesCaptured(conditions.Unknown, waiting{reasonNotesPending, "The recorder hasn't reported about the notes yet"})
	}
	names := slices.Sorted(maps.Keys(heard.state.Notes))
	for _, name := range names {
		if instrument := heard.state.Notes[name]; !instrument.Capturing {
			reason := instrument.Reason
			if reason == "" || reason == recorderStarting {
				return notesCaptured(conditions.Unknown, waiting{reasonNotesPending, "The recorder hasn't opened the MIDI ports yet"})
			}
			message := fmt.Sprintf("The recorder doesn't save the notes of %s", name)
			if instrument.Message != "" {
				message += ": " + instrument.Message
			}
			return notesCaptured(conditions.False, waiting{reason, message})
		}
	}
	if missing != "" {
		return notesCaptured(conditions.False, waiting{reasonPortsMissing, fmt.Sprintf("The recorder saves the notes of %s. These ports couldn't be claimed when it started: %s", saved, missing)})
	}
	for _, name := range names {
		if heard.state.Notes[name].Lost > 0 {
			return notesCaptured(conditions.False, waiting{reasonNotesLost, fmt.Sprintf("The recorder saves the notes of %s, and some messages of %s were lost", saved, name)})
		}
	}
	return notesCaptured(conditions.True, waiting{reasonSavingNotes, "The recorder saves the notes of " + saved})
}

// archivedNotes is what the archive's report says about one instrument. A
// reason means that the archive doesn't have its MIDI file.
type archivedNotes struct {
	Instrument string `json:"instrument"`
	Count      int64  `json:"count"`
	Lost       int64  `json:"lost"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
}

// notesAfter returns the condition of a session that is archived. A fault
// during the session stays, because it says more than the report.
func notesAfter(r *recording.Recording, report []archivedNotes) []conditions.Condition {
	held, found := conditions.Find(r.Status.Conditions, conditionNotesCaptured)
	if !found || held.Status == conditions.False || len(report) == 0 {
		return nil
	}
	files, fault := notesFiles(report)
	if fault != nil {
		return []conditions.Condition{notesCaptured(conditions.False, *fault)}
	}
	return []conditions.Condition{notesCaptured(conditions.True, waiting{reasonSavingNotes, "The archive has " + strings.Join(files, ", ")})}
}

// notesFiles returns the MIDI files that the archive has, each with how many notes
// it has, and what is wrong with the first one that lacks something.
func notesFiles(report []archivedNotes) ([]string, *waiting) {
	var files []string
	for _, each := range report {
		if each.Reason != "" {
			return nil, &waiting{each.Reason, fmt.Sprintf("The archive has no MIDI file of %s that the recorder wrote: %s", each.Instrument, each.Message)}
		}
		files = append(files, fmt.Sprintf("%s.mid with %s", each.Instrument, count(int(each.Count), "note")))
	}
	for _, each := range report {
		if each.Lost > 0 {
			return nil, &waiting{reasonNotesLost, fmt.Sprintf("The archive has %s, and some messages of %s were lost", strings.Join(files, ", "), each.Instrument)}
		}
	}
	return files, nil
}
