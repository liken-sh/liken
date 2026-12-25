package main

// These tests run the loop with its watches against a fake API server
// and a fake sysfs, in a synctest bubble, so the delay before a label
// becomes absent runs on the fake clock.

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/kubernetes/watch"
	"github.com/liken-sh/liken/liken/machine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"
)

// labelFixture is a running loop on node-1. Its sysfs is draSysfsRoot.
type labelFixture struct {
	fake     *fakeapi.Server
	client   *apiclient.Client
	objects  *reader
	uevents  chan struct{}
	recorded *eventstest.Events
}

// isolateLabels isolates a pass on a machine whose boot init reported.
func isolateLabels(t *testing.T) {
	t.Helper()
	isolatePass(t)
	writeAppliedSysctls(t)
	factsTree = writeFacts(t, memoryBacked())
}

// startLabelLoop starts the loop with its watches, and returns after the
// first pass. around wraps the fake API server, for a test that makes
// requests fail.
func startLabelLoop(t *testing.T, node map[string]any, around func(http.Handler) http.Handler) *labelFixture {
	t.Helper()
	f := &labelFixture{fake: newPassAPIWithNode(node), uevents: make(chan struct{}, 1), recorded: &eventstest.Events{}}
	f.fake.ApplyPatches()
	handler := f.recorded.Around(around(f.fake))
	client, watcher := passClients(t, handler)
	f.client = client
	wakes := make(chan struct{}, 1)
	l, _ := testLoop(t, handler, &fakeFactsWatch{wake: make(chan struct{}, 1)})
	l.wakes, l.uevents = wakes, f.uevents
	l.objects = watchThisMachine(t.Context(), watcher, client, "node-1", "lab", watch.Signal(wakes), func(string) {})
	l.objects.recorder = events.New(t.Context(), client, component, events.Options{Instance: "node-1", Log: io.Discard})
	f.objects = l.objects
	startLoop(t, l)
	synctest.Wait()
	return f
}

func unchanged(h http.Handler) http.Handler { return h }

// labels returns the hardware labels of the Node.
func (f *labelFixture) labels(t *testing.T) map[string]string {
	t.Helper()
	synctest.Wait()
	node := &nodeObject{}
	if err := f.client.RequestJSON(http.MethodGet, nodesPath+"/node-1", nil, node); err != nil {
		t.Fatal(err)
	}
	return node.Metadata.Labels
}

// changes returns the message of each Event about a hardware label.
func (f *labelFixture) changes() []string {
	synctest.Wait()
	var out []string
	for _, e := range f.recorded.About(machineKind, "node-1") {
		if e.Reason == reasonHardwareLabelChanged {
			out = append(out, e.Type+" "+e.Message)
		}
	}
	return out
}

// patchNode changes the Node's labels as a person does with kubectl.
func (f *labelFixture) patchNode(t *testing.T, patch string) {
	t.Helper()
	if err := kubernetes.PatchJSON(f.client, nodesPath+"/node-1", []byte(patch)); err != nil {
		t.Fatal(err)
	}
}

func (f *labelFixture) publish(t *testing.T, slice kubernetes.ResourceSlice) {
	t.Helper()
	body, err := json.Marshal(slice)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.client.RequestJSON(http.MethodPost, kubernetes.ResourceSlicesPath, body, nil); err != nil {
		t.Fatal(err)
	}
}

func (f *labelFixture) withdraw(t *testing.T, name string) {
	t.Helper()
	if err := f.client.RequestJSON(http.MethodDelete, kubernetes.ResourceSlicesPath+"/"+name, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func unplugSoundCard(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(draSysfsRoot, "bus/pci/devices/0000:00:1f.3")); err != nil {
		t.Fatal(err)
	}
}

// settled returns the labels of a machine with only this hardware.
func settled(present ...string) map[string]string {
	labels := map[string]string{}
	for _, l := range hardwareLabels {
		labels[l.key] = hardwareAbsent
	}
	for _, key := range present {
		labels[key] = hardwarePresent
	}
	return labels
}

func wantLabels(t *testing.T, when string, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("%s, the labels are %v, want %v", when, got, want)
	}
}

