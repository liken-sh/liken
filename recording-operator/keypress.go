package main

// What a press of the space bar does. It ends the session on the screen,
// whoever started it, and starts one when there is none. While a session
// stops, a press does nothing.
//
// A press acts now or not at all. A request that fails is reported on the
// screen and never sent again, because a session that starts minutes later
// would record people who don't expect it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// bounce is how long the key does nothing after a press that counted.
	// The watch can show the result of a press within milliseconds, so that
	// alone wouldn't stop a double press from starting a session and ending
	// it.
	bounce = time.Second

	// pressTimeout limits the requests of one press.
	pressTimeout = 5 * time.Second

	// pressLimit is how long the key waits for the watch to show the result
	// of a press. After it, the key works again.
	pressLimit = 10 * time.Second

	// complaintTime is how long the screen says that a press had no effect.
	complaintTime = 30 * time.Second
)

// press is a press that counted. It has no answer while its requests are
// under way.
type press struct {
	at     time.Time
	answer *answer
}

// answer is the result of a press's requests.
type answer struct {
	// created is the name of the Recording that the press asked for, and
	// ended is the UID of the one that it ended.
	created, ended string
	// unseen means that the created Recording is somebody else's, which the
	// API server has and the watch hasn't shown. The screen is wrong until it
	// does.
	unseen bool
	// complaint is why the press failed.
	complaint string
	// cantStart means that no session can start now, which the API server
	// has and the screen doesn't show yet.
	cantStart bool
}

// asked reports whether the press can have changed something.
func (a answer) asked() bool { return a.created != "" || a.ended != "" }

// visible reports whether the objects show what the press changed.
func (a answer) visible(recordings []recording.Recording) bool {
	if a.created != "" {
		return slices.ContainsFunc(recordings, func(r recording.Recording) bool { return r.Metadata.Name == a.created })
	}
	return !slices.ContainsFunc(recordings, func(r recording.Recording) bool { return r.Metadata.UID == a.ended && r.Active() })
}

// waits reports whether the key does nothing because of this press. After a
// failure, a person can press again at once.
func (p press) waits() bool {
	return p.answer == nil || p.answer.complaint == "" && time.Since(p.at) < pressLimit
}

// lost reports whether the watch doesn't show what the API server has. It
// had the time to show the result of an accepted press.
func (p press) lost() bool {
	return p.answer != nil && (p.answer.unseen || p.answer.complaint == "" && time.Since(p.at) >= pressLimit)
}

// presser sends the requests of a press.
type presser struct {
	client              *apiclient.Client
	namespace, recorder string
	log                 func(string)
}

// act decides and sends. watched is what the watch shows, or nil when that
// can be out of date. last is the answer of an earlier press whose result
// never arrived. When the API server has that result, this press wants what
// that one did, because the screen has not shown a change since.
//
// Only the end of the session that the watch shows needs no other read. A
// watch can be behind although it looks healthy, and a Recording that is
// created during a session waits for that one to end. It would then start by
// itself, when nobody expects it. So act reads the API server before it
// creates one.
func (p presser) act(ctx context.Context, at time.Time, watched *sight, last answer) answer {
	ctx, cancel := context.WithTimeout(ctx, pressTimeout)
	defer cancel()
	client := p.client.WithContext(ctx)
	now := watched
	if watched == nil || watched.shown == nil {
		held, err := readObjects(client, p.namespace)
		if err != nil {
			p.log(fmt.Sprintf("reading the studio for a key press: %v", err))
			return answer{complaint: complain(err)}
		}
		if last.ended != "" && last.visible(held.recordings) {
			return answer{ended: last.ended}
		}
		seen := see(p.namespace, p.recorder, held)
		now = &seen
	}
	if watched != nil && watched.shown == nil && now.shown != nil {
		// The person saw Ready and didn't ask to end this session.
		p.log(fmt.Sprintf("a key press starts nothing, because the Recording %s is there already", now.shown.Metadata.Name))
		return answer{created: now.shown.Metadata.Name, unseen: true}
	}
	if held := now.active(); held != nil {
		if held.Metadata.Name == last.created {
			return answer{created: last.created}
		}
		return p.disarm(client, held)
	}
	if now.shown != nil {
		// The screen says Stopping and offers no start. A person who presses
		// again then means to stop, and a new session would record a room
		// where everybody thinks that they are done. It couldn't start yet
		// either, because the recorder still has the interface.
		p.log(fmt.Sprintf("a key press does nothing while the Recording %s stops", now.shown.Metadata.Name))
		return answer{}
	}
	if now.recorder == nil {
		// The screen already says so.
		p.log(fmt.Sprintf("a key press can't start a session, because the Recorder %s doesn't exist", p.recorder))
		return answer{}
	}
	if now.blocked != "" {
		// A Recording that waits would start by itself when the cause is gone.
		p.log("a key press can't start a session: " + now.blocked)
		if watched != nil && watched.blocked != "" {
			// The screen already says so, and stops when the cause is gone.
			return answer{}
		}
		return answer{complaint: messageNoStart + now.blocked, cantStart: true}
	}
	return p.create(client, now.recorder, at)
}

