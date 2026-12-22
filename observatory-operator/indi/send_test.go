package indi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

// settle waits for the reply to one sent change, within testTimeout.
func settle(t *testing.T, c *Client, sent Sent) (Property, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	return c.Settle(ctx, sent)
}

// connectedDevice replays a simulator's baseline, connects its device,
// and waits until the client has applied every definition that the
// device sent on connect.
func connectedDevice(t *testing.T, simulator string) (*Client, *replayServer) {
	t.Helper()
	c, server := connectedBaseline(t, simulator)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	events := c.Subscribe(ctx)
	if err := connectDevice(t, c, server.device); err != nil {
		t.Fatalf("connecting the device: %v", err)
	}
	awaitDefinitions(t, events, len(definedNames(transcript(t, simulator, "connect"))))
	// The updates that follow the last definition may still be in
	// transit. A test reads the reply to its change from the updates
	// after the send, so each of these must arrive before the send.
	synctest.Wait()
	return c, server
}

// values lists each member of a request as name=value.
func values(r request) []string {
	var out []string
	for _, m := range r.Members {
		out = append(out, m.Name+"="+strings.TrimSpace(m.Value))
	}
	return out
}

func TestSettleWaitsUntilBusyEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "dome")
		sent, err := c.SetNumbers(server.device, "ABS_DOME_POSITION", map[string]float64{"DOME_ABSOLUTE_POSITION": 30})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		p, err := settle(t, c, sent)
		if err != nil {
			t.Fatalf("waiting for the device to settle: %v", err)
		}
		position, _ := p.Member("DOME_ABSOLUTE_POSITION")
		if p.State != Ok || position.Number != 30 {
			t.Errorf("ABS_DOME_POSITION settled at %s %v, want Ok at 30", p.State, position.Number)
		}
	})
}

// The dome simulator sends its position with the state Ok on each
// poll. A poll can arrive after the change was sent and before the
// dome starts to turn. That update does not have the position sent, so
// Settle does not treat it as the reply.
func TestSettleWaitsPastAReportOfTheOldValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "dome")
		server.mute()
		sent, err := c.SetNumbers(server.device, "ABS_DOME_POSITION", map[string]float64{"DOME_ABSOLUTE_POSITION": 30})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		result := make(chan error, 1)
		go func() {
			_, err := settle(t, c, sent)
			result <- err
		}()
		server.await("ABS_DOME_POSITION")
		position := func(state, degrees string) string {
			return `<setNumberVector device="Dome Simulator" name="ABS_DOME_POSITION" state="` + state +
				`"><oneNumber name="DOME_ABSOLUTE_POSITION">` + degrees + `</oneNumber></setNumberVector>`
		}
		server.send(position("Ok", "0"))
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("Settle ended on the report of the old position: %v", err)
		default:
		}
		server.send(position("Ok", "30"))
		if err := <-result; err != nil {
			t.Errorf("Settle = %v, want the report of the new position", err)
		}
	})
}

func TestSettleAfterAnImmediateOk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "focus")
		sent, err := c.SetNumbers(server.device, "ABS_FOCUS_POSITION", map[string]float64{"FOCUS_ABSOLUTE_POSITION": 52000})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		p, err := settle(t, c, sent)
		if err != nil {
			t.Fatalf("waiting for the device to settle: %v", err)
		}
		position, _ := p.Member("FOCUS_ABSOLUTE_POSITION")
		if p.State != Ok || position.Number != 52000 {
			t.Errorf("ABS_FOCUS_POSITION settled at %s %v, want Ok at 52000", p.State, position.Number)
		}
	})
}

func TestSettleReportsAnAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "focus")
		sent, err := c.SetNumbers(server.device, "ABS_FOCUS_POSITION", map[string]float64{"FOCUS_ABSOLUTE_POSITION": 200000})
		if err != nil {
			t.Fatal(err)
		}
		_, err = settle(t, c, sent)
		var alert *AlertError
		if !errors.As(err, &alert) || alert.Property.State != Alert || err.Error() != "indi: Focuser Simulator.ABS_FOCUS_POSITION is Alert" {
			t.Errorf("Settle = %v, want an AlertError for ABS_FOCUS_POSITION", err)
		}
	})
}

