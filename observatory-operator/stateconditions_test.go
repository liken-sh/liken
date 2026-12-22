package main

// The state conditions of a device, which procedure triggers read, and
// the Events that their transitions post.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// settle waits until the status writer has written every status.
func (w *world) settle() {
	time.Sleep(2 * statusWindow)
	synctest.Wait()
}

// stateOf returns one condition of a device as "<status> <reason>:
// <message>", or "" when the device has no such condition.
func (w *world) stateOf(kind observatory.Kind, name, condition string) string {
	w.t.Helper()
	object, _ := decode[deviceObject](w.t, w.api, kindCollection(kind), name)
	c := conditionOf(object.Status.Conditions, condition)
	if c.Type == "" {
		return ""
	}
	return fmt.Sprintf("%s %s: %s", c.Status, c.Reason, c.Message)
}

// eventsWith returns the Events about a device whose reason is one of
// reasons, as "<type> <reason>: <message> x<count>".
func (w *world) eventsWith(kind observatory.Kind, name string, reasons ...string) []string {
	var out []string
	for _, e := range w.api.recorded.About(kind.Name, name) {
		if slices.Contains(reasons, e.Reason) {
			out = append(out, fmt.Sprintf("%s %s: %s x%d", e.Type, e.Reason, e.Message, e.Count))
		}
	}
	return out
}

func TestAConnectedDeviceReportsItsState(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		for _, c := range []struct {
			kind      observatory.Kind
			name      string
			condition string
			want      string
		}{
			{observatory.DomeKind, "lab", observatory.ConditionParked, "False Unparked: Dome lab is unparked"},
			{observatory.DomeKind, "lab", observatory.ConditionOpen, "True Open: The shutter of Dome lab is open"},
			{observatory.MountKind, "east", observatory.ConditionParked, "False Unparked: Mount east is unparked"},
			{observatory.DustCapKind, "east", observatory.ConditionOpen, "True Open: DustCap east is open"},
			{observatory.FlatPanelKind, "east", observatory.ConditionLit, "False LightOff: The light of FlatPanel east is off"},
			{observatory.CameraKind, "east-main", observatory.ConditionCooling, "False CoolerOff: The cooler of Camera east-main is off"},
			{observatory.WeatherStationKind, "lab", observatory.ConditionSafe, "True Safe: WeatherStation lab reports Safe"},
			// A device of a telescope that no reservation holds is not
			// connected, so it has no state conditions.
			{observatory.MountKind, "west", observatory.ConditionParked, ""},
		} {
			if got := w.stateOf(c.kind, c.name, c.condition); got != c.want {
				t.Errorf("%s %s %s = %q\nwant %q", c.kind.Name, c.name, c.condition, got, c.want)
			}
		}
	})
}

// Each state condition after the device switches to its other state,
// and the Unknown condition of a driver that reports neither state.
func TestTheOtherSideOfEachState(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask("lab-observatory", "Dome Simulator", "DOME_SHUTTER", "SHUTTER_OPEN=Off", "SHUTTER_CLOSE=On")
		w.indi.ask("east-telescope", "Dust Cover Simulator", "CAP_PARK", "PARK=On", "UNPARK=Off")
		w.indi.ask("east-telescope", "Light Panel Simulator", "FLAT_LIGHT_CONTROL", "FLAT_LIGHT_ON=On", "FLAT_LIGHT_OFF=Off")
		w.indi.ask("east-telescope", "CCD Simulator", "CCD_COOLER", "COOLER_ON=On", "COOLER_OFF=Off")
		w.indi.ask("lab-observatory", "Dome Simulator", "DOME_PARK", "PARK=Off", "UNPARK=Off")
		w.indi.setState("lab-observatory", "Weather Simulator", "SAFETY_STATUS", "Idle")
		w.settle()
		for _, c := range []struct {
			kind      observatory.Kind
			name      string
			condition string
			want      string
		}{
			{observatory.DomeKind, "lab", observatory.ConditionOpen, "False Closed: The shutter of Dome lab is closed"},
			{observatory.DustCapKind, "east", observatory.ConditionOpen, "False Closed: DustCap east is closed"},
			{observatory.FlatPanelKind, "east", observatory.ConditionLit, "True LightOn: The light of FlatPanel east is on"},
			{observatory.CameraKind, "east-main", observatory.ConditionCooling, "True CoolerOn: The cooler of Camera east-main is on"},
			{observatory.DomeKind, "lab", observatory.ConditionParked, "Unknown NotReported: Dome lab reports neither PARK nor UNPARK On in DOME_PARK"},
			{observatory.WeatherStationKind, "lab", observatory.ConditionSafe, "Unknown NotReported: WeatherStation lab reports no safety level"},
		} {
			if got := w.stateOf(c.kind, c.name, c.condition); got != c.want {
				t.Errorf("%s %s %s = %q\nwant %q", c.kind.Name, c.name, c.condition, got, c.want)
			}
		}
	})
}