func TestAFreshNodeGetsPresentAtOnceAndAbsentAfterTheDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		plugInSoundCard(t, draSysfsRoot)
		f := startLabelLoop(t, unlabeledNode(), unchanged)
		wantLabels(t, "after the first pass", f.labels(t), map[string]string{"liken.sh/sound": "present"})

		time.Sleep(absentDelay - time.Second)
		wantLabels(t, "before the delay ends", f.labels(t), map[string]string{"liken.sh/sound": "present"})

		time.Sleep(time.Second)
		wantLabels(t, "after the delay", f.labels(t), settled("liken.sh/sound"))
		want := []string{
			"Normal Changed the Node label liken.sh/sound from unset to present because the machine has a sound device",
			"Normal Changed the Node label liken.sh/bluetooth from unset to absent because the machine has no Bluetooth adapter",
			"Normal Changed the Node label liken.sh/cec from unset to absent because the machine has no CEC adapter",
			"Normal Changed the Node label liken.sh/display from unset to absent because the machine has no GPU with a display output and its i2c bus",
			"Normal Changed the Node label liken.sh/gpu from unset to absent because the machine has no GPU with a render node",
			"Normal Changed the Node label liken.sh/midi from unset to absent because the machine has no MIDI router",
		}
		if got := f.changes(); !slices.Equal(got, want) {
			t.Errorf("the Events are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

// A device that is unplugged for less than the delay changes no label,
// and one that stays away changes its label when the delay ends.
func TestAnUnpluggedDeviceChangesItsLabelAfterTheDelay(t *testing.T) {
	cases := []struct {
		name string
		back time.Duration
		want map[string]string
		// changes counts the Events after the card was plugged in.
		changes int
	}{
		{"the card returns within the delay", 20 * time.Second, settled("liken.sh/sound"), 0},
		{"the card stays away", time.Hour, settled(), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				isolateLabels(t)
				plugInSoundCard(t, draSysfsRoot)
				f := startLabelLoop(t, readyNode(), unchanged)
				before := len(f.changes())
				unplugSoundCard(t)
				f.uevents <- struct{}{}
				time.AfterFunc(c.back, func() {
					plugInSoundCard(t, draSysfsRoot)
					f.uevents <- struct{}{}
				})

				time.Sleep(2 * time.Minute)

				wantLabels(t, "two minutes after the unplug", f.labels(t), c.want)
				if got := f.changes(); len(got)-before != c.changes {
					t.Errorf("the Events are %q, want %d after the first %d", got, c.changes, before)
				}
			})
		})
	}
}

// The slice of an unplugged device that a pod holds still lists the
// device's name, and the label must not follow the slice.
func TestAnUnpluggedDeviceThatAPodHoldsIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		fixture := newDRAFixture(t)
		if err := os.MkdirAll(filepath.Join(draSysfsRoot, "block"), 0o755); err != nil {
			t.Fatal(err)
		}
		plugInSoundCard(t, draSysfsRoot)
		fixture.owner, fixture.allocated = podOwner, "pci-0000-00-1f-3"
		prepared(t, fixture)
		f := startLabelLoop(t, readyNode(), unchanged)
		unplugSoundCard(t)
		f.uevents <- struct{}{}

		time.Sleep(absentDelay + 2*time.Second)

		wantLabels(t, "after the delay", f.labels(t), settled())
		slice, err := kubernetes.GetResourceSlice(f.client, "node-1")
		if err != nil || slice == nil || !slices.Contains(sliceNames(slice.Spec.Devices), fixture.allocated) {
			t.Errorf("the slice is %v, %v; want it to list %s with its taint", slice, err, fixture.allocated)
		}
	})
}

