package main

// The environment that tests run the operator in: a fake API server, a
// network of fake mixers, and the operator's loop. Everything is in
// memory, so a test runs in a synctest bubble.

import (
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	operatorPodName = "studio-operator-0"
	operatorNS      = "liken-system"

	mixerAddress = "mixer.example.com"
	sourceClass  = "audio-source"

	// rackSelector is the selector of the manual's guides. It matches by
	// the USB vendor and product of the interface.
	rackSelector = `device.attributes["audio.liken.sh"].?source.hasValue() &&
device.attributes["audio.liken.sh"].?vendor.orValue("") == "1397" &&
device.attributes["audio.liken.sh"].?product.orValue("") == "00d4"`

	// deskSelector matches the second interface of the tests.
	deskSelector = `device.attributes["audio.liken.sh"].?product.orValue("") == "0002"`
)

// world is the API server and the network that an operator runs in.
type world struct {
	api *fakeAPI
	log *apiservertest.Log
	// passes has the lines about passes that failed.
	passes  apiservertest.Log
	network *behringertest.Network
	mixer   *behringertest.Mixer
	metrics *metrics
}

// newWorld returns a cluster with the class audio-source and one Source,
// rack-usb, on node-1, and a network with one mixer.
func newWorld(t *testing.T) *world {
	w := &world{api: startFakeAPI(t), network: &behringertest.Network{}, mixer: behringertest.New(t), metrics: newMetrics("dev")}
	w.network.Connect(mixerAddress+":10024", w.mixer)
	w.api.put(classesPath, deviceClass(sourceClass, `device.driver == "audio.liken.sh"`))
	w.api.put(slicesPath, slice("node-1", rackDevice()))
	w.api.put(sourcesPath, readySource("rack-usb", "node-1"))
	return w
}

// run starts the operator, which runs until the test ends. The caller
// must be in a synctest bubble.
func (w *world) run(t *testing.T) {
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(t.Context())
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("building the dynamic client: %v", err)
	}
	recorder := events.New(t.Context(), client, component, events.Options{Instance: operatorPodName, Log: io.Discard})
	operator := newOperator(client, w.network.Dial, recorder, w.metrics)
	operator.passes = failurelog.Lines(component, failurelog.To(&w.passes))
	ctx, log := apiservertest.CaptureLog(t)
	w.log = log
	done := make(chan struct{})
	go func() {
		defer close(done)
		operator.run(ctx, watcher)
	}()
	t.Cleanup(func() { <-done })
	w.waitForIdle()
}

// waitForIdle advances the fake clock by one second, then waits until
// the operator is idle.
func (w *world) waitForIdle() {
	time.Sleep(time.Second)
	synctest.Wait()
}

func audioDevice(name string, attributes map[string]string) resourceapi.Device {
	d := resourceapi.Device{Name: name, Attributes: map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{}}
	for key, value := range attributes {
		d.Attributes[resourceapi.QualifiedName(key)] = resourceapi.DeviceAttribute{StringValue: &value}
	}
	return d
}

func rackDevice() resourceapi.Device {
	return audioDevice("source-rack", map[string]string{"source": "rack-usb", "vendor": "1397", "product": "00d4"})
}

func deskDevice() resourceapi.Device {
	return audioDevice("source-desk", map[string]string{"source": "desk-usb", "vendor": "1234", "product": "0002"})
}

// slice returns the one ResourceSlice of a node's pool.
func slice(node string, devices ...resourceapi.Device) resourceapi.ResourceSlice {
	return resourceapi.ResourceSlice{
		ObjectMeta: metav1.ObjectMeta{Name: node + "-audio"},
		Spec: resourceapi.ResourceSliceSpec{
			Driver: audioDriver, NodeName: &node, Devices: devices,
			Pool: resourceapi.ResourcePool{Name: node, Generation: 1, ResourceSliceCount: 1},
		},
	}
}

func deviceClass(name string, expressions ...string) resourceapi.DeviceClass {
	class := resourceapi.DeviceClass{ObjectMeta: metav1.ObjectMeta{Name: name}}
	for _, expression := range expressions {
		class.Spec.Selectors = append(class.Spec.Selectors, resourceapi.DeviceSelector{CEL: &resourceapi.CELDeviceSelector{Expression: expression}})
	}
	return class
}

func readySource(name, node string) audioSource {
	return sourceWith(name, node, conditions.Condition{Type: conditionReady, Status: conditions.True, Reason: "Present"})
}

func sourceWith(name, node string, ready conditions.Condition) audioSource {
	var s audioSource
	s.Metadata.Name = name
	s.Status.Node = node
	s.Status.Conditions = []conditions.Condition{ready}
	return s
}

func rackMixer() studio.Mixer {
	return studio.Mixer{
		Metadata: studio.Metadata{Name: "rack"},
		Spec: studio.MixerSpec{
			Source:    studio.SourceSelector{Class: sourceClass, Selector: rackSelector},
			Behringer: &studio.Behringer{Address: mixerAddress},
		},
	}
}

// practiceRoom returns a Studio with two channels of the Mixer rack, and
// one group.
func practiceRoom() studio.Studio {
	return studio.Studio{
		Metadata: studio.Metadata{Name: "practice-room", Namespace: studioNamespace},
		Spec: studio.StudioSpec{
			Sources: []studio.SourceEntry{{Mixer: "rack", Channels: []studio.Channel{{Number: 1, Name: "kick"}, {Number: 2, Name: "snare"}}}},
			Groups:  []studio.Group{{Name: "drums", Members: []string{"snare", "kick"}}},
		},
	}
}

// withDesk adds a second interface, which isn't a Mixer, to a Studio.
func withDesk(s studio.Studio) studio.Studio {
	s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{
		Name: "desk", Source: &studio.SourceSelector{Class: sourceClass, Selector: deskSelector},
		Channels: []studio.Channel{{Number: 1, Name: "synth"}},
	})
	return s
}

// expectCondition checks a condition's status and reason, and that its
// message contains each of the words.
func expectCondition(t *testing.T, held []conditions.Condition, kind string, status conditions.Status, reason string, words ...string) {
	t.Helper()
	got, found := conditions.Find(held, kind)
	if !found {
		t.Errorf("there is no %s condition in %+v", kind, held)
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
