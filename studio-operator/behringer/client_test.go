package behringer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const address = "mixer.example.com"

// rig is a running client and the fake mixer that it reads.
type rig struct {
	client *Client
	mixer  *behringertest.Mixer
	// changes counts the calls of the listener.
	changes atomic.Int64
	stop    context.CancelFunc
	done    chan struct{}
}

// newRig returns a client that isn't running yet, so a test can prepare
// the mixer. The caller must be in a synctest bubble.
func newRig(t *testing.T) *rig {
	r := &rig{mixer: behringertest.New(t), done: make(chan struct{})}
	network := &behringertest.Network{}
	network.Connect(address+":10024", r.mixer)
	r.client = NewClient(address, func() { r.changes.Add(1) })
	r.client.Dial = network.Dial
	return r
}

func (r *rig) start(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	r.stop = stop
	go func() {
		defer close(r.done)
		r.client.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-r.done })
	synctest.Wait()
}

func startRig(t *testing.T) *rig {
	r := newRig(t)
	r.start(t)
	return r
}

// after moves the fake clock and waits until the client is idle.
func (r *rig) after(d time.Duration) mixer.State {
	time.Sleep(d)
	synctest.Wait()
	return r.client.State()
}

func (r *rig) reading(t *testing.T) *mixer.Reading {
	t.Helper()
	state := r.client.State()
	if state.Reading == nil {
		t.Fatalf("the client has no reading in the state %+v", state)
	}
	return state.Reading
}

func inputNamed(reading *mixer.Reading, number int) string {
	for _, input := range reading.Inputs {
		if input.Number == number {
			return input.Name
		}
	}
	return "(not reported)"
}

func count(all []string, one string) int {
	n := 0
	for _, item := range all {
		if item == one {
			n++
		}
	}
	return n
}

// Each model that the driver supports has the same settings. XR18V2 is
// what an XR18 with firmware 1.19 reports.
func TestTheClientReadsEachSupportedModel(t *testing.T) {
	for _, model := range []string{"X18", "XR18", "XR18V2"} {
		t.Run(model, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.Identify(model, "1.19")
				r.start(t)
				reading := r.reading(t)
				if !reading.Supported || reading.Model != model || len(reading.Inputs) != 16 || len(reading.Behringer.USB) != 18 {
					t.Errorf("the reading is %+v, want a supported %s with 16 inputs and 18 USB channels", reading, model)
				}
			})
		})
	}
}

func TestTheClientReadsAMixer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/01/config/name", "Kick")
		r.mixer.Preset("/routing/usb/02/src", 26)
		r.mixer.Preset("/routing/usb/02/pos", 10)
		r.start(t)

		state := r.client.State()
		if state.Reachable != conditions.True || state.Failure != "" {
			t.Errorf("the state is %+v, want reachable", state)
		}
		reading := r.reading(t)
		if reading.Model != "XR18" || reading.Firmware != "1.17" || !reading.Supported || len(reading.Problems) != 0 {
			t.Errorf("the reading is %+v, want a supported XR18 with firmware 1.17 and no problems", reading)
		}
		if len(reading.Inputs) != 16 || inputNamed(reading, 1) != "Kick" || inputNamed(reading, 2) != "" {
			t.Errorf("the inputs are %+v, want 16 with Kick on the first", reading.Inputs)
		}
		want := []studio.USBChannel{
			{Channel: 1, Signal: "Ch01", Input: 1, Tap: "PREEQ"},
			{Channel: 2, Signal: "Bus1", Tap: "POST"},
		}
		if got := reading.Behringer.USB; len(got) != 18 || !slices.Equal(got[:2], want) {
			t.Errorf("the USB routing is %+v, want 18 channels that start with %+v", got, want)
		}
		if r.changes.Load() != 1 {
			t.Errorf("the listener ran %d times for one read, want 1", r.changes.Load())
		}
		sent := r.mixer.Received()
		if subscribed, asked := slices.Index(sent, "/xremote"), slices.Index(sent, "/ch/01/config/name"); subscribed < 0 || subscribed > asked {
			t.Errorf("the client sent %v, want /xremote before the first setting", sent[:4])
		}
	})
}

