package phd2

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/observatory-operator/phd2/phd2test"
	"time"
)

// running starts a client of the fake and runs it until the test ends.
func running(t *testing.T, f Dialer) *Client {
	c := NewClient("east-guider.observatory.svc:4400", WithDialer(f))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Run(t.Context())
	}()
	t.Cleanup(func() { <-done })
	return c
}

// settled waits until every goroutine in the bubble is blocked, and
// returns the client's state.
func settled(c *Client) State {
	synctest.Wait()
	return c.State()
}

func TestTheBaselineReadsTheStateAfterTheStreamOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) {
			f.AppState, f.Calibrated, f.Equipment, f.Scale = "Looping", true, true, phd2test.Pointer(2.48)
		})
		c := running(t, f)
		s := settled(c)
		if !s.Open || s.Version != "2.6.14" || s.AppState != "Looping" {
			t.Errorf("the state is %+v, want Open, version 2.6.14, and app state Looping", s)
		}
		if s.Calibrated == nil || !*s.Calibrated || s.Equipment == nil || !*s.Equipment {
			t.Errorf("calibrated is %v and equipment is %v, want both true", s.Calibrated, s.Equipment)
		}
		if s.PixelScale == nil || *s.PixelScale != 2.48 {
			t.Errorf("the pixel scale is %v, want 2.48", s.PixelScale)
		}
		if got, want := f.Received(), "get_app_state get_calibrated get_connected get_pixel_scale"; got != want {
			t.Errorf("requests = %q, want %q", got, want)
		}
	})
}

func TestAPixelScaleOfNullIsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := running(t, phd2test.New())
		if s := settled(c); s.PixelScale != nil {
			t.Errorf("pixel scale = %v, want unknown", *s.PixelScale)
		}
	})
}

func TestEventsMoveTheAppState(t *testing.T) {
	cases := []struct {
		what   string
		events []string
		want   string
	}{
		{"loop", []string{"LoopingExposures"}, "Looping"},
		{"select a star", []string{"StarSelected"}, "Selected"},
		{"loop with a star selected", []string{"StarSelected", "LoopingExposures"}, "Selected"},
		{"start calibrating", []string{"StartCalibration"}, "Calibrating"},
		{"calibrate", []string{"Calibrating"}, "Calibrating"},
		{"start guiding", []string{"StartGuiding"}, "Guiding"},
		{"guide", []string{"GuideStep"}, "Guiding"},
		{"lose the star while guiding", []string{"StartGuiding", "StarLost"}, "LostLock"},
		{"pause", []string{"Paused"}, "Paused"},
		{"connect", []string{"AppState"}, "Selected"},
	}
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := phd2test.New()
				c := running(t, f)
				settled(c)
				for _, e := range tc.events {
					f.Broadcast(phd2test.Event(e, map[string]any{"State": "Selected"}))
				}
				if s := settled(c); s.AppState != tc.want {
					t.Errorf("app state = %q, want %q", s.AppState, tc.want)
				}
			})
		})
	}
}

// PHD2 sends AppState only to a new connection, and no event says what
// state a stop leaves it in, because a guider that stops guiding can
// still be looping. So the client reads the app state again after each
// stop.
func TestAStopReadsTheAppStateAgain(t *testing.T) {
	for _, stop := range []string{"GuidingStopped", "LoopingExposuresStopped", "LockPositionLost", "StarLost"} {
		t.Run(stop, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := phd2test.New()
				c := running(t, f)
				settled(c)
				f.Broadcast(phd2test.Event("LoopingExposures", nil))
				settled(c)
				f.Set(func(f *phd2test.Server) { f.AppState = "Looping" })
				f.Clear()
				f.Broadcast(phd2test.Event(stop, nil))
				if s := settled(c); s.AppState != "Looping" {
					t.Errorf("app state = %q, want Looping", s.AppState)
				}
				if got := f.Received(); got != "get_app_state" {
					t.Errorf("the requests after the stop are %q, want get_app_state", got)
				}
			})
		})
	}
}