// A walk that failed says nothing about which hardware is missing, and
// the delay starts again from the next complete walk.
func TestAnIncompleteWalkChangesNoLabel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		plugInSoundCard(t, draSysfsRoot)
		f := startLabelLoop(t, readyNode(), unchanged)
		bus := filepath.Join(draSysfsRoot, "bus/pci/devices")
		breakDirectory(t, bus)
		f.uevents <- struct{}{}
		time.Sleep(10 * time.Minute)
		wantLabels(t, "ten minutes into the failure", f.labels(t), settled("liken.sh/sound"))

		restoreEmpty(t, bus)
		f.uevents <- struct{}{}
		time.Sleep(absentDelay - time.Second)
		wantLabels(t, "before the delay ends", f.labels(t), settled("liken.sh/sound"))
		time.Sleep(3 * time.Second)
		wantLabels(t, "after the delay", f.labels(t), settled())
	})
}

func TestWithoutTheFactsNoLabelBecomesAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		plugInSoundCard(t, draSysfsRoot)
		factsTree = machine.FactsTree{Dir: filepath.Join(t.TempDir(), "missing")}
		f := startLabelLoop(t, unlabeledNode(), unchanged)

		time.Sleep(10 * time.Minute)

		wantLabels(t, "without the facts", f.labels(t), map[string]string{"liken.sh/sound": "present"})
	})
}

// refusingSliceReads responds to each list and watch of the
// ResourceSlices with a 503.
func refusingSliceReads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == kubernetes.ResourceSlicesPath {
			http.Error(w, "etcd is gone", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Only the sound label depends on the slices of other drivers.
func TestUnreadableSlicesHoldOnlyTheLabelThatDependsOnThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		f := startLabelLoop(t, unlabeledNode(), refusingSliceReads)

		time.Sleep(2 * time.Minute)

		want := settled()
		delete(want, "liken.sh/sound")
		wantLabels(t, "with unreadable slices", f.labels(t), want)
	})
}

func TestTheSoundLabelFollowsAnotherDriversSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		f := startLabelLoop(t, readyNode(), unchanged)
		wantLabels(t, "before the slice", f.labels(t), settled())

		f.publish(t, mediaBus())
		wantLabels(t, "with the slice", f.labels(t), settled("liken.sh/sound"))

		f.withdraw(t, "node-1-bluetooth.liken.sh")
		time.Sleep(absentDelay - time.Second)
		wantLabels(t, "before the delay ends", f.labels(t), settled("liken.sh/sound"))
		time.Sleep(time.Second)
		wantLabels(t, "after the delay", f.labels(t), settled())
	})
}

// slowReads makes each read of the API server take 8 seconds while slow
// is set, and sends on reading when a read of the node's slices starts.
type slowReads struct {
	slow    atomic.Bool
	reading chan struct{}
}

func (s *slowReads) around(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.slow.Load() && r.Method == http.MethodGet && !r.URL.Query().Has("watch") {
			if r.URL.Path == kubernetes.ResourceSlicesPath {
				s.reading <- struct{}{}
			}
			time.Sleep(8 * time.Second)
		}
		next.ServeHTTP(w, r)
	})
}

// The pass after a watch recovers reads every object from the API
// server. When those reads are slow, the pass can find a slice missing
// long after the pass began.
func TestTheDelayCountsFromTheReadThatMissedTheSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		reads := &slowReads{reading: make(chan struct{}, 10)}
		f := startLabelLoop(t, readyNode(), reads.around)
		f.publish(t, mediaBus())
		wantLabels(t, "with the slice", f.labels(t), settled("liken.sh/sound"))

		began := time.Now()
		reads.slow.Store(true)
		f.objects.recovered.Store(true)
		f.uevents <- struct{}{}
		<-reads.reading
		if elapsed := time.Since(began); elapsed <= absentDelay-8*time.Second {
			t.Fatalf("the pass read the slices after %s, too early to test the delay", elapsed)
		}
		f.withdraw(t, "node-1-bluetooth.liken.sh")
		reads.slow.Store(false)

		time.Sleep(absentDelay - time.Second)
		wantLabels(t, "before the delay ends", f.labels(t), settled("liken.sh/sound"))
		time.Sleep(time.Minute)
		wantLabels(t, "after the delay", f.labels(t), settled())
	})
}