// The subscription lapses for a few seconds when the network loses the
// renewals, and nothing says that a change was missed. The timed read
// finds it. It loses a reply too, which must not empty the status.
func TestALostChangeIsFoundByTheTimedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/02/config/name", "Snare")
		r.start(t)
		r.after(5 * time.Second)
		r.mixer.Drop("/xremote", 3)
		r.after(12 * time.Second)
		r.mixer.Set("/ch/01/config/name", "Vocal")
		synctest.Wait()
		if got := inputNamed(r.reading(t), 1); got != "" {
			t.Fatalf("input 1 is %q, want the change lost", got)
		}
		r.mixer.Drop("/ch/02/config/name", 6)
		changes := r.changes.Load()
		r.after(rereadInterval)
		r.after(time.Minute)
		reading := r.reading(t)
		if got := inputNamed(reading, 1); got != "Vocal" {
			t.Errorf("after the timed read, input 1 is %q, want Vocal", got)
		}
		if got := inputNamed(reading, 2); got != "Snare" || len(reading.Problems) != 0 {
			t.Errorf("input 2 is %q with the problems %q, want the name from before the lost replies", got, reading.Problems)
		}
		if r.changes.Load()-changes != 1 {
			t.Errorf("the listener ran %d times, want 1 for the one change", r.changes.Load()-changes)
		}
	})
}

// The labels of the routing numbers are in the order of the community
// wiki. The ends of each range and the points between two kinds of
// signal catch a list that is one entry short.
func TestTheRoutingNumbersHaveTheirLabels(t *testing.T) {
	cases := []struct {
		q     query
		index int32
		want  string
	}{
		{usbSignal(1), 0, "Ch01"}, {usbSignal(1), 15, "Ch16"}, {usbSignal(1), 16, "AuxL"}, {usbSignal(1), 18, "Fx1L"},
		{usbSignal(1), 25, "Fx4R"}, {usbSignal(1), 26, "Bus1"}, {usbSignal(1), 32, "Send1"}, {usbSignal(1), 36, "L"}, {usbSignal(1), 37, "R"},
		{usbTap(1), 0, "AIN"}, {usbTap(1), 10, "POST"},
	}
	for _, c := range cases {
		if got, err := parse(c.q, []any{c.index}); err != nil || got.text != c.want {
			t.Errorf("%s with the value %d is %q, %v, want %q", c.q, c.index, got.text, err, c.want)
		}
	}
}

func TestAChangeOnTheMixerArrivesWithoutAQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		// Long after the first subscription would have ended.
		r.after(time.Minute)
		queries := count(r.mixer.Received(), "/ch/03/config/name")
		r.mixer.Set("/ch/03/config/name", "Snare")
		r.mixer.Set("/ch/03/mix/fader", 0.75)
		synctest.Wait()

		if got := inputNamed(r.reading(t), 3); got != "Snare" {
			t.Errorf("input 3 is %q, want Snare", got)
		}
		if got := count(r.mixer.Received(), "/ch/03/config/name"); got != queries {
			t.Errorf("the client asked for the name %d times, want %d", got, queries)
		}
		if r.changes.Load() != 2 {
			t.Errorf("the listener ran %d times, want 2: the read and the new name", r.changes.Load())
		}
	})
}

func TestTheSubscriptionIsRenewedBeforeItEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.after(5 * time.Minute)
		times := r.mixer.Times("/xremote")
		if len(times) < 30 {
			t.Fatalf("the client subscribed %d times in 5 minutes, want at least 30", len(times))
		}
		for i := 1; i < len(times); i++ {
			if gap := times[i].Sub(times[i-1]); gap >= 10*time.Second {
				t.Errorf("renewal %d came after %s, and the mixer ends a subscription at 10s", i, gap)
			}
		}
	})
}