// Resumed does not say which state PHD2 resumes in, so the client reads
// it. A PHD2 that loops with a star selected stays Selected at its next
// frame.
func TestAResumeReadsTheAppStateAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		settled(c)
		f.Broadcast(phd2test.Event("Paused", nil))
		settled(c)
		f.Set(func(f *phd2test.Server) { f.AppState = "Selected" })
		f.Broadcast(phd2test.Event("Resumed", nil))
		if s := settled(c); s.AppState != "Selected" {
			t.Errorf("app state after Resumed = %q, want Selected", s.AppState)
		}
		f.Broadcast(phd2test.Event("LoopingExposures", nil))
		if s := settled(c); s.AppState != "Selected" {
			t.Errorf("app state after the next frame = %q, want Selected", s.AppState)
		}
	})
}

func TestCalibrationEventsMoveCalibrated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.Calibrated = true })
		c := running(t, f)
		settled(c)
		f.Broadcast(phd2test.Event("StartCalibration", map[string]any{"Mount": "INDI Mount [Telescope Simulator]"}))
		if s := settled(c); s.Calibrated == nil || *s.Calibrated {
			t.Errorf("during calibration calibrated is %v, want false", s.Calibrated)
		}
		f.Broadcast(phd2test.Event("CalibrationComplete", map[string]any{"Mount": "INDI Mount [Telescope Simulator]"}))
		if s := settled(c); s.Calibrated == nil || !*s.Calibrated {
			t.Errorf("after calibration calibrated is %v, want true", s.Calibrated)
		}
	})
}

func TestAFailedCalibrationIsAnAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		settled(c)
		f.Broadcast(phd2test.Event("CalibrationFailed", map[string]any{"Mount": "INDI Mount [Telescope Simulator]", "Reason": "star did not move enough"}))
		s := settled(c)
		if s.Alert == nil || s.Alert.Type != "error" || s.Alert.Message != "Calibration failed: star did not move enough" {
			t.Errorf("the alert is %+v, want an error of Calibration failed: star did not move enough", s.Alert)
		}
	})
}

func TestGuideStepsGiveTheRMSOfTheirDistances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		settled(c)
		f.Broadcast(phd2test.Event("StartGuiding", nil))
		f.Broadcast(phd2test.GuideStep(1, 3, 0))
		f.Broadcast(phd2test.GuideStep(2, -1, 4))
		s := settled(c)
		if s.RMS.Steps != 2 || s.RMS.RA != math.Sqrt(5) || s.RMS.Dec != math.Sqrt(8) || s.RMS.Total != math.Sqrt(13) {
			t.Errorf("the RMS is %+v, want 2 steps, RA sqrt(5), Dec sqrt(8), and total sqrt(13)", s.RMS)
		}
		if want := time.Unix(1790000000, 500_000_000).UTC(); !s.RMS.Since.Equal(want) {
			t.Errorf("the RMS starts at %v, want %v", s.RMS.Since, want)
		}
		if s.Step == nil || s.Step.Frame != 2 || s.Step.SNR != 41.25 || s.Step.HFD != 2.31 {
			t.Errorf("the last step is %+v, want frame 2, SNR 41.25, and HFD 2.31", s.Step)
		}
		if want := time.Unix(1790000000, 500_000_000).UTC(); !s.Step.Time.Equal(want) {
			t.Errorf("the last step is at %v, want %v", s.Step.Time, want)
		}
		f.Broadcast(phd2test.Event("StartGuiding", nil))
		if s := settled(c); s.RMS.Steps != 0 {
			t.Errorf("after StartGuiding the RMS is %+v, want no steps", s.RMS)
		}
	})
}

// stepAt builds a guide step that PHD2 sent at a second of its own.
func stepAt(frame int, ra, dec float64, second int64) map[string]any {
	step := phd2test.GuideStep(frame, ra, dec)
	step["Timestamp"] = float64(second)
	return step
}

func TestTheRMSCoversTheLastWindowOfSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		settled(c)
		f.Broadcast(stepAt(1, 100, 100, 1790000001))
		for frame := 2; frame <= RMSWindow+1; frame++ {
			f.Broadcast(stepAt(frame, 1, 1, 1790000000+int64(frame)))
		}
		s := settled(c)
		if s.RMS.Steps != RMSWindow || s.RMS.RA != 1 || s.RMS.Dec != 1 {
			t.Errorf("the RMS is %+v, want %d steps and RA and Dec of 1", s.RMS, RMSWindow)
		}
		if want := time.Unix(1790000002, 0).UTC(); !s.RMS.Since.Equal(want) {
			t.Errorf("the RMS starts at %v, want the second step's %v", s.RMS.Since, want)
		}
	})
}

func TestAnAlertIsKeptAndReadsTheEquipmentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.Equipment = true })
		c := running(t, f)
		settled(c)
		f.Set(func(f *phd2test.Server) { f.Equipment = false })
		f.Clear()
		f.Broadcast(phd2test.Event("Alert", map[string]any{"Msg": "INDI camera disconnected", "Type": "error"}))
		s := settled(c)
		if s.Alert == nil || s.Alert.Message != "INDI camera disconnected" || s.Alert.Type != "error" {
			t.Errorf("the alert is %+v, want an error of INDI camera disconnected", s.Alert)
		}
		if s.Equipment == nil || *s.Equipment {
			t.Errorf("equipment = %v, want false", s.Equipment)
		}
		if got := f.Received(); got != "get_calibrated get_connected get_pixel_scale" {
			t.Errorf("the requests after the alert are %q, want get_calibrated get_connected get_pixel_scale", got)
		}
	})
}

func TestSetConnectedConnectsTheEquipment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		if err := c.WaitFor(t.Context(), func(s State) bool { return s.Open }); err != nil {
			t.Fatalf("waiting for the connection to open: %v", err)
		}
		if err := c.SetConnected(t.Context(), true); err != nil {
			t.Fatalf("connecting the equipment: %v", err)
		}
		if s := settled(c); s.Equipment == nil || !*s.Equipment {
			t.Errorf("equipment is %v after SetConnected(true), want true", s.Equipment)
		}
	})
}

func TestARefusedConnectReturnsPHD2sMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.Refuse = "equipment failed to connect: camera" })
		c := running(t, f)
		settled(c)
		err := c.SetConnected(t.Context(), true)
		if err == nil || err.Error() != "phd2: set_connected: equipment failed to connect: camera" {
			t.Errorf("SetConnected returned %v, want PHD2's refusal message after set_connected", err)
		}
	})
}

func TestStopCaptureStopsPHD2(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.AppState = "Guiding" })
		c := running(t, f)
		settled(c)
		if err := c.StopCapture(t.Context()); err != nil {
			t.Fatalf("stopping capture: %v", err)
		}
		if s := settled(c); s.AppState != "Stopped" {
			t.Errorf("the app state is %q after StopCapture, want Stopped", s.AppState)
		}
	})
}

func TestACallWithNoConnectionFails(t *testing.T) {
	c := NewClient("east-guider.observatory.svc:4400")
	if err := c.StopCapture(t.Context()); !errors.Is(err, ErrNotConnected) {
		t.Errorf("StopCapture returned %v, want ErrNotConnected", err)
	}
}

func TestTheStateEmptiesWhenTheConnectionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.AppState, f.Equipment = "Guiding", true })
		c := NewClient("east-guider.observatory.svc:4400", WithDialer(f))
		ended := make(chan error, 1)
		go func() { ended <- c.Run(t.Context()) }()
		settled(c)
		f.Cut()
		if err := <-ended; !errors.Is(err, ErrDisconnected) {
			t.Errorf("Run returned %v, want ErrDisconnected", err)
		}
		if s := c.State(); s.Open || s.AppState != "" || s.Equipment != nil {
			t.Errorf("after the connection ended the state is %+v, want closed and empty", s)
		}
	})
}

func TestACallInFlightFailsWhenTheConnectionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		f.Set(func(f *phd2test.Server) { f.Hold = "stop_capture" })
		c := running(t, f)
		settled(c)
		failed := make(chan error, 1)
		go func() { failed <- c.StopCapture(t.Context()) }()
		synctest.Wait()
		f.Cut()
		if err := <-failed; !errors.Is(err, ErrDisconnected) {
			t.Errorf("StopCapture returned %v, want ErrDisconnected", err)
		}
	})
}

// piped starts a client and returns the server's end of its connection
// after the server has read the baseline requests, for a test that
// decides when PHD2 reads. The channel receives the error of Run.
func piped(t *testing.T) (*Client, net.Conn, *bufio.Reader, <-chan error) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { server.Close() })
	c := NewClient("east-guider.observatory.svc:4400", WithDialer(dialerFunc(func() net.Conn { return client })))
	ended := make(chan error, 1)
	go func() { ended <- c.Run(t.Context()) }()
	requests := bufio.NewReader(server)
	for range 4 {
		if _, err := requests.ReadString('\n'); err != nil {
			t.Fatalf("reading the client's baseline requests: %v", err)
		}
	}
	return c, server, requests, ended
}

// A write that times out can leave part of a request on the wire, and
// PHD2 would read the next request joined to it. Run returns the
// write's error, because the reader's own error says only that the
// connection is closed.
func TestAFailedWriteEndsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server, _, ended := piped(t)
		// PHD2 reads the start of the request and then nothing.
		go func() { _, _ = server.Read(make([]byte, 20)) }()
		if err := c.StopCapture(t.Context()); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("StopCapture = %v, want the write's timeout", err)
		}
		if s := settled(c); s.Open {
			t.Error("the connection is open after a write failed partway")
		}
		if err := <-ended; !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("Run returned %v, want the write's timeout", err)
		}
	})
}

// PHD2 has read a stop and not answered it when another request of the
// client times out. PHD2 can still be guiding, so the stop does not
// fail with ErrDisconnected, which would mean that PHD2 exited.
func TestARequestInFlightFailsWithTheErrorOfAnotherWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server, requests, _ := piped(t)
		stopped := make(chan error, 1)
		go func() { stopped <- c.StopCapture(t.Context()) }()
		if _, err := requests.ReadString('\n'); err != nil {
			t.Fatalf("reading stop_capture: %v", err)
		}
		// The event makes the client read the state again, and PHD2 does
		// not read that request.
		if _, err := io.WriteString(server, `{"Event":"ConfigurationChange"}`+"\r\n"); err != nil {
			t.Fatalf("sending the event: %v", err)
		}
		if err := <-stopped; !errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, ErrDisconnected) {
			t.Errorf("StopCapture = %v, want the write's timeout without ErrDisconnected", err)
		}
	})
}

func TestASecondRunIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		c := running(t, f)
		settled(c)
		if err := c.Run(t.Context()); !errors.Is(err, ErrRunning) {
			t.Errorf("the second Run returned %v, want ErrRunning", err)
		}
	})
}

func TestEachChangeCallsNotify(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := phd2test.New()
		notifications := make(chan struct{}, 100)
		c := NewClient("east-guider.observatory.svc:4400", WithDialer(f), WithNotify(func(State) { notifications <- struct{}{} }))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Run(ctx)
		}()
		settled(c)
		before := len(notifications)
		f.Broadcast(phd2test.GuideStep(1, 1, 1))
		settled(c)
		if len(notifications) != before+1 {
			t.Errorf("notify ran %d times for one step", len(notifications)-before)
		}
		cancel()
		<-done
	})
}
