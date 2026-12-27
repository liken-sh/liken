package main

// These tests run joinWireless against a fake wpa_supplicant on a real
// control socket, with the process start scripted.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/machine/supplicanttest"
)

// wirelessJoined is the event wpa_supplicant sends when it has joined
// the network.
const wirelessJoined = "CTRL-EVENT-CONNECTED - Connection to 04:4a:2c:11:22:33 completed [id=0]"

// wirelessStopsSupplicantsAtEnd stops the supervised supplicants when
// the test ends, and then resets the state that stopSupplicants
// leaves, so the next test can start supplicants.
func wirelessStopsSupplicantsAtEnd(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		stopSupplicants()
		supplicantsMu.Lock()
		supplicantsStopping = false
		supplicants = nil
		supplicantsMu.Unlock()
	})
}

// A radio with a passphrase gets a configuration that only root can
// read, a supplicant that the shutdown stops, and the Connected state.
func TestJoinWirelessJoinsThroughASupervisedSupplicant(t *testing.T) {
	stateRoot := passphraseFiles(t)
	writePassphrase(t, imagePassphraseDir, "homenet", "correcthorse\n")
	run := useWirelessRunDir(t)
	starts := scriptStarts(t, 0)
	wirelessStopsSupplicantsAtEnd(t)
	supplicanttest.Start(t, run, "wlan0").Follow("ATTACH", wirelessJoined)

	r := joinWireless(declaredRadio("wlan0", "homenet"), "", stateRoot)
	t.Cleanup(r.control.close)

	if r.state != machine.WirelessConnected {
		t.Errorf("the state is %q with message %q, want %q", r.state, r.message, machine.WirelessConnected)
	}
	if got := starts.count(); got != 1 {
		t.Errorf("%d supplicants started, want 1", got)
	}
	if got := len(trackedSupplicants()); got != 1 {
		t.Errorf("the shutdown would stop %d supplicants, want 1", got)
	}
	config := filepath.Join(run, "wlan0", "wpa_supplicant.conf")
	info, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || !strings.Contains(readFile(t, config), "sae_password=") {
		t.Errorf("the config has mode %v and reads:\n%s\nwant mode 0600 and a sae_password line", info.Mode().Perm(), readFile(t, config))
	}
}

// powerSaveCases are the two settings of the manifest, and the command
// that each one sends to the supplicant.
var powerSaveCases = []struct {
	name      string
	powerSave bool
	command   string
}{
	{"off when the manifest says nothing", false, "SET ps 0"},
	{"on when the manifest asks for it", true, "SET ps 1"},
}

// The fake reports the join only after the power save command, so a
// radio that waited for the join first would never get it.
func TestJoinWirelessSetsPowerSaveBeforeItWaitsForTheJoin(t *testing.T) {
	for _, tc := range powerSaveCases {
		t.Run(tc.name, func(t *testing.T) {
			stateRoot := passphraseFiles(t)
			writePassphrase(t, imagePassphraseDir, "homenet", "correcthorse\n")
			scriptStarts(t, 0)
			wirelessStopsSupplicantsAtEnd(t)
			s := supplicanttest.Start(t, useWirelessRunDir(t), "wlan0")
			s.Answer(tc.command, "OK\n")
			s.Follow(tc.command, wirelessJoined)
			ifc := declaredRadio("wlan0", "homenet")
			ifc.Wireless.PowerSave = tc.powerSave

			r := joinWireless(ifc, "", stateRoot)
			t.Cleanup(r.control.close)

			if r.state != machine.WirelessConnected {
				t.Errorf("the state is %q with message %q, want %q", r.state, r.message, machine.WirelessConnected)
			}
			if got := s.Asked(); !slices.Equal(got, []string{tc.command}) {
				t.Errorf("the supplicant received %q, want only %q", got, tc.command)
			}
		})
	}
}