// disarm ends a session. The UID makes the API server refuse the patch when
// another Recording has the name by now.
func (p presser) disarm(client *apiclient.Client, r *recording.Recording) answer {
	body, _ := json.Marshal(map[string]any{"metadata": map[string]any{"uid": r.Metadata.UID}, "spec": map[string]any{"armed": false}})
	status := 0
	err := client.WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		Request(http.MethodPatch, recording.Path(p.namespace, r.Metadata.Name), "application/merge-patch+json", body, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return answer{}
	}
	if err != nil {
		p.log(fmt.Sprintf("disarming the Recording %s: %v", r.Metadata.Name, err))
		result := answer{complaint: complain(err)}
		if !refuses(status) {
			// The session can have ended although the answer got lost.
			result.ended = r.Metadata.UID
		}
		return result
	}
	p.log(fmt.Sprintf("a key press ended the Recording %s", r.Metadata.Name))
	return answer{ended: r.Metadata.UID}
}

func (p presser) create(client *apiclient.Client, from *recording.Recorder, at time.Time) answer {
	wanted := from.NewRecording(sessionName(from, at))
	if from.Spec.PlaysAlong() != nil {
		wanted.Spec.PlayAlong = &recording.BackingOf{Recorder: from.Metadata.Name}
	}
	return p.send(client, wanted)
}

// send creates a Recording.
func (p presser) send(client *apiclient.Client, wanted *recording.Recording) answer {
	body, err := json.Marshal(wanted)
	if err != nil {
		return answer{complaint: complain(err)}
	}
	name := wanted.Metadata.Name
	if err := createObject(client, recording.RecordingsIn(p.namespace), "Recording "+name, body, nil); err != nil {
		p.log(fmt.Sprintf("creating the Recording %s: %v", name, err))
		result := answer{complaint: complain(err)}
		if !inTheWay(err) {
			// The Recording can exist although the answer got lost.
			result.created = name
		}
		return result
	}
	p.log(fmt.Sprintf("a key press created the Recording %s", name))
	return answer{created: name}
}

// inTheWay reports whether the API server refused a create for good.
func inTheWay(err error) bool {
	var refused *refusedCreate
	return errors.As(err, &refused) || errors.Is(err, apiclient.ErrConflict)
}

// complain returns what the screen says about a press that failed.
func complain(err error) string {
	var refused *refusedCreate
	if errors.As(err, &refused) {
		return "The key press had no effect. " + sentence(refused.Error())
	}
	if errors.Is(err, apiclient.ErrConflict) {
		return "The key press had no effect, because the Recording changed at the same moment. Press it again"
	}
	if message := apiMessage(err); message != err.Error() {
		return "The key press had no effect. The API server refused it: " + message
	}
	return "The key press had no effect, because the API server didn't answer. Press it again"
}

// sessionName returns the name of the session that starts at a time, such
// as practice-2026-12-21-191502. The name of the Recorder's pod and of the
// archive's Jobs are made from it, so it has the limit of a label.
func sessionName(r *recording.Recorder, at time.Time) string {
	where, err := zone(r.Spec.TimeZone)
	if err != nil {
		where = time.UTC
	}
	suffix := at.In(where).Format("-2006-01-02-150405")
	return shorten(r.Metadata.Name, maxChildName-len(suffix)) + suffix
}
