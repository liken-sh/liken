package main

// The warnings about the outbox of a session that still records. They are
// about what comes next, so Capturing stays True and only its message
// changes. A session that they end has a reason of its own, such as
// OutboxFull.

import (
	"fmt"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// lowSpace is how much audio the outbox has room for when the operator
	// reports that it is nearly full, which leaves time to disarm or to
	// make room. The report ends at enoughSpace, so that a file that comes
	// and goes near the limit doesn't change the status each time.
	lowSpace    = time.Hour
	enoughSpace = 70 * time.Minute

	// slowOver is how long the recorder has to go without a warning about
	// the disk before the operator stops reporting it.
	slowOver = 30 * time.Second

	// bytesPerSample is the size of a sample of 24 bits.
	bytesPerSample = 3
)

// outboxWarnings has what a person should hear about the outbox. The
// numbers behind both change each second, so the texts keep the ones of the
// moment when the warning started.
type outboxWarnings struct {
	// low is the text of the Event for an outbox that is nearly full.
	low string
	// slow is the recorder's message about a disk that falls behind, and
	// slowAt is when the recorder last had one.
	slow   string
	slowAt time.Time
}

// after returns the warnings that follow from the recorder's next state.
func (w outboxWarnings) after(next recorderState, tracks int, now time.Time) outboxWarnings {
	if room, known := next.room(tracks); known {
		switch {
		case w.low == "" && room < lowSpace:
			w.low = fmt.Sprintf("%.1f GiB free, which is room for %s of audio", float64(*next.OutboxFreeBytes)/(1<<30), count(int(room/time.Minute), "minute"))
		case room >= enoughSpace:
			w.low = ""
		}
	}
	switch {
	case next.Capturing && next.Message != "":
		w.slowAt = now
		if w.slow == "" {
			w.slow = next.Message
		}
	case now.Sub(w.slowAt) >= slowOver:
		w.slow = ""
	}
	return w
}

// differs reports whether a warning started or ended.
func (w outboxWarnings) differs(other outboxWarnings) bool {
	return w.low != other.low || w.slow != other.slow
}

// room returns how much more audio the outbox has space for, and false
// when the state doesn't say.
func (s recorderState) room(tracks int) (time.Duration, bool) {
	each := int64(tracks) * s.SampleRate * bytesPerSample
	if s.OutboxFreeBytes == nil || each <= 0 {
		return 0, false
	}
	return time.Duration(*s.OutboxFreeBytes/each) * time.Second, true
}

// warnOfOutbox returns the sentences to add to the message of Capturing,
// and posts one Event for each warning that started.
func (o *operator) warnOfOutbox(r *recording.Recording, heard reading) string {
	posted, now := o.warned[r.Metadata.UID], heard.outbox
	o.warned[r.Metadata.UID] = now
	text := ""
	if now.low != "" {
		text += fmt.Sprintf(". The outbox claim %s has room for less than an hour of audio", r.Spec.Outbox.ClaimName)
		if posted.low == "" {
			o.recorder.Warning(reference(r), eventOutboxLow, fmt.Sprintf("The outbox claim %s has %s", r.Spec.Outbox.ClaimName, now.low))
		}
	}
	if now.slow != "" {
		text += ". " + strings.TrimSuffix(now.slow, ".")
		if posted.slow == "" {
			o.recorder.Warning(reference(r), eventOutboxSlow, now.slow)
		}
	}
	return text
}