// The mixer names an input after it received the subscription and before
// it received the query of that name. The first reading has the new name,
// whether or not the query's reply is lost.
func TestANameThatChangesBeforeTheFirstReadIsCurrent(t *testing.T) {
	for _, c := range []struct {
		name string
		lost int
	}{{"the reply arrives", 0}, {"the reply is lost", 1}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.Preset("/ch/05/config/name", "Old")
				r.mixer.Drop("/ch/05/config/name", c.lost)
				r.mixer.Before("/ch/01/config/name", func() { r.mixer.Set("/ch/05/config/name", "New") })
				r.start(t)
				if got := inputNamed(r.reading(t), 5); got != "New" {
					t.Errorf("input 5 is %q, want New", got)
				}
			})
		})
	}
}

// The name changes right after the mixer sent its reply. The change
// comes second on the wire, so it wins.
func TestANameThatChangesAfterItsReplyIsCurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/05/config/name", "Old")
		r.mixer.Before("/ch/06/config/name", func() { r.mixer.Set("/ch/05/config/name", "New") })
		r.start(t)
		if got := inputNamed(r.reading(t), 5); got != "New" {
			t.Errorf("input 5 is %q, want New", got)
		}
	})
}

func TestALostReplyIsAskedForAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/04/config/name", "Bass")
		r.mixer.Drop("/ch/04/config/name", 1)
		r.start(t)
		if state := r.client.State(); state.Reading != nil {
			t.Errorf("the client published %+v before the read was complete", state.Reading)
		}
		r.after(firstRetry)
		if got := inputNamed(r.reading(t), 4); got != "Bass" {
			t.Errorf("input 4 is %q, want Bass", got)
		}
		if got := count(r.mixer.Received(), "/ch/05/config/name"); got != 1 {
			t.Errorf("the client asked %d times for a name that it had, want 1", got)
		}
	})
}

// A setting that the mixer never answers is reported and left out, and
// it doesn't hide the others. The driver keeps asking, more and more
// slowly.
func TestASettingWithNoReplyIsReportedAndNotGuessed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/04/config/name", "Bass")
		r.mixer.Drop("/ch/04/config/name", 9)
		r.start(t)
		r.after(10 * time.Second)

		reading := r.reading(t)
		if want := []string{"/ch/04/config/name wasn't answered"}; !slices.Equal(reading.Problems, want) {
			t.Errorf("the problems are %q, want %q", reading.Problems, want)
		}
		if got := inputNamed(reading, 4); got != "(not reported)" || len(reading.Inputs) != 15 {
			t.Errorf("input 4 is %q of %d inputs, want it left out of 15", got, len(reading.Inputs))
		}
		if asked := count(r.mixer.Received(), "/ch/04/config/name"); asked > 4 {
			t.Errorf("the client asked %d times in 10 seconds, want at most 4", asked)
		}

		r.after(10 * time.Minute)
		if reading := r.reading(t); inputNamed(reading, 4) != "Bass" || len(reading.Problems) != 0 {
			t.Errorf("after the mixer answered, input 4 is %q with the problems %q, want Bass and none", inputNamed(reading, 4), reading.Problems)
		}
	})
}

func TestAReplyThatDoesNotParseIsReportedAndNotGuessed(t *testing.T) {
	cases := []struct {
		name    string
		address string
		value   any
		want    string
	}{
		{"a signal past the last label", "/routing/usb/03/src", 38, "/routing/usb/03/src came with the value 38, want 0 to 37"},
		{"a negative tap", "/routing/usb/03/pos", -1, "/routing/usb/03/pos came with the value -1, want 0 to 10"},
		{"a signal as text", "/routing/usb/03/src", "Ch01", `/routing/usb/03/src came with the value "Ch01", want an integer`},
		{"a name as a number", "/ch/03/config/name", 7, "/ch/03/config/name came with the value 7, want a string"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.Preset(c.address, c.value)
				r.start(t)
				if got := r.reading(t).Problems; !slices.Equal(got, []string{c.want}) {
					t.Errorf("the problems are %q, want %q", got, c.want)
				}
			})
		})
	}
}

