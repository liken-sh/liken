package main

// The fixtures for the runner's tests: a fake API server with an
// observatory whose telescope east has a mount, an imaging camera, and
// a filter wheel on the train east-imaging; a fake INDI server that
// runs the telescope, CCD, and filter wheel simulators from recorded
// transcripts; and a fake outbox pod that lists the outbox. Each test
// declares its Targets and its Reservation, starts the operator, and
// plays the camera's exposures.

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/indi/inditest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const (
	ns        = "observatory"
	tonight   = "east-tonight"
	ccdINDI   = "CCD Simulator"
	wheelINDI = "Filter Simulator"
	mountINDI = "Telescope Simulator"

	observatoriesPath = "/apis/observatory.liken.sh/v1alpha1/observatories"
	mountsPath        = "/apis/observatory.liken.sh/v1alpha1/mounts"
	filterWheelsPath  = "/apis/observatory.liken.sh/v1alpha1/filterwheels"
)

type runnerWorld struct {
	// t is the test that runs inside the synctest bubble.
	t    *testing.T
	api  *fakeAPI
	indi *inditest.Server
	// phd2 is the fake PHD2 server of the telescope. The operator
	// connects to it only when the session has a Guider, as guided sets
	// up.
	phd2   *phd2Dialer
	outbox *fakeOutbox
	// sky answers where the targets are (fakesky_test.go).
	sky *clienttest.Server
	o   *operator
	// stop stops the operator, as a SIGTERM does, and waits for it to
	// exit.
	stop func()
	// configure changes the operator before it starts.
	configure func(*operator)
}

// newWorld declares the observatory and connects the simulators, as the
// Connect step of observatory-operator does before a Reservation is
// Ready.
func newWorld(t *testing.T) *runnerWorld {
	w := &runnerWorld{t: t, api: startFakeAPI(t), indi: inditest.NewServer(t, "telescope", "ccd", "wheel")}
	w.outbox = startFakeOutbox(t)
	w.phd2 = newPHD2Dialer()
	w.sky = startSky(t)
	w.put(observatoriesPath, &observatory.Observatory{Metadata: meta("lab"),
		Spec: observatory.ObservatorySpec{Location: observatory.Location{Latitude: 51.5, Longitude: -75}}})
	w.put(mountsPath, &observatory.Mount{Metadata: meta("east-mount"),
		Status: observatory.MountStatus{DeviceStatus: observatory.DeviceStatus{IndiDevice: mountINDI}}})
	w.put(camerasPath, &observatory.Camera{Metadata: meta("east-main"),
		Status: observatory.CameraStatus{DeviceStatus: observatory.DeviceStatus{IndiDevice: ccdINDI}}})
	w.put(filterWheelsPath, &observatory.FilterWheel{Metadata: meta("east-wheel"),
		Status: observatory.FilterWheelStatus{DeviceStatus: observatory.DeviceStatus{IndiDevice: wheelINDI}}})
	for _, claim := range []string{"frames", "archive"} {
		w.api.put(claimsPath, object(ns, claim, nil, map[string]any{}))
	}
	connectSimulators(t, w.indi, mountINDI, ccdINDI, wheelINDI)
	return w
}

func meta(name string) observatory.ObjectMeta {
	return observatory.ObjectMeta{Name: name, Namespace: ns, UID: ns + "/" + name, Generation: 1}
}

// put stores a typed object in a collection.
func (w *runnerWorld) put(path string, object any) {
	body, _ := json.Marshal(object)
	var out map[string]any
	_ = json.Unmarshal(body, &out)
	w.api.put(path, out)
}

func connectSimulators(t *testing.T, server *inditest.Server, devices ...string) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := indi.NewClient("indiserver", indi.WithDialer(server))
	go func() { _ = client.Run(ctx) }()
	for _, device := range devices {
		if err := client.ConnectDevice(ctx, device); err != nil {
			t.Fatalf("connecting the INDI device %s: %v", device, err)
		}
	}
}

// reservationIn returns the Reservation east-tonight in the given phase,
// with the session status that observatory-operator writes: the three
// devices, the train and its 480 mm tube, the outbox claim, and the
// FITS keywords for the camera.
func reservationIn(phase observatory.ReservationPhase) *observatory.Reservation {
	return &observatory.Reservation{
		Metadata: meta(tonight),
		Spec:     observatory.ReservationSpec{Telescope: "east", Holder: managedBy, Outbox: &observatory.Outbox{ClaimName: "frames"}},
		Status: observatory.ReservationStatus{
			Phase:    phase,
			Endpoint: &observatory.Endpoint{Service: "east-indi", Host: "east-indi.observatory.svc", Port: 7624},
			Session: &observatory.Session{
				Observatory: "lab",
				Devices: map[string]observatory.SessionDevice{
					"Camera/east-main":       {OpticalTrain: "east-imaging"},
					"FilterWheel/east-wheel": {OpticalTrain: "east-imaging"},
					"Mount/east-mount":       {Telescope: "east"},
				},
				Trains: map[string]observatory.SessionTrain{
					"east-imaging": {OpticalTrainSpec: observatory.OpticalTrainSpec{Telescope: "east", OpticalTube: "east-refractor"}},
				},
				Tubes: map[string]observatory.SessionTube{
					"east-refractor": {OpticalTubeSpec: observatory.OpticalTubeSpec{Telescope: "east", Aperture: 80, FocalLength: 480}},
				},
				Outbox: &observatory.Outbox{ClaimName: "frames"},
				FITSKeywords: map[string][]observatory.FITSKeyword{
					"Camera/east-main": {{Name: "OBSERVER", Value: "Ada"}, {Name: "TELESCOP", Value: "east"}},
				},
			},
		},
	}
}

