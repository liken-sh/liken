package behringer

import (
	"math"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func inputAt(t *testing.T, reading *mixer.Reading, number int) studio.MixerInput {
	t.Helper()
	for _, input := range reading.Inputs {
		if input.Number == number {
			return input
		}
	}
	t.Fatalf("the reading has no input %d", number)
	return studio.MixerInput{}
}

// The ends of the ranges, and the points where the fader's law bends.
func TestALevelIsInDecibels(t *testing.T) {
	cases := []struct {
		name  string
		q     query
		value float32
		want  string
	}{
		{"the lowest gain", preampGain(7), 0, "-12"},
		{"one step of the gain", preampGain(7), 1.0 / 144, "-11.5"},
		{"a gain in the middle", preampGain(7), 0.5, "24"},
		{"the highest gain", preampGain(7), 1, "60"},
		{"a fader that is all the way down", fader(7), 0, "-inf"},
		{"the lowest bend", fader(7), 0.0625, "-60"},
		{"the second bend", fader(7), 0.25, "-30"},
		{"the third bend", fader(7), 0.5, "-10"},
		{"unity", fader(7), 0.75, "0"},
		{"just below unity", fader(7), 0.7499, "0"},
		{"the top of a fader", fader(7), 1, "10"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, err := parse(c.q, []any{c.value}); err != nil || got.text != c.want {
				t.Errorf("%s with %v is %q, %v, want %q", c.q, c.value, got.text, err, c.want)
			}
		})
	}
}

func TestALevelOutsideItsRangeDoesNotParse(t *testing.T) {
	for _, argument := range []any{float32(-0.1), float32(1.1), float32(math.NaN()), int32(1), "1"} {
		if got, err := parse(fader(1), []any{argument}); err == nil {
			t.Errorf("a fader at %v parses as %q, want an error", argument, got.text)
		}
	}
}

func TestTheClientReadsTheSettingsOfAnInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		// Someone patched input 7 to the jack of input 9.
		r.mixer.Preset("/ch/07/config/insrc", 8)
		r.mixer.Preset("/headamp/09/gain", 0.5)
		r.mixer.Preset("/headamp/09/phantom", 1)
		r.mixer.Preset("/ch/07/mix/on", 0)
		// 18 is OFF, and 16 is a line input, which has no preamp.
		r.mixer.Preset("/ch/08/config/insrc", 18)
		r.mixer.Preset("/ch/10/config/insrc", 16)
		r.start(t)

		reading := r.reading(t)
		if len(reading.Problems) != 0 {
			t.Errorf("the problems are %q, want none", reading.Problems)
		}
		got := inputAt(t, reading, 7)
		if got.Muted == nil || !*got.Muted {
			t.Errorf("input 7 is %+v, want it muted", got)
		}
		if p := got.Preamp; p == nil || p.Number != 9 || p.GainDecibels != "24" || p.PhantomPower == nil || !*p.PhantomPower {
			t.Errorf("the preamp of input 7 is %+v, want number 9 at 24 dB with phantom power", p)
		}
		if other := inputAt(t, reading, 6); other.Muted == nil || *other.Muted || *other.Preamp.PhantomPower {
			t.Errorf("input 6 is %+v, want it on, with no phantom power", other)
		}
		for _, number := range []int{8, 10} {
			if other := inputAt(t, reading, number); other.Preamp != nil {
				t.Errorf("input %d has the preamp %+v, want none", number, other.Preamp)
			}
		}
	})
}

func TestAMuteArrivesWithoutAQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		sent := len(r.mixer.Received())
		r.mixer.Set("/ch/03/mix/on", 0)
		synctest.Wait()
		if got := inputAt(t, r.reading(t), 3); !*got.Muted {
			t.Errorf("input 3 is %+v, want it muted", got)
		}
		if got := len(r.mixer.Received()); got != sent {
			t.Errorf("the client sent %d packets for a change that arrived, want none", got-sent)
		}
	})
}

