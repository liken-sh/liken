package main

// The result of a session's Job: the exit status and the termination
// message of its pod. recorder/README.md documents both, and
// recorder/testdata/report.json and report-failed.json are examples of
// the message.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The exit statuses of the recorder.
const (
	exitDone    = 0
	exitRetry   = 1
	exitRefused = 2
	exitPerson  = 3
)

type archiveReport struct {
	Directory  string       `json:"directory"`
	StartedAt  *time.Time   `json:"startedAt,omitempty"`
	SampleRate int64        `json:"sampleRate,omitempty"`
	Frames     int64        `json:"frames"`
	Gaps       int          `json:"gaps"`
	GapFrames  int64        `json:"gapFrames"`
	Archived   []string     `json:"archived"`
	Failed     []failedFile `json:"failed"`

	// Notes has the instruments of the session. A fault of the notes leaves
	// Complete true, because the audio is what a session is about.
	Notes []archivedNotes `json:"notes,omitempty"`

	// Complete is true when the run verified every file of the session in
	// the archive.
	Complete bool `json:"complete"`

	// Shortened is true when the kubelet's limit for the message left no
	// room for the whole lists.
	Shortened bool `json:"shortened,omitempty"`
}

type failedFile struct {
	// File is empty for a failure of the whole session.
	File    string `json:"file,omitempty"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// permanent has the reasons of the failures that only a person can fix.
var permanent = map[string]bool{"NameConflict": true, reasonMissing: true, "UnknownFile": true}

// outcome is how a Job ended. failure is nil when it succeeded.
type outcome struct {
	// report is nil when the pod left none, for example because somebody
	// deleted it.
	// job is the Job of a success.
	job    *job
	report *archiveReport
	// finder is the termination message of the container that named chords.
	finder string
	// unread is why a success has no report.
	unread  string
	failure *waiting
	// person is true for a failure that a person has to fix first.
	person bool
	// again is true when the next Job is another one, and doesn't have to wait.
	again bool
	// missing is how much of the session's start the archive lacks.
	missing time.Duration
}

// ended reports whether a Job has finished, and whether it succeeded.
func (j *job) ended() (ended, succeeded bool) {
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			return true, true
		case batchv1.JobFailed:
			return true, false
		}
	}
	return false, false
}

// outcomeOf reads how a finished Job ended. It lists the Job's pods from
// the API server, because the Job and the pods are in two watches, and the
// store of the pods can be behind the Job's.
func (o *operator) outcomeOf(j *job) (outcome, error) {
	selector := url.QueryEscape(batchv1.JobNameLabel + "=" + j.Name + "," + batchv1.ControllerUidLabel + "=" + string(j.UID))
	pods, err := apiclient.Get[corev1.PodList](o.client, podsPath(j.Namespace)+"?labelSelector="+selector)
	if err != nil {
		return outcome{}, fmt.Errorf("listing the pods of the Job %s: %w", j.Name, err)
	}
	_, succeeded := j.ended()
	last, finder := lastRun(pods.Items, succeeded)
	if succeeded {
		if last == nil {
			return outcome{finder: finder, unread: "no pod of the Job is left"}, nil
		}
		var report archiveReport
		if err := json.Unmarshal([]byte(last.Message), &report); err != nil {
			return outcome{finder: finder, unread: fmt.Sprintf("its termination message isn't a report: %v", err)}, nil
		}
		return outcome{report: &report, finder: finder}, nil
	}
	if last == nil {
		return outcome{failure: &waiting{reasonJobFailed, fmt.Sprintf("The Job %s failed, and no pod of it says why: %s", j.Name, failedMessage(j))}}, nil
	}
	return failedRun(j, last), nil
}

// verified compares the outcome of an archive Job with what the operator
// knows about the session.
//
// Exit status 0 alone doesn't prove that the audio is safe. The program
// sets complete only when it has verified every file of the session in
// the archive. But it sees only the volumes, so it takes an outbox that
// isn't the recorder's for a session without audio. The operator knows
// whether the recorder ever reported any, and when it started.
//
// The failure Missing without a file says that the session has no
// directory in the outbox. The recorder makes it when it starts, so that
// is no failure when no recorder ran.
func verified(r *recording.Recording, of fileSet, j *job, result outcome) outcome {
	report := result.report
	if result.failure != nil {
		if report != nil && !of.hasDirectory(r) &&
			len(report.Failed) == 1 && report.Failed[0].Reason == reasonMissing && report.Failed[0].File == "" {
			return outcome{report: report}
		}
		return result
	}
	switch {
	case report == nil:
		// Another run finds the files in the archive and reports them. It
		// waits like the one after any other failure, because the cause can
		// be one that stays.
		return outcome{failure: &waiting{reasonJobFailed, fmt.Sprintf("The Job %s succeeded, but the operator can't read its report of the files: %s", j.Name, result.unread)}}
	case !report.Complete:
		message := fmt.Sprintf("The Job %s succeeded, but its report doesn't say that every file is in the archive", j.Name)
		if missing := unlisted(of.files(r), report); len(missing) > 0 {
			message += ". It doesn't list " + strings.Join(missing, ", ")
		}
		return outcome{person: true, failure: &waiting{reasonMissing, message}}
	case report.StartedAt == nil && of.hasAudio(r):
		return outcome{person: true, failure: &waiting{reasonMissing, fmt.Sprintf(
			"The recorder saved audio, and the Job %s found none in the claim %s. The archive has none of %s",
			j.Name, r.Spec.Outbox.ClaimName, strings.Join(of.files(r), ", "))}}
	case lostStart(r, report.StartedAt) > 0:
		return outcome{person: true, missing: lostStart(r, report.StartedAt), failure: startMissing(r, lostStart(r, report.StartedAt))}
	}
	return result
}

// unlisted returns the files that a report leaves out. A shortened report
// can leave out files that are in the archive, so it names none.
func unlisted(files []string, report *archiveReport) []string {
	if report.Shortened {
		return nil
	}
	return slices.DeleteFunc(files, func(file string) bool { return slices.Contains(report.Archived, file) })
}

// lastRun returns how the recorder's container ended in the newest pod
// that ran to an exit status of its own, or nil. It passes over a pod that
// the kubelet evicted. Of a Job that succeeded, it takes the pod that did.
// When the container that names chords failed, the recorder's never started,
// and the result is about that one. Otherwise finder is its message.
func lastRun(pods []corev1.Pod, succeeded bool) (last *corev1.ContainerStateTerminated, finder string) {
	slices.SortFunc(pods, func(a, b corev1.Pod) int { return b.CreationTimestamp.Compare(a.CreationTimestamp.Time) })
	for index := range pods {
		ended := recorderStatus(&pod{pods[index]}).State.Terminated
		if first, _ := chordsStatus(&pod{pods[index]}); first.State.Terminated != nil {
			if finder = first.State.Terminated.Message; first.State.Terminated.ExitCode != exitDone {
				ended = first.State.Terminated
			}
		}
		disrupted := slices.ContainsFunc(pods[index].Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.DisruptionTarget && c.Status == corev1.ConditionTrue
		})
		if ended != nil && !disrupted && (ended.ExitCode == exitDone) == succeeded {
			return ended, finder
		}
	}
	return nil, ""
}

func failedRun(j *job, ended *corev1.ContainerStateTerminated) outcome {
	switch ended.ExitCode {
	case exitRefused:
		return outcome{person: true, failure: &waiting{reasonSessionRefused, fmt.Sprintf("The Job %s couldn't start: %s", j.Name, ended.Message)}}
	case exitRetry, exitPerson:
		person := ended.ExitCode == exitPerson
		var report archiveReport
		if err := json.Unmarshal([]byte(ended.Message), &report); err != nil || len(report.Failed) == 0 {
			return outcome{person: person, failure: &waiting{reasonJobFailed, fmt.Sprintf("The Job %s failed with exit status %d: %s", j.Name, ended.ExitCode, ended.Message)}}
		}
		// A run can fail for several reasons. Report one that explains
		// whether the next Job waits for a person.
		first := max(0, slices.IndexFunc(report.Failed, func(f failedFile) bool { return permanent[f.Reason] == person }))
		message := report.Failed[first].Message
		if len(report.Failed) > 1 {
			message = fmt.Sprintf("%s. In all, %d files failed", message, len(report.Failed))
		}
		return outcome{report: &report, person: person, failure: &waiting{report.Failed[first].Reason, sentence(message)}}
	}
	return outcome{failure: &waiting{reasonJobFailed, fmt.Sprintf("The Job %s failed with exit status %d (%s): %s", j.Name, ended.ExitCode, ended.Reason, failedMessage(j))}}
}

func failedMessage(j *job) string {
	for _, c := range j.Status.Conditions {
		if c.Type == batchv1.JobFailed {
			return c.Message
		}
	}
	return ""
}
