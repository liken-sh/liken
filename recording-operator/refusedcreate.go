package main

// A create that the API server refused, for example because of a quota or
// because an admission policy doesn't allow the pod. Nobody but the
// operator sees that answer, so it goes into the session's condition.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// refusedCreate is an answer that proves that the object wasn't created.
type refusedCreate struct {
	// object is the kind and the name.
	object string
	err    error
}

func (e *refusedCreate) Error() string {
	return fmt.Sprintf("the API server refused the %s: %s", e.object, apiMessage(e.err))
}

func (e *refusedCreate) Unwrap() error { return e.err }

// refuses reports whether an answer proves that a write changed nothing.
// Only a status of 4xx does. After a timeout or a 5xx, the API server can
// have carried out the write.
func refuses(status int) bool { return status >= 400 && status <= 499 }

// createObject sends a create, and decodes the answer into created unless
// that is nil.
//
// A 409 stays apiclient.ErrConflict, because
// it says that the object exists already.
func createObject(client *apiclient.Client, collection, object string, body []byte, created any) error {
	status := 0
	err := client.WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		RequestJSON(http.MethodPost, collection, body, created)
	if err == nil || errors.Is(err, apiclient.ErrConflict) || !refuses(status) {
		return err
	}
	return &refusedCreate{object: object, err: err}
}

// apiMessage returns the message of the API server's answer. The client's
// error has it inside the JSON of a Status, after the request's path.
func apiMessage(err error) string {
	text := err.Error()
	if _, body, found := strings.Cut(text, ": {"); found {
		var status struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte("{"+body), &status) == nil && status.Message != "" {
			return status.Message
		}
	}
	return text
}

// The wait before the operator sends a refused create again starts at
// firstRefusalDelay and doubles up to maxRefusalDelay. No event says that
// a quota has room again. Each attempt writes the status, so refusals in a
// row can't keep the first pace.
const (
	firstRefusalDelay = 30 * time.Second
	maxRefusalDelay   = 5 * time.Minute
)

// refusal is how often the API server refused a session's creates in a
// row, and when the next one is due. It is only in memory, so an operator
// that restarts tries at once.
type refusal struct {
	// condition is the one that reports the refused object. An archive Job
	// doesn't wait because the session's pod was refused.
	condition string
	delay     time.Duration
	until     time.Time
	// why is only for the player, the tuner, the chord finder, and the conductor, whose
	// conditions can have another reason too.
	why *waiting
}

// refusedLately reports whether the next create has to wait.
func (o *operator) refusedLately(uid, condition string) bool {
	last := o.refusals[uid]
	if last.condition != condition || !time.Now().Before(last.until) {
		return false
	}
	o.wakeAt(last.until)
	return true
}

func (o *operator) backOff(uid, condition string) {
	last := o.refusals[uid]
	delay := firstRefusalDelay
	if last.condition == condition {
		delay = min(2*last.delay, maxRefusalDelay)
	}
	o.refusals[uid] = refusal{condition: condition, delay: delay, until: time.Now().Add(delay)}
	o.wakeAt(time.Now().Add(delay))
}

// refusalIn returns what to tell people about a refused create, and nil
// for any other error.
func refusalIn(err error) *waiting {
	var refused *refusedCreate
	if !errors.As(err, &refused) || errors.Is(err, apiclient.ErrNamespaceTerminating) {
		return nil
	}
	return &waiting{reasonCreateRefused, fmt.Sprintf("%s. The operator tries again, at first after %s and later every %s", sentence(refused.Error()), firstRefusalDelay, maxRefusalDelay)}
}

// reportRefusal writes the refusal in err to Capturing, and any other error is
// returned.
func (o *operator) reportRefusal(r *recording.Recording, err error) error {
	why := refusalIn(err)
	if why == nil {
		return err
	}
	o.backOff(r.Metadata.UID, conditionCapturing)
	o.log("the Recording %s/%s: %v", r.Metadata.Namespace, r.Metadata.Name, err)
	return o.waitToCapture(r, why)
}

// reportRefusalOf writes it to the condition of one set of files.
func (o *operator) reportRefusalOf(r *recording.Recording, of fileSet, err error) error {
	why := refusalIn(err)
	if why == nil {
		return err
	}
	o.backOff(of.key(r), of.condition)
	o.log("the %s of the Recording %s/%s: %v", of.noun, r.Metadata.Namespace, r.Metadata.Name, err)
	return o.update(r, nil, of.failed(*why))
}

// createRecorder creates the recorder's pod, and returns false when
// another object has its name.
//
// The status says that the pod can exist before the create is sent. If the
// operator ended between the two in the other order, the pod could record
// for hours and be gone before anyone looked, and the next operator would
// take the session for one without audio.
func (o *operator) createRecorder(r *recording.Recording, wanted *pod) (bool, error) {
	before := r.Status.Recorder
	if before == "" {
		if err := o.setRecorder(r, recording.RecorderCreated); err != nil {
			return false, err
		}
	}
	created, err := o.pods.create(wanted)
	var refused *refusedCreate
	if created || err != nil && !errors.As(err, &refused) {
		return created, err
	}
	return false, errors.Join(err, o.setRecorder(r, before))
}
