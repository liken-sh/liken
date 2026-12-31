package main

// The environment that tests run the operator in: a fake cluster with one
// studio, the recorders in its pods, and the operator's loop. Everything
// is in memory, so a test runs in a synctest bubble.

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	operatorPodName = "recording-operator-0"
	operatorNS      = "liken-system"
	testImage       = "ghcr.io/liken-sh/recording-operator-recorder:2026.12.21"

	testOwnImage    = "ghcr.io/liken-sh/recording-operator:2026.12.21"
	testScreenImage = "ghcr.io/liken-sh/recording-operator-screen:2026.12.21"

	testSplitterImage = "ghcr.io/liken-sh/recording-operator-splitter:2026.12.21"
	testControlImage  = "ghcr.io/liken-sh/recording-operator-control:2026.12.21"

	// These are the values of recorder/testdata/session.json.
	namespace     = "music"
	recordingName = "tuesday-practice"
	recordingUID  = "6f1c8a52-3f0e-4c5b-9a57-0d5b8f0c7e21"
	studioName    = "practice-room"
	sourceName    = "node-1-usb-1397-00d4-usb-audio-capture"

	recordingKey = namespace + "/" + recordingName
	recorderKey  = recordingKey + "-recorder"
	claimKey     = recordingKey + "-source"
	archiveKey   = recordingKey + "-archive"
	discardKey   = recordingKey + "-discard"

	outboxClaim = "recording-outbox"
	outboxKey   = namespace + "/" + outboxClaim
)

var testImages = images{own: testOwnImage, recorder: testImage, screen: testScreenImage, splitter: testSplitterImage, control: testControlImage}

type world struct {
	api       *fakeAPI
	cluster   *fakeCluster
	recorders *fakeRecorders
	images    images
	// audio is what somebody plays in the room. It is nil in a test without any sound.
	audio *fakeAudio
	// passes has the lines about passes that failed.
	passes apiservertest.Log
	stop   func()
}

// newWorld returns a cluster with a Studio that is Ready and its Source.
func newWorld(t *testing.T) *world {
	w := &world{images: testImages, api: startFakeAPI(t), recorders: startFakeRecorders(t)}
	w.cluster = newFakeCluster(w.api)
	w.cluster.tuners = &fakeTuners{t: t, api: w.api, room: func() *fakeAudio { return w.audio }, network: w.recorders, running: map[string]*fakeTuner{}, pods: map[string]fakeTunerPod{}}
	w.recorders.tuners = w.cluster.tuners
	w.cluster.ports[sinkSelector] = true
	w.api.put(sourcesKind, readySource(onPipeWire))
	w.api.put(studiosKind, practiceRoom())
	for _, name := range []string{outboxClaim, "recordings"} {
		w.api.put(volumesKind, object{"metadata": object{"name": name, "namespace": namespace}})
	}
	return w
}

// run starts the operator, which runs until the test ends or calls
// w.stop. The caller must be in a synctest bubble.
func (w *world) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(ctx)
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("building the dynamic client: %v", err)
	}
	recorder := events.New(ctx, client, componentName, events.Options{Instance: operatorPodName, Log: io.Discard})
	operator := newOperator(client, recorder, w.recorders, w.images)
	operator.passes = failurelog.Lines(componentName, failurelog.To(io.MultiWriter(&w.passes, t.Output())))
	done := make(chan struct{})
	go func() {
		defer close(done)
		operator.run(ctx, watcher)
	}()
	w.stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(w.stop)
	w.wait(second)
}

// restart replaces the operator with a new process.
func (w *world) restart(t *testing.T) {
	t.Helper()
	w.stop()
	w.run(t)
}

// wait advances the fake clock, and then waits until the operator is idle.
func (w *world) wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// arm creates the Recording tuesday-practice, and runs the operator.
func (w *world) arm(t *testing.T, changes ...func(*recording.Recording)) {
	t.Helper()
	w.api.put(recordingsKind, tuesdayPractice(changes...))
	w.run(t)
}

// record arms the Recording and lets its recorder capture audio.
func (w *world) record(t *testing.T, changes ...func(*recording.Recording)) {
	t.Helper()
	w.arm(t, changes...)
	w.say(lineCapturing)
}

func (w *world) say(line int) {
	w.recorders.say(line)
	w.wait(second)
}

// disarm ends the session as a person does.
func (w *world) disarm() {
	w.edit(func(r object) { r["spec"].(object)["armed"] = false })
}

func (w *world) edit(act func(object)) {
	w.api.edit(recordingsKind, recordingKey, act)
	w.wait(second)
}

// annotate sets an annotation of the Recording.
func (w *world) annotate(name, value string) {
	w.edit(func(r object) { merge(meta(r), object{"annotations": object{name: value}}) })
}

// delete deletes the Recording as kubectl does.
func (w *world) delete() {
	w.api.change(func(a *fakeAPI) { a.requestDelete(recordingsKind, recordingKey) })
	w.wait(second)
}

