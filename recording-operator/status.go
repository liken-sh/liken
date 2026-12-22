package main

// Writing the status of a Recording. Each step of a pass that learns
// something calls update with the fields and conditions that it learned,
// and update writes them when they differ from what the status has.

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// update applies change to the status, sets the wanted conditions, and
// writes the result unless nothing changed. r has the new status
// afterward. An object that was deleted during the pass is not an error.
func (o *operator) update(r *recording.Recording, change func(*recording.Status), wanted ...conditions.Condition) error {
	// The wanted conditions come from this generation. After a conflict,
	// the write goes to a newer copy, whose spec this pass hasn't read.
	generation, active := r.Metadata.Generation, r.Active()
	var posts []conditions.Condition
	path := recording.Path(r.Metadata.Namespace, r.Metadata.Name)
	written, err := informer.SettleStatus[recording.Recording](o.client, o.recordings, path, r, func(held *recording.Recording) bool {
		next := held.Status
		next.Conditions = slices.Clone(held.Status.Conditions)
		if change != nil {
			change(&next)
		}
		posts = setConditions(&next.Conditions, wanted, generation)
		next.Phase = phase(active && next.EndedAt == nil, next)
		if reflect.DeepEqual(held.Status, next) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = recording.APIVersion, recording.Kind, next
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
			o.announce(r, transition)
		}
	}
	return nil
}

// announce posts the Event of a condition's transition.
func (o *operator) announce(r *recording.Recording, transition conditions.Condition) {
	o.announceTo(reference(r), transition)
}

func (o *operator) announceTo(object events.ObjectReference, transition conditions.Condition) {
	if unannounced[transition.Reason] {
		return
	}
	bad := conditions.False
	if ordinary[transition.Reason] {
		bad = ""
	}
	o.recorder.Transition(object, transition, bad)
}

func reference(r *recording.Recording) events.ObjectReference {
	return events.ObjectReference{
		APIVersion: recording.APIVersion, Kind: recording.Kind,
		Namespace: r.Metadata.Namespace, Name: r.Metadata.Name, UID: r.Metadata.UID,
	}
}

func phase(active bool, status recording.Status) recording.Phase {
	archived, _ := conditions.Find(status.Conditions, conditionArchived)
	switch {
	case active && status.StartedAt != nil:
		return recording.Capturing
	case active:
		return recording.Pending
	case archived.Status == conditions.True:
		return recording.Finished
	}
	return recording.Archiving
}

// setConditions sets the wanted conditions in a list, and returns the
// ones that transitioned.
func setConditions(list *[]conditions.Condition, wanted []conditions.Condition, generation int64) (transitioned []conditions.Condition) {
	for _, condition := range wanted {
		condition.ObservedGeneration = generation
		condition.Message = cut(condition.Message, maxMessage)
		condition.LastTransitionTime = time.Now().UTC().Truncate(time.Second)
		if conditions.Set(list, condition) {
			transitioned = append(transitioned, condition)
		}
	}
	return transitioned
}

// maxMessage is the maxLength of a condition's message in the CRD. The API
// server refuses a whole status write for one that is longer. It counts
// characters, and cut counts bytes, which are never fewer.
const maxMessage = 32768

// cut returns the start of text, at most limit bytes long, and ends it
// with "..." when it is shortened. It never splits a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit - len("...")
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "..."
}

func capturing(status conditions.Status, why waiting) conditions.Condition {
	return conditions.Condition{Type: conditionCapturing, Status: status, Reason: why.reason, Message: why.message}
}

func archived(status conditions.Status, why waiting) conditions.Condition {
	return conditions.Condition{Type: conditionArchived, Status: status, Reason: why.reason, Message: why.message}
}

// continuous returns the Continuous condition for a session that has
// audio. covered says which part of the session it is about. Audio that
// never arrived at the end is no gap, because no sample came after it.
func continuous(gaps int, frames, sampleRate int64, covered string) conditions.Condition {
	c := conditions.Condition{Type: conditionContinuous, Status: conditions.True, Reason: reasonNoGaps, Message: "The recording has no gaps " + covered}
	if gaps > 0 {
		c.Status, c.Reason = conditions.False, reasonGapsRecorded
		c.Message = fmt.Sprintf("The recording has %s %s, with a total length of %s. The tracks are silent there", count(gaps, "gap"), covered, length(frames, sampleRate, time.Millisecond))
	}
	return c
}

func count(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", number, noun)
}

// length returns how long a number of frames is, rounded to a unit.
func length(frames, sampleRate int64, unit time.Duration) string {
	if sampleRate <= 0 {
		return "0s"
	}
	return duration(frames, sampleRate).Round(unit).String()
}

func duration(frames, sampleRate int64) time.Duration {
	seconds := time.Duration(frames/sampleRate) * time.Second
	return seconds + time.Duration(frames%sampleRate)*time.Second/time.Duration(sampleRate)
}
