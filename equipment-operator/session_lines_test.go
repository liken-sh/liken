package main

// The log lines that a session writes for the commands it sends a
// receiver. The harness is in session_test.go.

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/equipment-operator/denon"
)

func TestAPlayThatStartsIsALineForThePowerAndOneForTheInput(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSessionHarness(t)
		h.soundModes = map[string]string{"GAME": "STEREO"}

		h.begin(t, "GAME")

		mustDeepEqual(t, waitForLines(t, h.log, "a Play started", 2), []string{
			"Receiver theater: a Play started on Player theater; sent power On; the receiver reported power On after <time>",
			"Receiver theater: a Play started on Player theater; sent input GAME and sound mode STEREO; the receiver reported input GAME after <time>",
		})
	})
}

func TestAPlayDuringADisconnectNamesTheRefusedCommandAndDoesNotReplayIt(t *testing.T) {
	for _, c := range []struct {
		power, input, command string
	}{
		{"PWSTANDBY", "GAME", "PWON"},
		{"PWON", "GAME", "SIGAME"},
		{"PWON", "MPLAY", "MSSTEREO"},
	} {
		t.Run(c.command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSessionHarness(t)
				h.soundModes = map[string]string{c.input: "STEREO"}
				held := h.beginIdle(t, c.input)
				h.equipment.answer(c.power)
				awaitWake(t, held.firstReadDone, testTimeout)
				h.equipment.dropConnections()
				synctest.Wait()

				held.setFlags(true, false)
				synctest.Wait()

				mustMatch(t, len(linesWith(h.log, "the command was not applied")), 1)
				mustMatch(t, len(linesWith(h.log, c.command)), 1)
				seen := h.equipment.waitForCommands(t, denon.Queries[len(denon.Queries)-1])
				mustDeepEqual(t, seen, denon.Queries)
				synctest.Wait()
				mustDeepEqual(t, setCommands(h.equipment), []string(nil))
			})
		})
	}
}

func TestAToggleOnAReceiverThatIsOnIsOneLine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSessionHarness(t)
		h.powerOn(t)
		held := h.beginIdle(t, "GAME")

		powerAsk(held, "toggle")

		mustDeepEqual(t, waitForLines(t, h.log, "toggle", 1), []string{
			"Receiver theater: status.session.powerAsk requests toggle, and the receiver reports power On; sent power Standby; the receiver reported power Standby after <time>",
		})
	})
}

func TestAnEnsureIsOneLine(t *testing.T) {
	cases := []struct {
		name  string
		start func(*testing.T) (*sessionHarness, *session)
		want  string
	}{
		{
			"after a drift",
			driftedWhileListening,
			"Receiver theater: status.session.inputAsk at 2026-10-04T12:15:25.001Z requests ensure; sent input GAME; the receiver reported input GAME after <time>",
		},
		{
			"in standby",
			func(t *testing.T) (*sessionHarness, *session) {
				return idleListening(t)
			},
			"Receiver theater: status.session.inputAsk at 2026-10-04T12:15:25.001Z requests ensure; sent nothing, because the receiver reports power Standby",
		},
	}
	t.Parallel()
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h, held := one.start(t)

				held.inputAsk(ensureAsk)

				mustDeepEqual(t, waitForLines(t, h.log, "requests ensure", 1), []string{one.want})
			})
		})
	}
}

func TestAnEnsureForASessionWithNoInputSaysSo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newSessionHarness(t)
		held := h.beginIdle(t, "")

		held.inputAsk(ensureAsk)

		mustDeepEqual(t, linesWith(h.log, "requests ensure"), []string{
			"Receiver theater: status.session.inputAsk at 2026-10-04T12:15:25.001Z requests ensure; sent nothing, because Player theater's session names no input",
		})
		h.refuseCommands(t, quietPeriod, denon.PowerOnCommand)
	})
}

func TestTheOneShotsNameTheFlagThatRanThem(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cases := []struct {
			played, woke bool
			want         string
		}{
			{true, false, "a Play started on Player den"},
			{false, true, "the screen of Player den woke"},
			{true, true, "a Play started on Player den and its screen woke"},
		}
		held := &session{spec: ReceiverSession{Player: "den"}}
		for _, one := range cases {
			mustMatch(t, held.flagWords(one.played, one.woke), one.want)
		}
	})
}
