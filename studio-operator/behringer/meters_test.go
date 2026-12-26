package behringer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
)

// metersRig follows the levels of a fake mixer.
type metersRig struct {
	mixer *behringertest.Mixer
	// levels and failures have what the function delivered.
	levels   [][]float64
	failures []error
}

func startMeters(t *testing.T, prepare func(m *behringertest.Mixer)) *metersRig {
	r := &metersRig{mixer: behringertest.New(t)}
	prepare(r.mixer)
	network := &behringertest.Network{}
	network.Connect(address+":10024", r.mixer)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		FollowLevels(ctx, network.Dial, address, func(levels []float64, err error) {
			if err != nil {
				r.failures = append(r.failures, err)
				return
			}
			r.levels = append(r.levels, levels)
		})
	}()
	t.Cleanup(func() {
		stop()
		<-done
		if open := r.mixer.Open(); open != 0 {
			t.Errorf("%d connections are open after the stop, want 0", open)
		}
	})
	synctest.Wait()
	return r
}

func on(*behringertest.Mixer) {}

// play sends a level packet every 50 ms, as a mixer does.
func (r *metersRig) play(d time.Duration, level float64) {
	for range d / (50 * time.Millisecond) {
		r.mixer.SendLevels(map[int]float64{6: level})
		time.Sleep(50 * time.Millisecond)
	}
	synctest.Wait()
}

func TestTheLevelsArriveInDecibels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startMeters(t, on)
		r.mixer.SendLevels(map[int]float64{6: -18.5, 16: -3.25})
		synctest.Wait()
		if len(r.levels) != 1 || len(r.levels[0]) != 40 {
			t.Fatalf("the levels are %v, want one set of 40", r.levels)
		}
		for signal, want := range map[string]float64{"Ch07": -18.5, "AuxL": -3.25, "Ch01": -128} {
			at, known := MeterPlace(signal)
			if !known || r.levels[0][at] != want {
				t.Errorf("%s is at place %d (%v) with %v dBFS, want %v", signal, at, known, r.levels[0], want)
			}
		}
	})
}

// The mixer sends 16 inputs, the two sides of Aux and of 4 effects, 6
// buses, 4 effect sends, and the two sides of the main mix, and then the
// monitor, which no USB channel can carry.
func TestEverySignalHasItsPlaceInTheBank(t *testing.T) {
	for signal, want := range map[string]int{
		"Ch01": 0, "Ch16": 15, "AuxL": 16, "AuxR": 17, "Fx1L": 18, "Fx4R": 25,
		"Bus1": 26, "Bus6": 31, "Send1": 32, "Send4": 35, "L": 36, "R": 37,
	} {
		if got, known := MeterPlace(signal); !known || got != want {
			t.Errorf("%s is at %d, %v, want %d", signal, got, known, want)
		}
	}
	if at, known := MeterPlace("Ch17"); known {
		t.Errorf("Ch17 is at %d, want no place", at)
	}
}

// The subscription ends 10 seconds after a request, and one lost request
// must not end it.
func TestTheLevelsKeepComingThroughALostRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startMeters(t, on)
		r.play(30*time.Second, -20)
		r.mixer.Drop("/meters", 1)
		r.play(30*time.Second, -20)
		if len(r.levels) != 1200 || len(r.failures) != 0 {
			t.Errorf("%d sets of levels arrived with the failures %v, want 1200 and none", len(r.levels), r.failures)
		}
		if dials := r.mixer.Dials(); dials != 1 {
			t.Errorf("there were %d connections, want 1", dials)
		}
		if sent := r.mixer.Received(); count(sent, "/meters") != len(sent) {
			t.Errorf("the function sent %v, want only /meters", sent)
		}
	})
}

// A mixer that turns off is one failure, however often the function
// tries again, and the levels come back with the mixer.
func TestTheLevelsStopAndComeBackWithTheMixer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startMeters(t, on)
		r.play(time.Second, -20)
		r.mixer.Off()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if len(r.failures) != 1 || !strings.Contains(r.failures[0].Error(), "mixer.example.com:10024 sent no levels for 5s") {
			t.Errorf("the failures are %v, want one that names the silence", r.failures)
		}
		if tries := r.mixer.Dials(); tries > 15 {
			t.Errorf("the function connected %d times in 10 minutes, want at most 15", tries)
		}
		before := len(r.levels)
		r.mixer.On()
		r.play(2*time.Minute, -20)
		if len(r.levels) == before {
			t.Error("no levels arrived after the mixer was on again")
		}
	})
}

func TestAPacketThatIsNotTheBankIsIgnored(t *testing.T) {
	blob := func(size string) string { return "/meters/1\x00\x00\x00,b\x00\x00" + size }
	cases := map[string]string{
		"a setting":              "/ch/01/mix/on\x00\x00\x00,i\x00\x00\x00\x00\x00\x01",
		"no blob":                "/meters/1\x00\x00\x00,i\x00\x00\x00\x00\x00\x01",
		"another count":          blob("\x00\x00\x00\x06\x01\x00\x00\x00\x00\x00\x00\x00"),
		"a count with no levels": blob("\x00\x00\x00\x04\x28\x00\x00\x00"),
		"a blob that is short":   blob("\x00\x00\x00\x02\x28\x00\x00\x00"),
		"no text":                "\x01\x02",
	}
	for name, packet := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := startMeters(t, on)
				r.mixer.Send([]byte(packet))
				synctest.Wait()
				if len(r.levels) != 0 || len(r.failures) != 0 {
					t.Errorf("the packet gave the levels %v and the failures %v, want neither", r.levels, r.failures)
				}
			})
		})
	}
}

func TestARefusedMeterConnectionNamesTheCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startMeters(t, on)
		r.mixer.Refuse()
		synctest.Wait()
		if len(r.failures) != 1 || !strings.Contains(r.failures[0].Error(), "connection refused") {
			t.Errorf("the failures are %v, want the refusal", r.failures)
		}
	})
}

func TestALevelConnectionThatDoesNotOpenNamesTheCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		var failures []error
		dial := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no more files") }
		go FollowLevels(ctx, dial, address, func(_ []float64, err error) { failures = append(failures, err) })
		time.Sleep(time.Minute)
		synctest.Wait()
		stop()
		synctest.Wait()
		if len(failures) != 1 || !strings.Contains(failures[0].Error(), "no more files") {
			t.Errorf("the failures are %v, want one for all the attempts", failures)
		}
	})
}

// The operator's own client never asks for levels.
func TestTheClientDoesNotSubscribeToLevels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := startRig(t)
		r.after(time.Hour)
		if slices.Contains(r.mixer.Received(), "/meters") {
			t.Error("the client sent /meters, want only queries and /xremote")
		}
	})
}