// target returns a Target of M42 on east-imaging, with one sequence.
func target(name string, sequences ...astrophotography.Sequence) *astrophotography.Target {
	created := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	m := meta(name)
	m.CreationTimestamp = &created
	return &astrophotography.Target{
		Metadata: m,
		Spec: astrophotography.TargetSpec{
			Object:       "M42",
			Coordinates:  astrophotography.Coordinates{RA: "05:35:17.3", Dec: "-05:23:28"},
			OpticalTrain: "east-imaging",
			Sequences:    sequences,
			Archive:      astrophotography.Archive{ClaimName: "archive", Format: "{object}/{night}/{filter}/{object}_{filter}_{exposure}_{datetime}", Promotion: astrophotography.PromotionContinuous},
			FITSKeywords: []observatory.FITSKeyword{{Name: "PROGRAM", Value: "Orion"}},
		},
	}
}

func lights(count int32) astrophotography.Sequence {
	return astrophotography.Sequence{Filter: "Luminance", Exposure: "10s", Count: count}
}

// start runs the operator until the test ends or stop is called.
func (w *runnerWorld) start(t *testing.T) { w.startWith(t, w.indi) }

// startWith runs the operator with the given INDI dialer.
func (w *runnerWorld) startWith(t *testing.T, dialer indi.Dialer) {
	ctx, cancel := context.WithCancel(t.Context())
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "")
	recorder := events.New(t.Context(), client, managedBy, events.Options{Log: io.Discard})
	o := newOperator(client, recorder, newMetrics("dev"), testLog{t})
	o.indiDialer = dialer
	o.phd2Dialer = w.phd2
	o.sky = w.sky.Client()
	o.peerClient = w.outbox.server.Client()
	if w.configure != nil {
		w.configure(o)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		o.run(ctx, w.api.watcher(t))
	}()
	w.o = o
	w.stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(w.stop)
}

// waitUntil advances the bubble's fake clock one second at a time until
// done returns true, and fails the test after one hour of fake time.
func waitUntil(t *testing.T, done func() bool) {
	t.Helper()
	for range 3600 {
		synctest.Wait()
		if done() {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("the condition was still false after waiting 3600 seconds")
}

// testLog sends the operator's log lines to the test's log.
type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(string(p))
	return len(p), nil
}

// targetNow returns a Target as the fake API server currently stores
// it.
func (w *runnerWorld) targetNow(t *testing.T, name string) *astrophotography.Target {
	t.Helper()
	object := w.api.get(targetsPath, ns, name)
	if object == nil {
		t.Fatalf("the fake API server has no Target %s", name)
	}
	body, _ := json.Marshal(object)
	var out astrophotography.Target
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding the Target %s: %v", name, err)
	}
	return &out
}

// imaging returns the Imaging condition of a Target as "<status>
// <reason>", or "" when the Target has no such condition.
func (w *runnerWorld) imaging(t *testing.T, name string) string {
	for _, c := range w.targetNow(t, name).Status.Conditions {
		if c.Type == astrophotography.ConditionImaging {
			return string(c.Status) + " " + c.Reason
		}
	}
	return ""
}

// runnerEvents returns the Events about one object, in the order they
// were posted, without the Events for the Complete condition. The
// promotion loop posts the first of those Events for each Target in its
// first pass, and the order relative to the runner's Events is not
// fixed. targetprogress_test.go tests them.
func (w *runnerWorld) runnerEvents(kind, name string) []events.Event {
	return slices.DeleteFunc(w.api.recorded.About(kind, name), func(e events.Event) bool {
		return e.Reason == astrophotography.ReasonWorkLeft || e.Reason == astrophotography.ReasonArchived
	})
}

// eventReasons returns the reasons of the Events that runnerEvents
// returns.
func (w *runnerWorld) eventReasons(kind, name string) []string {
	var out []string
	for _, e := range w.runnerEvents(kind, name) {
		out = append(out, e.Reason)
	}
	return out
}

// failStatusWrites makes the fake API server reject the next count
// status writes.
func (w *runnerWorld) failStatusWrites(count int) {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	w.api.failStatus = count
}

// disconnect disconnects an INDI simulator's driver from its device.
// The driver then deletes the properties it defined when it connected.
func (w *runnerWorld) disconnect(device string) {
	t := w.t
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := indi.NewClient("indiserver", indi.WithDialer(w.indi))
	go func() { _ = client.Run(ctx) }()
	if err := client.DisconnectDevice(ctx, device); err != nil {
		t.Fatalf("disconnecting the INDI device %s: %v", device, err)
	}
}

// imagingIn returns the message of the Imaging condition in the body of
// a status write, or "" when the body has none.
func imagingIn(body map[string]any) string {
	status, _ := body["status"].(map[string]any)
	list, _ := status["conditions"].([]any)
	for _, c := range list {
		if condition, _ := c.(map[string]any); condition["type"] == astrophotography.ConditionImaging {
			message, _ := condition["message"].(string)
			return message
		}
	}
	return ""
}
