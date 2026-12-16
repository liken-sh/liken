package main

import (
	"io"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

// recordingClient returns a client and a recorder whose requests go
// through an eventstest fake in front of handler.
func recordingClient(t *testing.T, handler http.Handler) (*apiclient.Client, *events.Recorder, *eventstest.Events) {
	t.Helper()
	recorded := &eventstest.Events{}
	client := testClient(t, recorded.Around(handler))
	recorder := events.New(t.Context(), client, component, events.Options{Instance: "node-1", Log: io.Discard})
	return client, recorder, recorded
}

// posted returns the Events about the Machine node-1 as
// "Type Reason: message", in the order the fake received them.
func posted(recorded *eventstest.Events) []string {
	synctest.Wait()
	var out []string
	for _, e := range recorded.About(machineKind, "node-1") {
		if e.Metadata.Namespace != "default" {
			out = append(out, "outside default: "+e.Reason)
		}
		out = append(out, e.Type+" "+e.Reason+": "+e.Message)
	}
	return out
}

var crashTime = testNow.Add(-time.Hour)

var roamTime = testNow.Add(-time.Minute)

func onRadio(w *machine.WirelessStatus) machine.MachineStatus {
	return machine.MachineStatus{Network: machine.NetworkStatus{
		Interfaces: []machine.InterfaceStatus{{Name: "wlan0", Wireless: w}},
	}}
}

func TestAStatusWritePostsTheEventOfEachChange(t *testing.T) {
	converged := api.Condition{Type: "SpecConverged", Status: api.ConditionTrue, Reason: "Converged", Message: "This boot applied the current spec"}
	ready := api.Condition{Type: "Ready", Status: api.ConditionTrue, Reason: "Reconciled"}
	cases := []struct {
		name    string
		stored  machine.MachineStatus
		written machine.MachineStatus
		want    []string
	}{
		{
			name:   "a spec the operator refuses to stage",
			stored: machine.MachineStatus{Conditions: []api.Condition{converged, ready}},
			written: machine.MachineStatus{Conditions: []api.Condition{
				{Type: "SpecConverged", Status: api.ConditionFalse, Reason: "StagingRejected", Message: "role data may only grow"},
				{Type: "Ready", Status: api.ConditionFalse, Reason: "Blocked", Message: "SpecConverged is False"},
			}},
			want: []string{
				"Warning StagingRejected: SpecConverged is False: role data may only grow",
				"Warning Blocked: Ready is False: SpecConverged is False",
			},
		},
		{
			name: "a release that fell back at boot",
			stored: machine.MachineStatus{Conditions: []api.Condition{
				{Type: "VersionConverged", Status: api.ConditionFalse, Reason: "RebootRequested"},
			}},
			written: machine.MachineStatus{Conditions: []api.Condition{
				{Type: "VersionConverged", Status: api.ConditionFalse, Reason: "RejectedLastBoot", Message: "the machine tried release 2026.10.1 on slot b and fell back"},
			}},
			want: []string{"Warning RejectedLastBoot: VersionConverged is False: the machine tried release 2026.10.1 on slot b and fell back"},
		},
		{
			name:   "a reboot requested to apply the spec",
			stored: machine.MachineStatus{Conditions: []api.Condition{converged}},
			written: machine.MachineStatus{Conditions: []api.Condition{
				{Type: "SpecConverged", Status: api.ConditionFalse, Reason: "RebootRequested", Message: "rebooting to apply spec 1a2b3c4d"},
			}},
			want: []string{"Normal RebootRequested: SpecConverged is False: rebooting to apply spec 1a2b3c4d"},
		},
		{
			name:    "a new condition with no message",
			stored:  machine.MachineStatus{},
			written: machine.MachineStatus{Conditions: []api.Condition{ready}},
			want:    []string{"Normal Reconciled: Ready is True"},
		},
		{
			name:   "a new message alone, and RebootApproved",
			stored: machine.MachineStatus{Conditions: []api.Condition{converged}},
			written: machine.MachineStatus{Conditions: []api.Condition{
				{Type: "SpecConverged", Status: api.ConditionTrue, Reason: "Converged", Message: "another message"},
				{Type: machine.RebootApprovedCondition, Status: api.ConditionTrue, Reason: "DisruptionBudgetAllows"},
			}},
			want: nil,
		},
		{
			name:   "a new kernel crash",
			stored: machine.MachineStatus{},
			written: machine.MachineStatus{LastCrash: &machine.CrashStatus{
				Time: &crashTime, Reason: "Panic", Message: "Kernel panic - not syncing: VFS",
			}},
			want: []string{"Warning KernelCrashed: The kernel recorded a Panic at 2026-07-06T11:00:00Z: Kernel panic - not syncing: VFS. status.lastCrash has the records"},
		},
		{
			name:    "a crash the status already names",
			stored:  machine.MachineStatus{LastCrash: &machine.CrashStatus{Time: &crashTime, Reason: "Panic"}},
			written: machine.MachineStatus{LastCrash: &machine.CrashStatus{Time: &crashTime, Reason: "Panic"}},
			want:    nil,
		},
		{
			name:    "a new refused boot",
			stored:  machine.MachineStatus{LastFailStop: &machine.FailStop{Reason: "an older refusal", Time: crashTime.Add(-time.Hour)}},
			written: machine.MachineStatus{LastFailStop: &machine.FailStop{Reason: "no disk holds machineState", Time: crashTime}},
			want:    []string{"Warning BootRefused: init refused the boot at 2026-07-06T11:00:00Z and powered the machine off: no disk holds machineState"},
		},
		{
			name:    "a radio that moved to another access point",
			stored:  onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:11:22:33", Frequency: 5180, Band: "5GHz", AssociatedAt: &crashTime}),
			written: onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:44:55:66", Frequency: 2437, Band: "2.4GHz", AssociatedAt: &roamTime}),
			want:    []string{"Normal Roamed: wlan0 moved from 04:4a:2c:11:22:33 on 5180 MHz (5GHz) to 04:4a:2c:44:55:66 on 2437 MHz (2.4GHz)"},
		},
		{
			name:   "a radio that rejoined after it lost its access point",
			stored: onRadio(&machine.WirelessStatus{State: machine.WirelessAssociating, LastDisconnectReason: 4}),
			written: onRadio(&machine.WirelessStatus{
				BSSID: "04:4a:2c:44:55:66", Frequency: 2437, Band: "2.4GHz", AssociatedAt: &roamTime, LastDisconnectReason: 4,
			}),
			want: []string{"Normal Associated: wlan0 associated with 04:4a:2c:44:55:66 on 2437 MHz (2.4GHz) after it lost its access point (reason 4, disassociated because of inactivity)"},
		},
		{
			name:    "the first association of a boot",
			stored:  machine.MachineStatus{},
			written: onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:11:22:33", Frequency: 5180, Band: "5GHz", AssociatedAt: &roamTime}),
			want:    []string{"Normal Associated: wlan0 associated with 04:4a:2c:11:22:33 on 5180 MHz (5GHz)"},
		},
		{
			name:    "a radio that stayed with its access point",
			stored:  onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:11:22:33", Frequency: 5180, AssociatedAt: &roamTime}),
			written: onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:11:22:33", Frequency: 5745, AssociatedAt: &roamTime}),
			want:    nil,
		},
		{
			name:    "a radio that lost its access point",
			stored:  onRadio(&machine.WirelessStatus{BSSID: "04:4a:2c:11:22:33", Frequency: 5180, AssociatedAt: &roamTime}),
			written: onRadio(&machine.WirelessStatus{State: machine.WirelessAssociating, LastDisconnectReason: 4}),
			want:    nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, recorder, recorded := recordingClient(t, http.NotFoundHandler())
				m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1", UID: "uid-1"}}

				postStatusEvents(machineEvents{recorder, machineReference(m)}, &c.stored, &c.written)

				if got := posted(recorded); !slices.Equal(got, c.want) {
					t.Errorf("the posted Events are %q, want %q", got, c.want)
				}
			})
		})
	}
}

