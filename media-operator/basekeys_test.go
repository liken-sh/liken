package main

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// wantedBase is the compiled base table, written out in full so that a
// change to the base fails a test.
var wantedBase = []compiledBinding{
	{EventType: evKey, Code: 0x130, Value: 1, Key: "KEY_ENTER"},
	{EventType: evKey, Code: 0x131, Value: 1, Key: "KEY_BACK"},
	{EventType: evAbs, Code: 0x11, Value: -1, Key: "KEY_UP", RepeatDelay: 400, RepeatInterval: 250},
	{EventType: evAbs, Code: 0x11, Value: 1, Key: "KEY_DOWN", RepeatDelay: 400, RepeatInterval: 250},
	{EventType: evAbs, Code: 0x10, Value: -1, Key: "KEY_LEFT", RepeatDelay: 400, RepeatInterval: 250},
	{EventType: evAbs, Code: 0x10, Value: 1, Key: "KEY_RIGHT", RepeatDelay: 400, RepeatInterval: 250},
}

func TestARemoteWithNoKeymapGetsTheBaseTable(t *testing.T) {
	table, err := compileTable(nil)

	mustSucceed(t, err)
	if !reflect.DeepEqual(table, wantedBase) {
		t.Errorf("table = %+v, want %+v", table, wantedBase)
	}
}

func TestTheBaseBindsTheHatsAndTheSouthAndEastButtons(t *testing.T) {
	if !reflect.DeepEqual(baseKeys, wantedBase) {
		t.Errorf("base = %+v, want %+v", baseKeys, wantedBase)
	}
}

func TestAKeymapRowReplacesTheBaseRowForTheSameControl(t *testing.T) {
	keymap := &Keymap{
		Metadata: ObjectMeta{Name: "pad"},
		Spec: KeymapSpec{
			Buttons: []KeymapButton{{Press: "BTN_SOUTH", Key: "KEY_MUTE"}},
			Axes:    []KeymapAxis{{Axis: "ABS_HAT0Y", Value: -1, Key: keyNone}},
		},
	}

	table, err := compileTable(keymap)

	mustSucceed(t, err)
	mustMatch(t, len(table), len(wantedBase))
	mustMatch(t, table[0], compiledBinding{EventType: evKey, Code: 0x130, Value: 1, Key: "KEY_MUTE"})
	mustMatch(t, table[2], compiledBinding{EventType: evAbs, Code: 0x11, Value: -1, Key: keyNone})
}

func TestAKeymapRowForANewControlIsAppended(t *testing.T) {
	keymap := &Keymap{
		Metadata: ObjectMeta{Name: "x6"},
		Spec:     KeymapSpec{Buttons: []KeymapButton{{Press: "BTN_LEFT", Key: "KEY_ENTER"}}},
	}

	table, err := compileTable(keymap)

	mustSucceed(t, err)
	mustMatch(t, len(table), len(wantedBase)+1)
	mustMatch(t, table[len(table)-1], compiledBinding{EventType: evKey, Code: 0x110, Value: 1, Key: "KEY_ENTER"})
}

func TestAKeymapThatDoesNotCompileReturnsNoTable(t *testing.T) {
	keymap := &Keymap{
		Metadata: ObjectMeta{Name: "pad"},
		Spec:     KeymapSpec{Buttons: []KeymapButton{{Press: "BTN_SOUTH", Key: "KEY_NONSENSE"}}},
	}

	table, err := compileTable(keymap)

	mustFail(t, err)
	if table != nil {
		t.Errorf("table = %+v, want none", table)
	}
	if !strings.Contains(err.Error(), "KEY_NONSENSE") {
		t.Errorf("the error is %q, want it to name KEY_NONSENSE", err)
	}
}

// The sidecar that reads a controller is in Rust and has a copy of the
// base rows, so the controller works before the operator's table arrives.
func TestTheSidecarHasTheSameBase(t *testing.T) {
	file, err := os.ReadFile("sidecar/src/remote/base.json")
	mustSucceed(t, err)
	var rows []compiledBinding
	mustSucceed(t, json.Unmarshal(file, &rows))
	if !reflect.DeepEqual(rows, baseKeys) {
		t.Errorf("sidecar/src/remote/base.json has %+v, want %+v", rows, baseKeys)
	}
}

// `make codes` writes the names of the keys for both programs. This
// fails when only one of the two files was committed.
func TestTheSidecarHasTheSameNamesOfTheKeys(t *testing.T) {
	file, err := os.ReadFile("sidecar/src/remote/key_names.rs")
	mustSucceed(t, err)
	names := map[uint16]string{}
	for _, row := range regexp.MustCompile(`\((0x[0-9a-f]{3}), "([A-Z0-9_]+)"\)`).FindAllStringSubmatch(string(file), -1) {
		code, err := strconv.ParseUint(row[1], 0, 16)
		mustSucceed(t, err)
		names[uint16(code)] = row[2]
	}
	if !reflect.DeepEqual(names, keyCodeNames) {
		t.Errorf("key_names.rs has %d names and keycodes.go has %d. Run make codes", len(names), len(keyCodeNames))
	}
}