// A fader is reported only for an input whose USB tap is after it, and
// a new routing decides that again.
func TestTheFaderIsReportedOnlyWhereTheTapFollowsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/01/mix/fader", 0.5)
		r.mixer.Preset("/ch/02/mix/fader", 0.5)
		r.mixer.Preset("/routing/usb/01/pos", 10)
		r.start(t)
		if one, two := inputAt(t, r.reading(t), 1), inputAt(t, r.reading(t), 2); one.FaderDecibels != "-10" || two.FaderDecibels != "" {
			t.Errorf("the faders are %q and %q, want -10 and none", one.FaderDecibels, two.FaderDecibels)
		}
		r.mixer.Set("/routing/usb/02/pos", 10)
		synctest.Wait()
		if two := inputAt(t, r.reading(t), 2); two.FaderDecibels != "-10" {
			t.Errorf("after the tap moved, the fader of input 2 is %q, want -10", two.FaderDecibels)
		}
	})
}

// Somebody moves a control for three seconds. Each change that the
// listener hears is a write of the status, so it hears one.
func TestAControlIsReportedAfterItRests(t *testing.T) {
	for _, c := range []struct {
		name, address string
		read          func(studio.MixerInput) string
		before, after string
	}{
		{"a fader", "/ch/01/mix/fader", func(i studio.MixerInput) string { return i.FaderDecibels }, "-10", "10"},
		{"a gain", "/headamp/01/gain", func(i studio.MixerInput) string { return i.Preamp.GainDecibels }, "24", "60"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.mixer.Preset("/routing/usb/01/pos", 10)
				r.mixer.Preset(c.address, 0.5)
				r.start(t)
				changes := r.changes.Load()
				for step := 1; step <= 30; step++ {
					r.mixer.Set(c.address, 0.5+float64(step)/60)
					r.after(100 * time.Millisecond)
				}
				if got := c.read(inputAt(t, r.reading(t), 1)); got != c.before {
					t.Errorf("while it moves, it is at %q, want %q", got, c.before)
				}
				r.after(restTime)
				if got := c.read(inputAt(t, r.reading(t), 1)); got != c.after {
					t.Errorf("after it rested, it is at %q, want %q", got, c.after)
				}
				if got := r.changes.Load() - changes; got != 1 {
					t.Errorf("the listener ran %d times, want 1", got)
				}
			})
		})
	}
}

// One fader that never stops doesn't hold back another one, and a fader
// that comes back to where it was changes nothing.
func TestEachFaderRestsOnItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		for _, channel := range []string{"01", "02", "03"} {
			r.mixer.Preset("/routing/usb/"+channel+"/pos", 10)
			r.mixer.Preset("/ch/"+channel+"/mix/fader", 0.5)
		}
		r.start(t)
		changes := r.changes.Load()
		r.mixer.Set("/ch/02/mix/fader", 1.0)
		r.mixer.Set("/ch/03/mix/fader", 1.0)
		r.mixer.Set("/ch/03/mix/fader", 0.5)
		for step := range 15 {
			r.mixer.Set("/ch/01/mix/fader", 0.6+float64(step%2)/10)
			r.after(100 * time.Millisecond)
		}
		reading := r.reading(t)
		for number, want := range map[int]string{1: "-10", 2: "10", 3: "-10"} {
			if got := inputAt(t, reading, number).FaderDecibels; got != want {
				t.Errorf("the fader of input %d is at %q, want %q", number, got, want)
			}
		}
		if got := r.changes.Load() - changes; got != 1 {
			t.Errorf("the listener ran %d times, want 1 for the fader that rested", got)
		}
	})
}

func TestTheClientReadsWhichInputsTakeTheirSoundFromUSB(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.mixer.Preset("/ch/15/preamp/rtnsw", 1)
		r.mixer.Preset("/ch/15/config/rtnsrc", 14)
		r.mixer.Preset("/rtn/aux/config/name", "Phone")
		r.mixer.Preset("/rtn/aux/mix/on", 0)
		r.start(t)
		reading := r.reading(t)
		if got := inputAt(t, reading, 15).FromUSB; got != 15 {
			t.Errorf("input 15 takes USB channel %d, want 15", got)
		}
		if got := inputAt(t, reading, 14).FromUSB; got != 0 {
			t.Errorf("input 14 takes USB channel %d, want its jack", got)
		}
		muted := true
		if got, want := reading.Behringer.Aux, (&studio.AuxInput{Name: "Phone", Muted: &muted}); !reflect.DeepEqual(got, want) {
			t.Errorf("the aux input is %+v, want %+v", got, want)
		}
	})
}