// INDI's telescope base replies to TRACK_ON with TELESCOPE_TRACK_STATE
// Busy, and keeps it Busy while the mount tracks. Accepted ends on that
// reply. It ignores an update that arrived before the send or does not
// have the values sent.
func TestAcceptedEndsOnABusyReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "telescope")
		server.mute()
		sent, err := c.SetSwitches(server.device, "TELESCOPE_TRACK_STATE", map[string]bool{"TRACK_ON": true})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		result := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
			defer cancel()
			_, err := c.Accepted(ctx, sent)
			result <- err
		}()
		server.await("TELESCOPE_TRACK_STATE")
		tracking := func(state, on, off string) string {
			return `<setSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="` + state +
				`"><oneSwitch name="TRACK_ON">` + on + `</oneSwitch><oneSwitch name="TRACK_OFF">` + off +
				`</oneSwitch></setSwitchVector>`
		}
		server.send(tracking("Idle", "Off", "On"))
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("Accepted ended on a report of tracking off: %v", err)
		default:
		}
		server.send(tracking("Busy", "On", "Off"))
		if err := <-result; err != nil {
			t.Errorf("Accepted = %v, want the Busy answer with TRACK_ON On", err)
		}
	})
}

func TestAcceptedReportsAnAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "telescope")
		server.mute()
		sent, err := c.SetSwitches(server.device, "TELESCOPE_TRACK_STATE", map[string]bool{"TRACK_ON": true})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		server.await("TELESCOPE_TRACK_STATE")
		server.send(`<setSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="Alert"/>`)
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		var alert *AlertError
		if _, err := c.Accepted(ctx, sent); !errors.As(err, &alert) {
			t.Errorf("Accepted = %v, want an AlertError", err)
		}
	})
}

func TestSettleFailsWhenTheConnectionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "focus")
		// The transcript has no reply to this position, so the property
		// keeps its old value until the connection ends.
		sent, err := c.SetNumbers(server.device, "ABS_FOCUS_POSITION", map[string]float64{"FOCUS_ABSOLUTE_POSITION": 1000})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		server.drop()
		if _, err := settle(t, c, sent); !errors.Is(err, ErrDisconnected) {
			t.Errorf("Settle = %v, want ErrDisconnected", err)
		}
	})
}

func TestSettleFailsWhenThePropertyIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "focus")
		sent, err := c.SetNumbers(server.device, "ABS_FOCUS_POSITION", map[string]float64{"FOCUS_ABSOLUTE_POSITION": 1000})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		// indiserver sends this for every device of a driver that exits.
		server.send(`<delProperty device="Focuser Simulator"/>`)
		if _, err := settle(t, c, sent); !errors.Is(err, ErrDeleted) {
			t.Errorf("Settle = %v, want ErrDeleted", err)
		}
	})
}

func TestSetNumbersSendsEveryMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedBaseline(t, "telescope")
		if _, err := c.SetNumbers(server.device, "ALIGNMENT_POINT_MANDATORY_NUMBERS", map[string]float64{
			"ALIGNMENT_POINT_ENTRY_RA":  5.588,
			"ALIGNMENT_POINT_ENTRY_DEC": -5.39,
		}); err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		got := values(server.await("ALIGNMENT_POINT_MANDATORY_NUMBERS"))
		want := []string{
			"ALIGNMENT_POINT_ENTRY_OBSERVATION_JULIAN_DATE=0",
			"ALIGNMENT_POINT_ENTRY_RA=5.588",
			"ALIGNMENT_POINT_ENTRY_DEC=-5.39",
			"ALIGNMENT_POINT_ENTRY_VECTOR_X=0",
			"ALIGNMENT_POINT_ENTRY_VECTOR_Y=0",
			"ALIGNMENT_POINT_ENTRY_VECTOR_Z=0",
		}
		if !slices.Equal(got, want) {
			t.Errorf("the request sets %v, want %v", got, want)
		}
	})
}

func TestSetTextsSendsEveryMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedBaseline(t, "ccd")
		p, _ := c.Property(server.device, "ACTIVE_DEVICES")
		if _, err := c.SetTexts(server.device, "ACTIVE_DEVICES", map[string]string{"ACTIVE_TELESCOPE": "Mount <east> & \"west\""}); err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		var want []string
		for _, m := range p.Members {
			value := m.Text
			if m.Name == "ACTIVE_TELESCOPE" {
				value = "Mount <east> & \"west\""
			}
			want = append(want, m.Name+"="+value)
		}
		if got := values(server.await("ACTIVE_DEVICES")); !slices.Equal(got, want) {
			t.Errorf("the request sets %v, want %v", got, want)
		}
	})
}

// libindi trims the text that it reads, so the driver stores and
// returns the trimmed text, and that reply must end the wait.
func TestSettleAcceptsATextWithSpacesAtItsEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "ccd")
		server.mute()
		sent, err := c.SetTexts(server.device, "ACTIVE_DEVICES", map[string]string{"ACTIVE_TELESCOPE": " East Mount "})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		server.await("ACTIVE_DEVICES")
		server.send(`<setTextVector device="CCD Simulator" name="ACTIVE_DEVICES" state="Ok"><oneText name="ACTIVE_TELESCOPE">East Mount</oneText></setTextVector>`)
		if _, err := settle(t, c, sent); err != nil {
			t.Errorf("Settle = %v, want no error for the trimmed text", err)
		}
	})
}

func TestSetSwitchesFollowsTheRule(t *testing.T) {
	cases := []struct {
		name, simulator, property string
		change                    map[string]bool
		want                      []string
	}{
		{"OneOfMany turns the others off", "focus", "CONNECTION", map[string]bool{"CONNECT": true}, []string{"CONNECT=On", "DISCONNECT=Off"}},
		{"AtMostOne turns the others off", "dome", "DOME_MOTION", map[string]bool{"DOME_CCW": true}, []string{"DOME_CW=Off", "DOME_CCW=On"}},
		{"AtMostOne allows none", "dome", "DOME_MOTION", map[string]bool{"DOME_CW": false}, []string{"DOME_CW=Off", "DOME_CCW=Off"}},
		{"AnyOfMany keeps the others", "dome", "DOME_SHUTTER_PARK_POLICY", map[string]bool{"SHUTTER_OPEN_ON_UNPARK": false}, []string{"SHUTTER_CLOSE_ON_PARK=On", "SHUTTER_OPEN_ON_UNPARK=Off"}},
		{"AnyOfMany allows all", "dome", "DOME_SHUTTER_PARK_POLICY", map[string]bool{"SHUTTER_CLOSE_ON_PARK": true, "SHUTTER_OPEN_ON_UNPARK": true}, []string{"SHUTTER_CLOSE_ON_PARK=On", "SHUTTER_OPEN_ON_UNPARK=On"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, server := connectedDevice(t, tc.simulator)
				if _, err := c.SetSwitches(server.device, tc.property, tc.change); err != nil {
					t.Fatalf("sending the change: %v", err)
				}
				if got := values(server.await(tc.property)); !slices.Equal(got, tc.want) {
					t.Errorf("the request sets %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestSetRefusesWhatTheDefinitionForbids(t *testing.T) {
	cases := []struct {
		name string
		send func(c *Client, device string) (Sent, error)
		want error
	}{
		{"two on in OneOfMany", func(c *Client, device string) (Sent, error) {
			return c.SetSwitches(device, "CONNECTION", map[string]bool{"CONNECT": true, "DISCONNECT": true})
		}, ErrInvalid},
		{"none on in OneOfMany", func(c *Client, device string) (Sent, error) {
			return c.SetSwitches(device, "CONNECTION", map[string]bool{"DISCONNECT": false})
		}, ErrInvalid},
		{"a read-only property", func(c *Client, device string) (Sent, error) {
			return c.SetTexts(device, "DRIVER_INFO", map[string]string{"DRIVER_NAME": "x"})
		}, ErrInvalid},
		{"the wrong type", func(c *Client, device string) (Sent, error) {
			return c.SetNumbers(device, "CONNECTION", map[string]float64{"CONNECT": 1})
		}, ErrInvalid},
		{"a member the property lacks", func(c *Client, device string) (Sent, error) {
			return c.SetNumbers(device, "POLLING_PERIOD", map[string]float64{"PERIOD_S": 1})
		}, ErrInvalid},
		{"a property the device lacks", func(c *Client, device string) (Sent, error) {
			return c.SetNumbers(device, "NO_SUCH_PROPERTY", map[string]float64{"X": 1})
		}, ErrNotDefined},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, server := connectedBaseline(t, "telescope")
				if _, err := tc.send(c, server.device); !errors.Is(err, tc.want) {
					t.Errorf("the change returns %v, want an error that is %v", err, tc.want)
				}
			})
		})
	}
}

func TestSetRefusesWithNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewClient("127.0.0.1:1")
		if _, err := c.SetNumbers("Focuser Simulator", "ABS_FOCUS_POSITION", map[string]float64{"FOCUS_ABSOLUTE_POSITION": 1}); !errors.Is(err, ErrNotConnected) {
			t.Errorf("SetNumbers = %v, want ErrNotConnected", err)
		}
	})
}

