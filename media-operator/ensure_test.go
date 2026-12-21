package main

import (
	"strconv"
	"testing"
	"testing/synctest"
)

func press(media *operator, key string, value int) {
	media.handleBusMessage(remoteEventsTopic(defaultTopicBase, "house", "sofa"),
		[]byte(`{"key":"`+key+`","value":`+strconv.Itoa(value)+`}`))
}

func TestAPressThatWritesNoInputRequest(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value int
	}{
		{"KEY_POWER", 1}, {"KEY_POWER2", 1}, {"KEY_SLEEP", 1}, {"KEY_WAKEUP", 1}, {"KEY_UP", 2}, {"KEY_UP", 0},
	} {
		t.Run(tc.key+" "+strconv.Itoa(tc.value), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				press(r.media, tc.key, tc.value)
				r.pass()
				mustMatch(t, r.control.Status.Player.InputAsk, nil)
			})
		})
	}
}

func TestBothHomeKeysAlwaysAskToShowThePlayer(t *testing.T) {
	for _, key := range []string{"KEY_HOMEPAGE", "KEY_WWW"} {
		t.Run(key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				r.control.Status.Provider.InputSelected = true
				r.pass()
				press(r.media, key, 1)
				r.pass()
				first := r.control.Status.Player.InputAsk
				mustMatch(t, first.Action, inputShow)
				press(r.media, key, 1)
				r.pass()
				mustMatch(t, r.control.Status.Player.InputAsk.ID, first.ID+1)
			})
		})
	}
}

func command(media *operator, payload string) {
	media.handleBusMessage(playerCommandsTopic(defaultTopicBase, "house", "theater"), []byte(payload))
}

func TestAMessageOnTheCommandsTopicThatWritesNoAsk(t *testing.T) {
	for _, payload := range []string{`{"action":"home","remote":"house/sofa"}`, `{"action":"play-next"}`, `home`} {
		t.Run(payload, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				command(r.media, payload)
				r.pass()
				mustMatch(t, r.control.Status.Player.InputAsk, nil)
			})
		})
	}
}