func (w *world) recording(t *testing.T) recording.Recording {
	t.Helper()
	return stored[recording.Recording](t, w.api, recordingsKind, recordingKey)
}

// commands returns the recorder's command in each Job that started.
func (w *world) commands() string {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	var commands []string
	for _, each := range w.cluster.ran {
		commands = append(commands, each.command)
	}
	return strings.Join(commands, " ")
}

// session returns the session file of the last Job.
func (w *world) session(t *testing.T) sessionFile {
	t.Helper()
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	if len(w.cluster.ran) == 0 {
		t.Fatal("no Job has started")
	}
	var file sessionFile
	if err := json.Unmarshal([]byte(w.cluster.ran[len(w.cluster.ran)-1].session), &file); err != nil {
		t.Fatalf("decoding the session file: %v", err)
	}
	return file
}

// tuesdayPractice returns the Recording of recorder/testdata/session.json.
func tuesdayPractice(changes ...func(*recording.Recording)) recording.Recording {
	armed := true
	r := recording.Recording{
		Metadata: recording.Metadata{Name: recordingName, Namespace: namespace, UID: recordingUID},
		Spec: recording.Spec{
			Studio: studioName, Armed: &armed, TimeZone: "America/New_York",
			Channels: recording.Channels{Include: []string{"drums", "vocal"}, Exclude: []string{"snare"}},
			Outbox:   recording.Volume{ClaimName: outboxClaim},
			Archive:  recording.Volume{ClaimName: "recordings"},
		},
	}
	for _, change := range changes {
		change(&r)
	}
	return r
}

// practiceRoom returns the Studio of recorder/testdata/session.json, with
// the status that studio-operator writes.
func practiceRoom(changes ...func(*studio.Studio)) studio.Studio {
	s := studio.Studio{
		Metadata: studio.Metadata{Name: studioName, Namespace: namespace},
		Spec: studio.StudioSpec{
			Sources: []studio.SourceEntry{{Mixer: "rack", Channels: []studio.Channel{
				{Number: 1, Name: "kick"}, {Number: 2, Name: "snare"},
				{Number: 3, Name: "overhead-left"}, {Number: 4, Name: "overhead-right"}, {Number: 11, Name: "vocal"},
			}}},
			Groups: []studio.Group{
				{Name: "overheads", Members: []string{"overhead-left", "overhead-right"}},
				{Name: "drums", Members: []string{"kick", "snare", "overheads"}},
			},
			Playback: []studio.Playback{{Name: "computer", Mixer: "rack", Channels: []int{15, 16}}},
		},
		Status: studio.StudioStatus{
			Sources: []studio.SourceStatus{{Name: "rack", SelectedSource: studio.SelectedSource{
				Class: "audio-source", Selector: `device.attributes["audio.liken.sh"].?product.orValue("") == "00d4"`, Source: sourceName, Node: "node-1",
			}}},
			Playback: []studio.PlaybackStatus{{
				Name: "computer", Sink: "node-1-usb-playback", Node: "node-1", Class: studio.DefaultSinkClass, Selector: sinkSelector, Channels: []int{15, 16},
			}},
			Conditions: []conditions.Condition{
				{Type: studio.ConditionReady, Status: conditions.True, ObservedGeneration: 1, Reason: "SourcesReady"},
				{Type: studio.ConditionPlaybackReady, Status: conditions.True, ObservedGeneration: 1, Reason: "PlaybackFound", Message: "computer plays on the channels 15, 16"},
			},
		},
	}
	for _, change := range changes {
		change(&s)
	}
	return s
}

// onPipeWire gives a Source the node that the programs in the pods listen to.
func onPipeWire(s *audioSource) { s.Status.NodeName = backingNode }

// readySource returns the Source of an interface that is idle.
func readySource(changes ...func(*audioSource)) audioSource {
	var s audioSource
	s.Metadata.Name = sourceName
	s.Status.Conditions = []conditions.Condition{{Type: conditionReady, Status: conditions.True, Reason: "Present"}}
	for _, change := range changes {
		change(&s)
	}
	return s
}

// expect checks a condition of a Recording, and that its message has each
// of the words.
func expect(t *testing.T, r recording.Recording, kind string, status conditions.Status, reason string, words ...string) {
	t.Helper()
	got, found := conditions.Find(r.Status.Conditions, kind)
	if !found {
		t.Errorf("there is no %s condition in %+v", kind, r.Status.Conditions)
		return
	}
	if got.Status != status || got.Reason != reason {
		t.Errorf("%s is %s with the reason %s, want %s with %s. The message is %q", kind, got.Status, got.Reason, status, reason, got.Message)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message of %s is %q, want it to contain %q", kind, got.Message, word)
		}
	}
}

func expectPhase(t *testing.T, r recording.Recording, want recording.Phase) {
	t.Helper()
	if r.Status.Phase != want {
		t.Errorf("the phase is %q, want %q", r.Status.Phase, want)
	}
}
