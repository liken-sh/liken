package main

// How a key press on a controller reaches mpv. The operator compiles
// each Remote's key table, which is the base table with the Remote's
// Keymap applied over it, and publishes the table retained on the
// Remote's keys topic. The Remote's pod looks up each raw evdev event in
// the table and publishes the kernel key name on the Remote's events
// topic. Each consumer, such as the playback pod, has its own table from
// key names to what each key does. So only the operator reads Keymap
// resources, and each consumer decides what a key means to it.

// The values of mediaCommand.Action that the operator sends or reads. The
// command sidecar (sidecar/src/command/) reads the other actions of a
// Play's commands topic and maps each to an mpv command.
//
// stop ends the run, and the Player returns to its idle screen. The
// operator publishes it when a Player powers off. home also ends the run,
// and the client that draws the screen between films then shows its home
// page.
const (
	actionStop = "stop"
	actionHome = "home"
)

// A compiledBinding is one row of a Remote's key table. It maps an
// evdev type, code, and value, which are what the kernel reports, to the
// key name that the Remote's pod publishes. The operator converts the
// repeat durations to milliseconds, so the pod does not parse duration
// strings.
type compiledBinding struct {
	EventType uint16 `json:"type"`
	Code      uint16 `json:"code"`
	Value     int32  `json:"value"`
	Key       string `json:"key"`

	// When RepeatInterval is above zero, the Remote's pod generates
	// repeat events (value 2) while the control is held down. A keyboard
	// needs no repeat, because the kernel autorepeats its keys.
	RepeatDelay    int `json:"repeatDelay,omitempty"`
	RepeatInterval int `json:"repeatInterval,omitempty"`
}

// keyNone is the key name that makes the Remote's pod publish nothing
// for a control. The base table publishes every KEY_* code under its
// own name, so a Keymap silences a control with a row for this key.
const keyNone = "none"

// keyEvent is the payload of a Remote's events topic. Value is the
// evdev value: 0 for a release, 1 for a press, and 2 for a repeat.
type keyEvent struct {
	Key   string `json:"key"`
	Value int32  `json:"value"`
}

// mediaCommand is the JSON payload of a commands topic. Any program,
// such as a phone app or a Home Assistant integration, can publish one
// on a Play's commands topic. On a Player's commands topic, the playback
// pod publishes one for what follows the run, such as home.
//
// Remote is set only on a home command that the playback pod publishes
// on the Player's commands topic, to the namespace/name of the Remote
// whose press caused it. The operator has already acted on that press
// from the Remote's events topic, so it skips a home command with Remote
// set (showForHomeAsk). A command from any other program has no Remote.
type mediaCommand struct {
	Action string `json:"action"`
	Remote string `json:"remote,omitempty"`
}

// The evdev event types that a Keymap can bind. A button reports EV_KEY
// events. A gamepad's d-pad can report EV_ABS events on a hat axis,
// where -1 and 1 are the two directions and 0 is the release.
const (
	evKey uint16 = 0x01
	evAbs uint16 = 0x03
)

// keyCode is one row of the kernel's EV_KEY table. keycodes.go has the
// whole table, generated from input-event-codes.h. A Keymap names a
// button by its kernel name, such as BTN_SOUTH, which a Linux gamepad
// driver reports for the bottom face button whatever its label.
type keyCode struct {
	Name string
	Code uint16
}

var buttonCodes = codesByName(keyCodes)

// keyCodeNames maps a code back to its name, for reports of what a
// controller has.
var keyCodeNames = namesByCode(keyCodes)

// axisCodes are the hat axes that a Keymap's axes can name. The analog
// sticks are left out, because a key name cannot express an analog
// value.
var axisCodes = map[string]uint16{
	"ABS_HAT0X": 0x10,
	"ABS_HAT0Y": 0x11,
}

var axisCodeNames = namesByCode([]keyCode{
	{Name: "ABS_HAT0X", Code: 0x10},
	{Name: "ABS_HAT0Y", Code: 0x11},
})

func codesByName(table []keyCode) map[string]uint16 {
	codes := make(map[string]uint16, len(table))
	for _, each := range table {
		codes[each.Name] = each.Code
	}
	return codes
}

// namesByCode keeps the first name for each code. The table follows
// the order of input-event-codes.h, where an alias such as BTN_A comes
// after the name it aliases, BTN_SOUTH.
func namesByCode(table []keyCode) map[uint16]string {
	names := make(map[uint16]string, len(table))
	for _, each := range table {
		if _, named := names[each.Code]; named {
			continue
		}
		names[each.Code] = each.Name
	}
	return names
}

// mpv's JSON IPC socket is on an emptyDir volume, because the command
// sidecar and the display connect to it from their own containers. Every
// playback pod has the volume, whether or not the Play has a Remote, so
// the socket is always at the same path, /ipc/mpv.sock.
const (
	ipcVolumeName = "ipc"
	ipcMountPath  = "/ipc"
)

// defaultTrickplayInterval is the time that one trickplay tile covers
// when a Play sets no trickplayInterval. It is Jellyfin's default
// interval for the trickplay images it generates.
const defaultTrickplayInterval = "10s"

// emptyPresentation is the block for an item that has none. The display
// then shows the metadata that mpv reads from the file.
const emptyPresentation = "{}"