// CONFIG_PROCESS turns CONFIG_SAVE Off again when the save ends, so
// its reply never has the values sent. Answered returns on that reply,
// and Settle keeps waiting.
func TestAnsweredAcceptsAnActionThatTurnsItsSwitchOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, server := connectedDevice(t, "telescope")
		server.mute()
		sent, err := c.SetSwitches(server.device, "CONFIG_PROCESS", map[string]bool{"CONFIG_SAVE": true})
		if err != nil {
			t.Fatalf("sending the change: %v", err)
		}
		settled := make(chan error, 1)
		go func() {
			_, err := settle(t, c, sent)
			settled <- err
		}()
		server.await("CONFIG_PROCESS")
		server.send(`<setSwitchVector device="Telescope Simulator" name="CONFIG_PROCESS" state="Ok">` +
			`<oneSwitch name="CONFIG_LOAD">Off</oneSwitch><oneSwitch name="CONFIG_SAVE">Off</oneSwitch>` +
			`<oneSwitch name="CONFIG_DEFAULT">Off</oneSwitch><oneSwitch name="CONFIG_PURGE">Off</oneSwitch></setSwitchVector>`)
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		p, err := c.Answered(ctx, sent)
		if err != nil || p.State != Ok {
			t.Fatalf("Answered returns %s, %v, want Ok and no error", p.State, err)
		}
		if err := <-settled; err == nil {
			t.Error("Settle returned no error for an answer without CONFIG_SAVE On, want an error")
		}
	})
}

// Worked tells a refusal from a move that stopped halfway. Both end in
// Alert, and only the move was Busy before.
func TestWorkedTellsARefusalFromAMoveThatStopped(t *testing.T) {
	for _, test := range []struct {
		name          string
		states        []string
		worked, known bool
	}{
		{"no reply", nil, false, false},
		{"a refusal", []string{"Alert"}, false, true},
		{"a move that stopped", []string{"Busy", "Alert"}, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, server := connectedDevice(t, "telescope")
				server.mute()
				sent, err := c.SetSwitches(server.device, "TELESCOPE_TRACK_STATE", map[string]bool{"TRACK_ON": true})
				if err != nil {
					t.Fatalf("sending the change: %v", err)
				}
				for _, state := range test.states {
					server.send(`<setSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="` + state + `"/>`)
				}
				synctest.Wait()
				if worked, known := c.Worked(sent); worked != test.worked || known != test.known {
					t.Errorf("Worked = %t, %t, want %t, %t", worked, known, test.worked, test.known)
				}
			})
		})
	}
}