// refusingOnce fails the first request with method and path with a
// 500, and passes every other request to next.
func refusingOnce(next http.Handler, method, path string) http.Handler {
	refused := false
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !refused && r.Method == method && r.URL.Path == path {
			refused = true
			http.Error(w, "etcd is unavailable", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// A failed status write posts nothing, so the next pass finds the
// same transitions and posts them.
func TestAPassPostsItsTransitionsAfterTheWriteSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		fake := newPassAPI()
		client, recorder, recorded := recordingClient(t,
			refusingOnce(fake, http.MethodPut, kubernetes.MachinesPath+"/node-1/status"))
		r := &reader{client: client, recorder: recorder}
		o := metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds)
		mm := newMachineMetrics(o, &fetcher{})
		pass := func() error {
			current, err := r.machine("node-1")
			if err != nil {
				t.Fatalf("reading the Machine: %v", err)
			}
			return reconcile(r, current, "lab", &fetcher{}, mm, nil)
		}

		if err := pass(); err == nil {
			t.Fatal("the first pass returned no error, want the error of the refused status write")
		}
		if got := posted(recorded); len(got) != 0 {
			t.Fatalf("the refused write posted %q, want no Events", got)
		}

		if err := pass(); err != nil {
			t.Fatalf("running the pass: %v", err)
		}
		written, err := kubernetes.GetMachine(client, "node-1")
		if err != nil {
			t.Fatalf("reading the Machine: %v", err)
		}
		first := posted(recorded)
		if len(first) != len(written.Status.Conditions) {
			t.Errorf("the successful write posted %d Events for %d conditions: %q, want one for each", len(first), len(written.Status.Conditions), first)
		}

		if err := pass(); err != nil {
			t.Fatalf("running the pass: %v", err)
		}
		if got := posted(recorded); len(got) != len(first) {
			t.Errorf("a settled pass posted %q, want no more Events", got[len(first):])
		}
	})
}

