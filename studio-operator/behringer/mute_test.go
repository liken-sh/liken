package behringer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// The fake's check reads the bytes with code of its own.
func TestEveryInputHasItsMuteMessages(t *testing.T) {
	inputs := []string{studio.AuxInputKey}
	for number := 1; number <= 16; number++ {
		inputs = append(inputs, strconv.Itoa(number))
	}
	for _, input := range inputs {
		for _, muted := range []bool{true, false} {
			_, packet, err := muteMessage(models["XR18"], input, muted)
			if violation := behringertest.Violation(packet); err != nil || violation != "" {
				t.Errorf("the message for the input %s is %q, %v: %s", input, packet, err, violation)
			}
		}
	}
}

func TestAMixerHasNoOtherInput(t *testing.T) {
	for _, input := range []string{"", "0", "17", "99", "09", "+9", "-1", "9 ", "Aux", "lr", "9/mix/fader"} {
		if q, packet, err := muteMessage(models["XR18"], input, true); !errors.Is(err, mixer.ErrUnknownInput) || packet != nil {
			t.Errorf("the message for the input %q is %s %q, %v, want none", input, q, packet, err)
		}
	}
	if _, packet, err := muteMessage(model{}, studio.AuxInputKey, true); !errors.Is(err, mixer.ErrUnknownInput) || packet != nil {
		t.Errorf("a model that the driver doesn't know gets the message %q, %v, want none", packet, err)
	}
}

func TestAMuteIsConfirmedByTheMixer(t *testing.T) {
	cases := []struct {
		name, input string
		muted       bool
		prepare     func(m *behringertest.Mixer)
		sent        string
	}{
		{"an input", "9", true, func(*behringertest.Mixer) {}, "/ch/09/mix/on 0"},
		{"the end of a mute", "16", false, func(m *behringertest.Mixer) { m.Preset("/ch/16/mix/on", 0) }, "/ch/16/mix/on 1"},
		{"the aux input", studio.AuxInputKey, true, func(*behringertest.Mixer) {}, "/rtn/aux/mix/on 0"},
		{"an input that is muted already", "9", true, func(m *behringertest.Mixer) { m.Preset("/ch/09/mix/on", 0) }, "/ch/09/mix/on 0"},
		{"without the subscription", "9", true, func(m *behringertest.Mixer) { m.Drop("/xremote", 100) }, "/ch/09/mix/on 0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				c.prepare(r.mixer)
				r.start(t)
				asked := time.Now()
				if err := r.client.Mute(t.Context(), c.input, c.muted); err != nil || time.Since(asked) != 0 {
					t.Errorf("the mute returned %v after %s, want no error at once", err, time.Since(asked))
				}
				if got := r.mixer.Mutes(); !slices.Equal(got, []string{c.sent}) {
					t.Errorf("the mixer received %q, want %q once", got, c.sent)
				}
				got := r.reading(t).Behringer.Aux.Muted
				if number, err := strconv.Atoi(c.input); err == nil {
					got = inputAt(t, r.reading(t), number).Muted
				}
				if *got != c.muted {
					t.Errorf("the reading says %t, want %t", *got, c.muted)
				}
			})
		})
	}
}

// The network can lose the question after a mute. The mute itself is never
// sent again.
func TestALostQuestionAfterAMuteIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Drop("/xremote", 100)
		r.start(t)
		r.mixer.Before("/ch/09/mix/on", func() {
			r.mixer.Before("/ch/09/mix/on", func() { r.mixer.Drop("/ch/09/mix/on", 1) })
		})
		if err := r.client.Mute(t.Context(), "9", true); err != nil {
			t.Errorf("the mute returned %v, want no error", err)
		}
		if got := r.mixer.Mutes(); len(got) != 1 {
			t.Errorf("the mixer received %q, want one mute", got)
		}
	})
}

func TestAMuteThatTheMixerDoesNotConfirm(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(m *behringertest.Mixer)
		want    error
		sent    int
	}{
		{"the network loses the mute", func(m *behringertest.Mixer) { m.Drop("/ch/09/mix/on", 1) }, mixer.ErrNotConfirmed, 1},
		{"the mixer is off, and nobody has noticed", func(m *behringertest.Mixer) { m.Off() }, mixer.ErrUnreachable, 1},
		{"the mixer goes away before it answers", func(m *behringertest.Mixer) { m.Before("/ch/09/mix/on", m.Off) }, mixer.ErrUnreachable, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := startRig(t)
				c.prepare(r.mixer)
				asked := time.Now()
				if err := r.client.Mute(t.Context(), "9", true); !errors.Is(err, c.want) || time.Since(asked) != 2*time.Second {
					t.Errorf("the mute returned %v after %s, want %v after 2s", err, time.Since(asked), c.want)
				}
				r.mixer.On()
				r.after(time.Hour)
				if got := r.mixer.Mutes(); len(got) != c.sent {
					t.Errorf("the mixer received %q, want %d mutes and nothing later", got, c.sent)
				}
			})
		})
	}
}

func TestAMuteFailsAtOnceWithoutAConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.mixer.Off()
		r.after(time.Minute)
		asked := time.Now()
		if err := r.client.Mute(t.Context(), "9", true); !errors.Is(err, mixer.ErrUnreachable) || time.Since(asked) != 0 {
			t.Errorf("the mute returned %v after %s, want ErrUnreachable at once", err, time.Since(asked))
		}
		r.mixer.On()
		r.after(time.Hour)
		if got := r.mixer.Mutes(); got != nil {
			t.Errorf("the mixer received %q, want nothing", got)
		}
	})
}

// The end of the connection answers a mute that waits.
func TestAConnectionThatEndsFailsTheMute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.mixer.Before("/ch/09/mix/on", func() { r.mixer.Off(); r.mixer.Refuse() })
		asked := time.Now()
		if err := r.client.Mute(t.Context(), "9", true); !errors.Is(err, mixer.ErrUnreachable) || time.Since(asked) != 0 {
			t.Errorf("the mute returned %v after %s, want ErrUnreachable at once", err, time.Since(asked))
		}
	})
}

// refusing is a connection whose writes start to fail, as they do when the
// route to the mixer is gone.
type refusing struct {
	net.Conn
	refuses *atomic.Bool
}

func (c refusing) Write(packet []byte) (int, error) {
	if c.refuses.Load() {
		return 0, &net.OpError{Op: "write", Net: "udp", Err: syscall.EHOSTUNREACH}
	}
	return c.Conn.Write(packet)
}

// The reason why a connection ended is in the status and in an Event, so it
// doesn't say which input somebody wanted to mute.
func TestAMuteThatCannotBeSentNamesNoInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		dial, refuses := r.client.Dial, &atomic.Bool{}
		r.client.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, network, address)
			return refusing{conn, refuses}, err
		}
		r.start(t)
		refuses.Store(true)
		if err := r.client.Mute(t.Context(), "9", true); !errors.Is(err, mixer.ErrUnreachable) {
			t.Errorf("the mute returned %v, want ErrUnreachable", err)
		}
		synctest.Wait()
		if got, want := r.client.State().Failure, "sending to "+address+":10024: no route to host"; got != want {
			t.Errorf("the failure is %q, want %q", got, want)
		}
	})
}

func TestAnUnknownInputIsRefused(t *testing.T) {
	cases := []struct {
		name, model, input string
	}{
		{"an input that no mixer has", "XR18", "17"},
		{"a model that the driver can't read", "X32", "1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.Identify(c.model, "4.06")
				r.start(t)
				if err := r.client.Mute(t.Context(), c.input, true); !errors.Is(err, mixer.ErrUnknownInput) {
					t.Errorf("the mute returned %v, want ErrUnknownInput", err)
				}
				if got := r.mixer.Mutes(); got != nil {
					t.Errorf("the mixer received %q, want nothing", got)
				}
			})
		})
	}
}

// The caller can give up between its call and the send.
func TestTheSessionSendsNothingForACallerThatHasGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		r.client.muting <- &muteRequest{ctx: gone, input: "9", muted: true, done: make(chan error, 1)}
		synctest.Wait()
		if got := r.mixer.Mutes(); got != nil {
			t.Errorf("the mixer received %q, want nothing", got)
		}
	})
}

// A caller that gives up while it waits is told at once.
func TestAMuteEndsWithItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		r.mixer.Off()
		time.AfterFunc(time.Second, cancel)
		asked := time.Now()
		for _, wait := range []time.Duration{time.Second, time.Second} {
			if err := r.client.Mute(ctx, "9", true); !errors.Is(err, context.Canceled) || time.Since(asked) != wait {
				t.Errorf("the mute returned %v after %s, want context.Canceled after %s", err, time.Since(asked), wait)
			}
		}
		synctest.Wait()
		if got := r.mixer.Mutes(); len(got) != 1 {
			t.Errorf("the mixer received %q, want only the first mute", got)
		}
	})
}