// A driver that has begun to work has replied, long before it is done.
func TestRepliedEndsOnTheFirstUpdate(t *testing.T) {
	for _, state := range []string{"Busy", "Ok", "Alert"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, server := connectedDevice(t, "telescope")
				server.mute()
				sent, err := c.SetSwitches(server.device, "TELESCOPE_TRACK_STATE", map[string]bool{"TRACK_ON": true})
				if err != nil {
					t.Fatalf("sending the change: %v", err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
				defer cancel()
				if err := c.Replied(ctx, sent); !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("Replied with no reply = %v, want the end of the context", err)
				}
				server.send(`<setSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="` + state + `"/>`)
				ctx, cancel = context.WithTimeout(context.Background(), testTimeout)
				defer cancel()
				if err := c.Replied(ctx, sent); err != nil {
					t.Errorf("Replied after %s = %v, want no error", state, err)
				}
			})
		})
	}
}

// CompletedAt changes when a move ends well, whoever sent it, and not
// when it starts, fails, or is only reported again.
func TestCompletedAt(t *testing.T) {
	update := func(state, on, off string) string {
		return `<setSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="` + state +
			`"><oneSwitch name="TRACK_ON">` + on + `</oneSwitch><oneSwitch name="TRACK_OFF">` + off + `</oneSwitch></setSwitchVector>`
	}
	define := func(state, on, off string) string {
		return `<defSwitchVector device="Telescope Simulator" name="TELESCOPE_TRACK_STATE" state="` + state +
			`" perm="rw" rule="AtMostOne"><defSwitch name="TRACK_ON">` + on + `</defSwitch><defSwitch name="TRACK_OFF">` + off + `</defSwitch></defSwitchVector>`
	}
	for _, test := range []struct {
		name      string
		updates   []string
		completed bool
	}{
		{"a move that is still running", []string{update("Busy", "On", "Off")}, false},
		{"a move that ended well", []string{update("Busy", "On", "Off"), update("Ok", "On", "Off")}, true},
		{"a move with no Busy", []string{update("Ok", "On", "Off")}, true},
		{"a driver that starts and reports its state", []string{update("Idle", "Off", "Off"), update("Ok", "On", "Off")}, false},
		{"a stopped move that a person finished by hand", []string{update("Alert", "Off", "Off"), update("Ok", "On", "Off")}, true},
		{"an error that the driver took back", []string{update("Alert", "Off", "On"), update("Ok", "Off", "On")}, false},
		{"a move that stopped", []string{update("Busy", "On", "Off"), update("Alert", "Off", "Off")}, false},
		{"a mount that connects again after an abort", []string{define("Alert", "Off", "Off"), update("Ok", "Off", "On")}, false},
		{"a dome that connects again after a failed park", []string{define("Alert", "On", "Off"), update("Ok", "Off", "On")}, false},
		{"a mount that connects again after it lost its connection in a park", []string{define("Busy", "On", "Off"), update("Ok", "Off", "On")}, false},
		{"a move that ends after a second definition", []string{define("Busy", "On", "Off"), update("Ok", "On", "Off")}, true},
		{"a move that begins after a second definition", []string{define("Alert", "Off", "Off"), update("Busy", "On", "Off"), update("Ok", "On", "Off")}, true},
		{"a move with no Busy, after a driver has connected again", []string{define("Alert", "Off", "Off"), update("Ok", "Off", "On"), update("Ok", "On", "Off")}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, server := connectedDevice(t, "telescope")
				server.send(update("Idle", "Off", "On"))
				synctest.Wait()
				before := c.Sequence()
				for _, u := range test.updates {
					server.send(u)
				}
				synctest.Wait()
				if got := c.CompletedAt(server.device, "TELESCOPE_TRACK_STATE") > before; got != test.completed {
					t.Errorf("completed after the updates = %t, want %t", got, test.completed)
				}
			})
		})
	}
}