func TestAStatusRetryPostsOnlyTransitionsFromTheFreshCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		server := newPassAPI()
		server.CheckVersions()
		client, recorder, recorded := recordingClient(t, server)
		r := &reader{client: client}
		stale, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		// Another pass published everything except the new clock
		// reading after this one read the Machine.
		runPasses(t, server, r)
		first := time.Now()
		time.Sleep(time.Minute)
		if err := factsTree.WriteTime(machine.TimeStatus{State: machine.TimeUnsynchronized}); err != nil {
			t.Fatal(err)
		}
		r.recorder = recorder
		mm := newMachineMetrics(metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds), &fetcher{})
		if err := reconcile(r, stale, "lab", &fetcher{}, mm, nil); err != nil {
			t.Fatal(err)
		}
		current, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(current.Status.Conditions, "FactsPublished"); c == nil || !c.LastTransitionTime.Equal(first) {
			t.Errorf("FactsPublished = %+v, want the transition at %v", c, first)
		}
		if c := api.FindCondition(current.Status.Conditions, clockSynchronizedCondition); c == nil || !c.LastTransitionTime.Equal(time.Now()) {
			t.Errorf("ClockSynchronized = %+v, want the transition at %v", c, time.Now())
		}
		want := []string{"Normal Unsynchronized: ClockSynchronized is False: No time source answered in the last three polls"}
		if got := posted(recorded); !slices.Equal(got, want) {
			t.Errorf("the retry posted %q, want %q", got, want)
		}
	})
}

func TestTheDrainPostsTheCordonItApplies(t *testing.T) {
	since := drainNow.Add(-time.Minute).Format(time.RFC3339)
	cases := []struct {
		name string
		api  *drainAPI
		node *nodeObject
		want []string
	}{
		{"an uncordoned node", &drainAPI{pods: []kubernetes.Pod{pod("web", "default")}}, drainNode(false, false, ""),
			[]string{"Normal Cordoned: Cordoned the Node node-4 before the reboot. Pods to evict: 1"}},
		{"a node the drain cordoned already", &drainAPI{}, drainNode(true, true, since), nil},
		{"a cordon that fails", &drainAPI{patchFail: true}, drainNode(false, false, ""), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, recorder, recorded := recordingClient(t, c.api.handler())
				m := &machine.Machine{Metadata: api.ObjectMeta{Name: "node-1"}}

				gateThroughDrain(&reader{client: client}, c.node, rebootingConvergence(), drainNow, machineEvents{recorder, machineReference(m)}, nil)

				if got := posted(recorded); !slices.Equal(got, c.want) {
					t.Errorf("the posted Events are %q, want %q", got, c.want)
				}
			})
		})
	}
}

func TestAPassPostsTheUncordonAfterTheReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		node := readyNode()
		node["spec"] = map[string]any{"unschedulable": true}
		node["metadata"].(map[string]any)["annotations"] = map[string]any{cordonedAnnotation: "true"}
		fake := newPassAPIWithNode(node)
		client, recorder, recorded := recordingClient(t, fake)
		r := &reader{client: client, recorder: recorder}
		current, err := r.machine("node-1")
		if err != nil {
			t.Fatalf("reading the Machine: %v", err)
		}
		mm := newMachineMetrics(metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds), &fetcher{})

		if err := reconcile(r, current, "lab", &fetcher{}, mm, nil); err != nil {
			t.Fatalf("reconciling the Machine: %v", err)
		}

		want := "Normal Uncordoned: Uncordoned the Node node-1 after its reboot"
		if got := posted(recorded); !slices.Contains(got, want) {
			t.Errorf("the posted Events are %q, want them to include %q", got, want)
		}
	})
}

func TestCreatingTheMachinePostsMachineJoined(t *testing.T) {
	cases := []struct {
		name   string
		exists bool
		want   []string
	}{
		{"an absent Machine", false, []string{"Normal MachineJoined: Created the Machine from the boot manifest, because the cluster had none"}},
		{"a Machine that exists", true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, recorder, recorded := recordingClient(t, (&machineAPI{exists: c.exists}).handler())

				if _, err := ensureMachine(client, seedMachine(), recorder); err != nil {
					t.Fatalf("ensuring the Machine: %v", err)
				}

				if got := posted(recorded); !slices.Equal(got, c.want) {
					t.Errorf("the posted Events are %q, want %q", got, c.want)
				}
			})
		})
	}
}