// A value that stops parsing is dropped, and a later one that parses
// clears the problem.
func TestAPacketThatDoesNotParseDropsTheEarlierValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/01/config/name", "Kick")
		r.start(t)
		r.mixer.Send([]byte("/ch/01/config/name\x00\x00,s\x00\x00Kick"))
		r.mixer.Send([]byte("no address"))
		synctest.Wait()
		reading := r.reading(t)
		if inputNamed(reading, 1) != "(not reported)" || len(reading.Problems) != 1 || !strings.Contains(reading.Problems[0], "doesn't parse") {
			t.Errorf("input 1 is %q with the problems %q, want it left out with one problem", inputNamed(reading, 1), reading.Problems)
		}
		r.mixer.Set("/ch/01/config/name", "Kick In")
		synctest.Wait()
		if reading := r.reading(t); inputNamed(reading, 1) != "Kick In" || len(reading.Problems) != 0 {
			t.Errorf("input 1 is %q with the problems %q, want Kick In and none", inputNamed(reading, 1), reading.Problems)
		}
	})
}

// A model that the driver doesn't know gets no query of a setting and
// no subscription.
func TestAnUnknownModelIsReportedAndNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Identify("X32", "4.06")
		r.start(t)
		r.after(time.Minute)
		reading := r.reading(t)
		if reading.Supported || reading.Model != "X32" || reading.Firmware != "4.06" || reading.Inputs != nil {
			t.Errorf("the reading is %+v, want an unsupported X32 with no inputs", reading)
		}
		if state := r.client.State(); state.Reachable != conditions.True {
			t.Errorf("Reachable is %s, want True", state.Reachable)
		}
		if sent := r.mixer.Received(); count(sent, "/xinfo") != len(sent) {
			t.Errorf("the client sent %v, want only /xinfo", sent)
		}
	})
}

func TestAnIdentityThatDoesNotParseIsReported(t *testing.T) {
	cases := []struct {
		name      string
		arguments []any
		want      string
	}{
		{"too few strings", []any{"192.0.2.10", "stage"}, "/xinfo came with 2 strings, want 4"},
		{"a number", []any{"192.0.2.10", "stage", 18, "1.17"}, "/xinfo came with the value 18, want a string"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.IdentifyAs(c.arguments...)
				r.start(t)
				reading := r.reading(t)
				if reading.Supported || reading.Model != "" || !slices.Equal(reading.Problems, []string{c.want}) {
					t.Errorf("the reading is %+v, want no model and the problem %q", reading, c.want)
				}
				r.mixer.Identify("XR18", "1.17")
				r.after(renewInterval)
				if reading := r.reading(t); !reading.Supported {
					t.Errorf("after a good reply the reading is %+v, want a supported model", reading)
				}
			})
		})
	}
}

// A mixer that goes silent is unreachable after unansweredLimit queries,
// and the client keeps what it read. When the mixer is back, the client
// reads everything again, because the settings can have changed.
func TestAMixerThatTurnsOffAndOnIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/01/config/name", "Kick")
		r.start(t)
		r.mixer.Off()
		state := r.after((unansweredLimit + 1) * renewInterval)
		if state.Reachable != conditions.False || !strings.Contains(state.Failure, "mixer.example.com:10024 didn't answer 3 /xinfo queries in 12s") {
			t.Errorf("the state is %+v, want unreachable with the count of queries", state)
		}
		if got := inputNamed(r.reading(t), 1); got != "Kick" {
			t.Errorf("while the mixer is off, input 1 is %q, want the last name", got)
		}

		r.mixer.Preset("/ch/01/config/name", "Vocal")
		r.mixer.On()
		if state := r.after(maxBackoff + unansweredLimit*renewInterval); state.Reachable != conditions.True {
			t.Errorf("the state is %+v, want reachable", state)
		}
		if got := inputNamed(r.reading(t), 1); got != "Vocal" {
			t.Errorf("after the restart, input 1 is %q, want Vocal", got)
		}
	})
}

// A mixer that restarts between two renewals misses one query. That is
// too short to be unreachable, but the subscription is gone and the
// settings can be different.
func TestAQuickRestartIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.mixer.Off()
		r.after(renewInterval + time.Second)
		r.mixer.Preset("/ch/01/config/name", "Vocal")
		r.mixer.On()
		state := r.after(renewInterval)
		if state.Reachable != conditions.True || r.mixer.Dials() != 1 {
			t.Errorf("the state is %+v after %d connections, want reachable on the first", state, r.mixer.Dials())
		}
		if got := inputNamed(r.reading(t), 1); got != "Vocal" {
			t.Errorf("after the restart, input 1 is %q, want Vocal", got)
		}
		r.mixer.Set("/ch/01/config/name", "Choir")
		synctest.Wait()
		if got := inputNamed(r.reading(t), 1); got != "Choir" {
			t.Errorf("after a change, input 1 is %q, want Choir from the new subscription", got)
		}
	})
}