// reattachingLoop returns a supervision loop for wlan0 whose control
// client is not attached to socket yet.
func reattachingLoop(t *testing.T, socket string, powerSave bool) *supplicantProcess {
	t.Helper()
	control := &wpaControl{
		socket: socket, local: filepath.Join(filepath.Dir(filepath.Dir(socket)), "client"),
		out: make(chan wpaEvent, 8), timeout: wpaSocketTimeout,
	}
	t.Cleanup(control.close)
	return &supplicantProcess{
		ifname: "wlan0", control: control, powerSave: powerSave,
		backoff: time.Millisecond, maxBackoff: 4 * time.Millisecond,
	}
}

// Nothing but this command sets power save, so a restarted supplicant
// gets it again.
func TestAReattachSetsPowerSaveAgain(t *testing.T) {
	for _, tc := range powerSaveCases {
		t.Run(tc.name, func(t *testing.T) {
			run := useWirelessRunDir(t)
			s := supplicanttest.Start(t, run, "wlan0")
			s.Answer(tc.command, "OK\n")
			p := reattachingLoop(t, s.Socket, tc.powerSave)

			p.reattach(t.Context())

			if got := s.Asked(); !s.Attached() || !slices.Equal(got, []string{tc.command}) {
				t.Errorf("attached is %v and the supplicant received %q, want an attached client and only %q",
					s.Attached(), got, tc.command)
			}
		})
	}
}

// A radio with no power save refuses the command. Only a person who
// asked for power save needs to know, and the join goes on either way.
func TestARefusedPowerSaveIsPrintedOnlyWhenTheManifestAskedForIt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		powerSave bool
		want      string
	}{
		{"not asked for", false, ""},
		{"asked for", true, "liken: wireless: wlan0: turning power save on: the supplicant at SOCKET replied to SET ps 1 with FAIL\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := supplicanttest.Start(t, useWirelessRunDir(t), "wlan0")
			s.Answer("SET ps 0", "FAIL\n")
			s.Answer("SET ps 1", "FAIL\n")
			printed := fakeLogStream(t)

			reattachingLoop(t, s.Socket, tc.powerSave).applyPowerSave()

			if got, want := printed(), strings.ReplaceAll(tc.want, "SOCKET", s.Socket); got != want {
				t.Errorf("printed %q, want %q", got, want)
			}
		})
	}
}

func TestAPowerSaveCommandThatGetsNoReplyIsAlwaysPrinted(t *testing.T) {
	for _, tc := range powerSaveCases {
		t.Run(tc.name, func(t *testing.T) {
			printed := fakeLogStream(t)

			reattachingLoop(t, filepath.Join(t.TempDir(), "wlan0", "ctrl", "wlan0"), tc.powerSave).applyPowerSave()

			if got := printed(); !strings.Contains(got, "wlan0: turning power save o") || !strings.Contains(got, "dialing") {
				t.Errorf("printed %q, want a line that says the command did not reach the supplicant", got)
			}
		})
	}
}

// The fake refuses both commands, because it has no answer for them.
func TestJoinWirelessGoesOnWhenTheRadioRefusesPowerSave(t *testing.T) {
	for _, tc := range powerSaveCases {
		t.Run(tc.name, func(t *testing.T) {
			stateRoot := passphraseFiles(t)
			writePassphrase(t, imagePassphraseDir, "homenet", "correcthorse\n")
			scriptStarts(t, 0)
			wirelessStopsSupplicantsAtEnd(t)
			s := supplicanttest.Start(t, useWirelessRunDir(t), "wlan0")
			s.Follow(tc.command, wirelessJoined)
			ifc := declaredRadio("wlan0", "homenet")
			ifc.Wireless.PowerSave = tc.powerSave

			r := joinWireless(ifc, "", stateRoot)
			t.Cleanup(r.control.close)

			if r.state != machine.WirelessConnected || r.message != "" {
				t.Errorf("the state is %q with message %q, want %q and no message", r.state, r.message, machine.WirelessConnected)
			}
		})
	}
}