// When k3s restarts, the kubelet deletes the slices of every driver on
// the node, and each driver publishes its slice again.
func TestAK3sRestartThatDeletesTheSlicesChangesNoLabel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		newDRAFixture(t).addBluetooth(t)
		if err := os.MkdirAll(filepath.Join(draSysfsRoot, "block"), 0o755); err != nil {
			t.Fatal(err)
		}
		f := startLabelLoop(t, readyNode(), unchanged)
		f.publish(t, mediaBus())
		time.Sleep(time.Minute)
		before := f.changes()

		f.withdraw(t, "node-1-liken.sh")
		f.withdraw(t, "node-1-bluetooth.liken.sh")
		time.Sleep(15 * time.Second)
		f.publish(t, mediaBus())
		time.Sleep(time.Minute)

		wantLabels(t, "after the restart", f.labels(t), settled("liken.sh/bluetooth", "liken.sh/sound"))
		if after := f.changes(); !slices.Equal(after, before) {
			t.Errorf("the restart changed labels: %q, want only %q", after, before)
		}
		if slice, err := kubernetes.GetResourceSlice(f.client, "node-1"); err != nil || slice == nil {
			t.Errorf("the operator's own slice is %v, %v; want it published again", slice, err)
		}
	})
}

func TestALabelThatAPersonEditsIsCorrectedAtOnce(t *testing.T) {
	cases := []struct{ name, patch string }{
		{"present is changed", `{"metadata":{"labels":{"liken.sh/sound":"absent"}}}`},
		{"present is deleted", `{"metadata":{"labels":{"liken.sh/sound":null}}}`},
		{"absent is changed", `{"metadata":{"labels":{"liken.sh/cec":"present"}}}`},
		{"absent is deleted", `{"metadata":{"labels":{"liken.sh/cec":null}}}`},
		{"a value that liken never sets", `{"metadata":{"labels":{"liken.sh/cec":"none"}}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				isolateLabels(t)
				plugInSoundCard(t, draSysfsRoot)
				f := startLabelLoop(t, readyNode(), unchanged)
				time.Sleep(time.Minute)

				f.patchNode(t, c.patch)

				wantLabels(t, "after the edit", f.labels(t), settled("liken.sh/sound"))
			})
		})
	}
}

// The spec's labels and the hardware labels go in one patch, and the
// annotation lists only the spec's.
func TestOnePatchSetsTheDeclaredAndTheHardwareLabels(t *testing.T) {
	hardware := hardwareDecision{labels: map[string]string{"liken.sh/sound": "present", "liken.sh/gpu": "absent"}}
	node := nodeWithLabels(map[string]string{"liken.sh/gpu": "absent"}, nil)

	step := decideNodeLabels(map[string]string{"example.com/rack": "a"}, hardware, node)

	labels, annotations := decodeLabelPatch(t, step.patch)
	if want := map[string]any{"example.com/rack": "a", "liken.sh/sound": "present"}; !maps.Equal(labels, want) {
		t.Errorf("the patch sets the labels %v, want %v", labels, want)
	}
	if annotations[ownedLabelsAnnotation] != "example.com/rack" {
		t.Errorf("the annotations are %v, want only the declared key", annotations)
	}
}

// refusingNodePatches responds to each patch of the Node with a 403
// while refuse is true.
type refusingNodePatches struct{ refuse atomic.Bool }

func (h *refusingNodePatches) around(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && h.refuse.Load() {
			http.Error(w, "patch is forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestARefusedLabelPatchIsReportedAndRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		plugInSoundCard(t, draSysfsRoot)
		patches := &refusingNodePatches{}
		patches.refuse.Store(true)
		f := startLabelLoop(t, readyNode(), patches.around)

		m, err := kubernetes.GetMachine(f.client, "node-1")
		if err != nil {
			t.Fatal(err)
		}
		refused := f.changes()
		patches.refuse.Store(false)
		time.Sleep(time.Minute)

		i := slices.IndexFunc(m.Status.Conditions, func(c api.Condition) bool { return c.Type == "NodeLabelsApplied" })
		if i < 0 || m.Status.Conditions[i].Reason != "ApplyFailed" || !strings.HasPrefix(m.Status.Conditions[i].Message, "Cannot set the labels liken.sh/sound of the Node: ") {
			t.Errorf("the conditions are %+v, want NodeLabelsApplied with the refused label", m.Status.Conditions)
		}
		if after := f.changes(); len(refused) != 0 || len(after) != 1 {
			t.Errorf("the Events are %q after the refusal and %q after the retry, want none and one", refused, after)
		}
		wantLabels(t, "after the retry", f.labels(t), settled("liken.sh/sound"))
	})
}

// bluetooth-operator writes its slice each time a controller connects.
// Only a change to what the labels depend on starts a pass.
func TestTheSliceWatchWakesForAnotherDriverOnlyWhenALabelCanChange(t *testing.T) {
	controller := kubernetes.SliceDevice{Name: "controller", Attributes: map[string]kubernetes.DeviceAttribute{"input": kubernetes.AttrString("gamepad")}}
	unreachable := mediaBus(kubernetes.DeviceTaint{Key: "bluetooth.liken.sh/disconnected", Effect: "NoSchedule"})
	silent := otherSlice("node-1-bluetooth.liken.sh", "bluetooth.liken.sh", controller)
	paired := mediaBus()
	paired.Spec.Devices = append(paired.Spec.Devices, controller)
	bus := mediaBus()
	cases := []struct {
		name          string
		before, after *kubernetes.ResourceSlice
		want          int
	}{
		{"a slice with sound appears", nil, &bus, 1},
		{"a slice without sound appears", nil, &silent, 0},
		{"a controller connects", &bus, &paired, 0},
		{"the adapter is unplugged", &bus, &unreachable, 1},
		{"the adapter returns", &unreachable, &bus, 1},
		{"a slice with sound is deleted", &bus, nil, 1},
		{"a slice without sound is deleted", &silent, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wakes := 0
			handler := sliceHandler("node-1-liken.sh", &kubernetes.SliceWriter{}, func() { wakes++ })
			deliver(t, handler, c.before, c.after)
			if wakes != c.want {
				t.Errorf("woke %d passes, want %d", wakes, c.want)
			}
		})
	}
}

// deliver calls the handler as the informer does for a change from
// before to after, where nil is a slice that does not exist.
func deliver(t *testing.T, handler cache.ResourceEventHandler, before, after *kubernetes.ResourceSlice) {
	t.Helper()
	switch {
	case before == nil:
		handler.OnAdd(watchedCopy(t, after, "1"), false)
	case after == nil:
		handler.OnDelete(cache.DeletedFinalStateUnknown{Obj: watchedCopy(t, before, "1")})
	default:
		handler.OnUpdate(watchedCopy(t, before, "1"), watchedCopy(t, after, "2"))
	}
}

func watchedCopy(t *testing.T, slice *kubernetes.ResourceSlice, version string) *unstructured.Unstructured {
	t.Helper()
	body, err := json.Marshal(slice)
	if err != nil {
		t.Fatal(err)
	}
	object := &unstructured.Unstructured{}
	if err := object.UnmarshalJSON(body); err != nil {
		t.Fatal(err)
	}
	object.SetResourceVersion(version)
	return object
}

// The fake API server ignores selectors, so this test reads them from
// the requests. An unselected watch would receive the slices of every
// machine.
func TestEveryReadOfTheSlicesSelectsThisNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolateLabels(t)
		var reads, unselected atomic.Int64
		count := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == kubernetes.ResourceSlicesPath {
					reads.Add(1)
					if r.URL.Query().Get("fieldSelector") != "spec.nodeName=node-1" {
						unselected.Add(1)
					}
				}
				next.ServeHTTP(w, r)
			})
		}
		f := startLabelLoop(t, readyNode(), count)
		if _, err := (&reader{client: f.client}).otherSlices("node-1"); err != nil {
			t.Fatal(err)
		}

		if reads.Load() < 2 || unselected.Load() != 0 {
			t.Errorf("%d of %d lists and watches did not select spec.nodeName=node-1, want none of at least 2", unselected.Load(), reads.Load())
		}
	})
}