// While the mixer is off, the client tries at most once a minute, one
// connection at a time.
func TestTheClientBacksOffWhileTheMixerIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Off()
		r.start(t)
		if state := r.client.State(); state.Reachable != conditions.Unknown {
			t.Errorf("before the mixer had time to answer, Reachable is %s, want Unknown", state.Reachable)
		}
		r.after(10 * time.Minute)
		settled := r.mixer.Dials()
		r.after(time.Hour)
		if tries := r.mixer.Dials() - settled; tries < 40 || tries > 60 {
			t.Errorf("the client connected %d times in an hour, want 40 to 60", tries)
		}
		if open := r.mixer.Open(); open > 1 {
			t.Errorf("%d connections are open, want at most 1", open)
		}
		if r.changes.Load() != 1 {
			t.Errorf("the listener ran %d times for one failure, want 1", r.changes.Load())
		}
	})
}

func TestARefusedConnectionIsUnreachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.mixer.Refuse()
		synctest.Wait()
		state := r.client.State()
		if state.Reachable != conditions.False || !strings.Contains(state.Failure, "reading from mixer.example.com:10024: recvfrom: connection refused") {
			t.Errorf("the state is %+v, want unreachable with the refusal", state)
		}
		if state := r.after(minBackoff); state.Reachable != conditions.True {
			t.Errorf("after the first retry the state is %+v, want reachable", state)
		}
	})
}

func TestAConnectionThatFailsToOpenNamesTheCause(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"an unknown host", &net.OpError{Op: "dial", Err: &net.DNSError{Name: address, IsNotFound: true}}, `no address found for the host "mixer.example.com"`},
		{"a DNS server that doesn't answer", &net.DNSError{Name: address, Err: "read udp 192.0.2.1:40000: i/o timeout"}, `the lookup of the host "mixer.example.com" failed`},
		{"no route", &net.OpError{Op: "dial", Err: errors.New("network is unreachable")}, "10024: network is unreachable"},
		{"another error", errors.New("no more files"), "10024: no more files"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.client.Dial = func(context.Context, string, string) (net.Conn, error) { return nil, c.err }
				r.start(t)
				state := r.client.State()
				if state.Reachable != conditions.False || !strings.Contains(state.Failure, c.want) || strings.Contains(state.Failure, "40000") {
					t.Errorf("the state is %+v, want a failure that contains %q and no local port", state, c.want)
				}
			})
		})
	}
}

func TestStoppingTheClientClosesItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		if got := r.mixer.Open(); got != 1 {
			t.Fatalf("%d connections are open, want 1", got)
		}
		changes := r.changes.Load()
		r.stop()
		<-r.done
		if got := r.mixer.Open(); got != 0 {
			t.Errorf("%d connections are open after the stop, want 0", got)
		}
		if r.changes.Load() != changes {
			t.Error("the stop changed the state, want the last one kept")
		}
	})
}

func TestAnAddressCanHaveAPort(t *testing.T) {
	cases := map[string]string{
		"mixer.example.com":      "mixer.example.com:10024",
		"mixer.example.com:9000": "mixer.example.com:9000",
		"192.0.2.10":             "192.0.2.10:10024",
		"2001:db8::10":           "[2001:db8::10]:10024",
		"[2001:db8::10]:9000":    "[2001:db8::10]:9000",
		"[2001:db8::10]":         "[2001:db8::10]:10024",
		"[fe80::10%eth0]":        "[fe80::10%eth0]:10024",
		"mixer.example.com:":     "mixer.example.com:10024",
	}
	for given, want := range cases {
		if got := NewClient(given, nil).address; got != want {
			t.Errorf("the address %q is dialed as %q, want %q", given, got, want)
		}
	}
}