// A dome that parks reports Moving while DOME_PARK is Busy, then
// Parked, and each transition posts one Event.
func TestADomeReportsItsParkAndUnpark(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		// The dome does not park while the mount is unparked.
		w.indi.ask("east-telescope", "Telescope Simulator", "TELESCOPE_PARK", "PARK=On", "UNPARK=Off")
		w.relayedLast("lab-observatory", "TELESCOPE_PARK", mountsParkedToLab)

		w.indi.setState("lab-observatory", "Dome Simulator", "DOME_PARK", "Busy")
		w.settle()
		if got, want := w.stateOf(observatory.DomeKind, "lab", observatory.ConditionParked), "Unknown Moving: Dome lab is moving"; got != want {
			t.Errorf("Parked = %q, want %q", got, want)
		}
		w.indi.ask("lab-observatory", "Dome Simulator", "DOME_PARK", "PARK=On", "UNPARK=Off")
		w.settle()
		if got, want := w.stateOf(observatory.DomeKind, "lab", observatory.ConditionParked), "True Parked: Dome lab is parked"; got != want {
			t.Errorf("Parked = %q, want %q", got, want)
		}
		w.indi.ask("lab-observatory", "Dome Simulator", "DOME_PARK", "PARK=Off", "UNPARK=On")
		w.settle()

		want := []string{
			"Normal Unparked: Dome lab is unparked x2",
			"Normal Moving: Dome lab is moving x1",
			"Normal Parked: Dome lab is parked x1",
		}
		if got := w.eventsWith(observatory.DomeKind, "lab", "Unparked", "Moving", "Parked"); !slices.Equal(got, want) {
			t.Errorf("events = %q\nwant %q", got, want)
		}
	})
}

// A weather station that turns unsafe posts a Warning, and one that
// turns safe again posts a Normal Event.
func TestAWeatherStationThatTurnsUnsafeWarns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		for _, state := range []string{"Busy", "Alert", "Ok"} {
			w.indi.setState("lab-observatory", "Weather Simulator", "SAFETY_STATUS", state)
			w.settle()
		}
		want := []string{
			"Normal Safe: WeatherStation lab reports Safe x2",
			"Warning Warning: WeatherStation lab reports Warning x1",
			"Warning Danger: WeatherStation lab reports Danger x1",
		}
		if got := w.eventsWith(observatory.WeatherStationKind, "lab", "Safe", "Warning", "Danger"); !slices.Equal(got, want) {
			t.Errorf("events = %q\nwant %q", got, want)
		}
	})
}

// A device that disconnects drops its state conditions, so a trigger
// never reads a stale state.
func TestADisconnectedDeviceHasNoState(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask("east-telescope", "Dust Cover Simulator", "CONNECTION", "CONNECT=Off", "DISCONNECT=On")
		w.settle()
		dustCap, _ := decode[observatory.DustCap](t, w.api, kindCollection(observatory.DustCapKind), "east")
		var types []string
		for _, c := range dustCap.Status.Conditions {
			types = append(types, c.Type)
		}
		if want := []string{observatory.ConditionParentFound, observatory.ConditionReady}; !slices.Equal(types, want) {
			t.Errorf("conditions = %v, want %v", types, want)
		}
	})
}

// loseNode makes a device's pod not Ready while the INDI server keeps
// the driver's last properties. TCP shows a lost node only much later.
func (w *indiWorld) loseNode(pod string) {
	w.mu.Lock()
	w.lost[pod] = true
	w.mu.Unlock()
	w.api.setPodUnready(pod)
}

// A station that goes quiet during a session has a Safe that says so,
// so a trigger on `status: Unknown` can close the roof.
func TestASilentWeatherStationIsNotKnownToBeSafe(t *testing.T) {
	t.Parallel()
	safe := func(w *world) string {
		return w.stateOf(observatory.WeatherStationKind, "lab", observatory.ConditionSafe)
	}
	cases := []struct {
		name   string
		quiets func(w *world)
		want   string
	}{
		{"its pod does not start again", func(w *world) {
			w.api.holdPending("lab-weatherstation")
			w.api.deleteNamed(podsCollection, "lab-weatherstation")
		}, "Unknown NotConnected: Pod lab-weatherstation of WeatherStation lab is not ready"},
		{"its driver does not connect again", func(w *world) {
			w.indi.hold("Weather Simulator", "CONNECTION")
			w.api.deleteNamed(podsCollection, "lab-weatherstation")
		}, "Unknown NotConnected: WeatherStation lab is not connected"},
		{"its driver reports no weather", func(w *world) {
			w.indi.withhold("Weather Simulator", "SAFETY_STATUS")
			w.api.deleteNamed(podsCollection, "lab-weatherstation")
		}, "Unknown NotReported: WeatherStation lab reports no safety level"},
		{"its node is lost, and the INDI server still shows its last report", func(w *world) {
			w.indi.loseNode("lab-weatherstation")
		}, "Unknown NotConnected: Pod lab-weatherstation of WeatherStation lab is not ready"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				c.quiets(w)
				time.Sleep(time.Minute)
				w.settle()
				if got := safe(w); got != c.want {
					t.Errorf("Safe = %q, want %q", got, c.want)
				}
			})
		})
	}
}