// A network can have one access point that refuses the passphrase with
// SAE and another that accepts it. The boot that waits for the radio
// ends its wait at the join.
func TestAJoinAfterAnSAERefusalEndsTheWaitOfTheBoot(t *testing.T) {
	heldConsole(t)
	stateRoot := passphraseFiles(t)
	writePassphrase(t, imagePassphraseDir, "homenet", "correcthorse\n")
	scriptStarts(t, 0)
	wirelessStopsSupplicantsAtEnd(t)
	s := supplicanttest.Start(t, useWirelessRunDir(t), "wlan0")
	s.Follow("SET ps 0", saeWrongKey)

	r := joinWireless(declaredRadio("wlan0", "homenet"), "", stateRoot)
	t.Cleanup(r.control.close)
	conns := []*connection{{ifname: "wlan0", radio: r}}
	waiting, reason := radioToWaitFor(conns, labEndpoint, routesNowhere())
	if r.state != machine.WirelessWrongKey || waiting != r {
		t.Fatalf("the state is %q and the boot waits for %v, want WrongKey and a wait for this radio", r.state, waiting)
	}

	s.Push(t, wirelessJoined)
	waitForRadio(r, reason)
	if r.state != machine.WirelessConnected || r.message != "" {
		t.Errorf("the state is %q with message %q, want Connected and no message", r.state, r.message)
	}
}

// A radio with no passphrase cannot join, so it gets WrongKey, a state
// that can make the boot wait, and no supplicant starts.
func TestJoinWirelessWithNoPassphraseIsAWrongKeyAndStartsNothing(t *testing.T) {
	stateRoot := passphraseFiles(t)
	useWirelessRunDir(t)
	starts := scriptStarts(t, 0)

	r := joinWireless(declaredRadio("wlan0", "homenet"), "", stateRoot)

	if r.state != machine.WirelessWrongKey || !r.deterministic() {
		t.Errorf("the state is %q, want %q and a deterministic failure", r.state, machine.WirelessWrongKey)
	}
	if !strings.Contains(r.message, `no passphrase for "homenet"`) {
		t.Errorf("the message is %q, want it to contain no passphrase for \"homenet\"", r.message)
	}
	if got := starts.count(); got != 0 {
		t.Errorf("%d supplicants started for a radio that cannot join, want none", got)
	}
}

// A failure to start the supplicant says nothing about the passphrase,
// so the radio gets NoCarrier, which never makes the boot wait.
func TestJoinWirelessThatCannotStartTheSupplicantIsNoCarrier(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(t *testing.T, run string)
		failures int
		want     string
	}{
		{
			name: "the run directory is a file",
			prepare: func(t *testing.T, run string) {
				file := filepath.Join(run, "file")
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				wirelessRunDir = file
			},
			want: "preparing",
		},
		{
			name: "the configuration path is a directory",
			prepare: func(t *testing.T, run string) {
				if err := os.MkdirAll(filepath.Join(run, "wlan0", "wpa_supplicant.conf"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			want: "writing",
		},
		{
			name:     "the supplicant does not start",
			prepare:  func(*testing.T, string) {},
			failures: 1,
			want:     "starting the supplicant on wlan0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateRoot := passphraseFiles(t)
			writePassphrase(t, imagePassphraseDir, "homenet", "correcthorse\n")
			run := useWirelessRunDir(t)
			starts := scriptStarts(t, tc.failures)
			tc.prepare(t, run)

			r := joinWireless(declaredRadio("wlan0", "homenet"), "", stateRoot)

			if r.state != machine.WirelessNoCarrier || r.deterministic() {
				t.Errorf("the state is %q, want %q and a retryable failure", r.state, machine.WirelessNoCarrier)
			}
			if !strings.Contains(r.message, tc.want) {
				t.Errorf("the message is %q, want it to contain %q", r.message, tc.want)
			}
			if got := starts.count(); got != tc.failures {
				t.Errorf("%d starts, want %d", got, tc.failures)
			}
			if got := len(trackedSupplicants()); got != 0 {
				t.Errorf("%d supplicants that never ran are tracked for the shutdown, want none", got)
			}
		})
	}
}