func TestAWeatherStationWithNoSessionHasNoSafe(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 15*time.Minute)
		w.settle()
		if got := w.stateOf(observatory.WeatherStationKind, "lab", observatory.ConditionSafe); got != "" {
			t.Errorf("Safe = %q, want no condition", got)
		}
	})
}

// inErrorAndConnected returns a world whose station's driver refuses
// spec.updatePeriod after its pod restarts, so the station is in Error
// and still reports the weather.
func inErrorAndConnected(t *testing.T) *world {
	w := startWorld(t)
	w.amend(observatory.WeatherStationKind, "lab", func(spec map[string]any) { spec["updatePeriod"] = 30 })
	w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
	w.phase("east-tonight", observatory.ReservationReady, 15*time.Minute)
	w.settle()
	w.indi.refuse("Weather Simulator", "WEATHER_UPDATE")
	w.api.deleteNamed(podsCollection, "lab-weatherstation")
	w.until(5*time.Minute, "the station is not in Error", func() bool {
		station, _ := decode[deviceObject](t, w.api, kindCollection(observatory.WeatherStationKind), "lab")
		return station.Status.Phase == observatory.DeviceError
	})
	return w
}

// The driver refuses a setting after its pod restarts, so the station
// is in Error. Its danger still parks the mount and the dome.
func TestAWeatherStationInErrorStillReportsDanger(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := inErrorAndConnected(t)
		w.weather("Alert")
		w.wantParked(site, dome, domePark)
		if got, want := w.stateOf(observatory.WeatherStationKind, "lab", observatory.ConditionSafe), "False Danger: WeatherStation lab reports Danger"; got != want {
			t.Errorf("Safe = %q, want %q", got, want)
		}
	})
}

// A new operator reads the station before it writes the station's
// status, although the stored phase is Error. So Safe keeps its
// transition time, and the mount's trigger does not run again.
func TestANewOperatorKeepsTheSafeOfAStationInError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := inErrorAndConnected(t)
		w.weather("Alert")
		w.settle()
		before := w.condition(observatory.WeatherStationKind, "lab", observatory.ConditionSafe)
		w.halt()
		time.Sleep(time.Minute)
		w.indi.delayDefinitions(site)
		w.start()
		time.Sleep(10 * time.Second)
		w.indi.sendDelayedDefinitions(site)
		time.Sleep(time.Minute)
		w.settle()
		if after := w.condition(observatory.WeatherStationKind, "lab", observatory.ConditionSafe); after != before {
			t.Errorf("Safe = %s, want %s", after, before)
		}
	})
}

// A driver whose pod is not ready may be gone, whatever the INDI server
// still shows. The mount's last park state stays, because the dome's lock
// needs it.
func TestADeviceWhosePodIsNotReadyIsNotConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		connects, unparks := w.indi.count("east-telescope", scope+".CONNECTION"), w.indi.count("east-telescope", scope+"."+mountPark)
		w.indi.loseNode("east-mount")
		w.settle()
		mount, _ := decode[deviceObject](t, w.api, kindCollection(observatory.MountKind), "east")
		if got, want := w.stateOf(observatory.MountKind, "east", observatory.ConditionReady), "False Starting: Waiting for pod east-mount to be ready"; got != want {
			t.Errorf("Ready = %q, want %q", got, want)
		}
		if got := w.stateOf(observatory.MountKind, "east", observatory.ConditionParked); got != "" {
			t.Errorf("Parked = %q, want no condition", got)
		}
		if mount.Status.Phase != observatory.DeviceStarting || mount.Status.LastPark != observatory.StateUnparked {
			t.Errorf("phase = %s and lastPark = %s, want Starting and Unparked", mount.Status.Phase, mount.Status.LastPark)
		}
		telescope, _ := decode[observatory.Telescope](t, w.api, kindCollection(observatory.TelescopeKind), "east")
		if text := mustJSON(telescope.Status.Devices); !strings.Contains(text, `"kind":"Mount","name":"east","phase":"Starting"`) {
			t.Errorf("the Telescope's devices = %s, want Mount east Starting", text)
		}

		w.api.setPodReady("east-mount")
		w.settle()
		if got, want := w.stateOf(observatory.MountKind, "east", observatory.ConditionReady), "True Connected: Connected on east-telescope"; got != want {
			t.Errorf("after the pod is ready, Ready = %q, want %q", got, want)
		}
		if c, u := w.indi.count("east-telescope", scope+".CONNECTION"), w.indi.count("east-telescope", scope+"."+mountPark); c != connects || u != unparks {
			t.Errorf("the operator sent %d connects and %d parks to a driver that kept running, want none", c-connects, u-unparks)
		}
	})
}

// The Observatory names the device that it lacks.
func TestAnObservatoryIsNotReadyWithoutItsDomesPod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.loseNode("lab-dome")
		w.settle()
		site, _ := decode[observatory.Observatory](t, w.api, kindCollection(observatory.ObservatoryKind), "lab")
		if got, want := conditionOf(site.Status.Conditions, observatory.ConditionReady).Message, "Waiting for Dome lab (Starting)"; got != want {
			t.Errorf("Ready message = %q, want %q", got, want)
		}
	})
}
