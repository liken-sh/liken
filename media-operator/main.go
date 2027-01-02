// media-operator is one program with two roles, chosen by its first
// argument. With no argument it is the operator, a Deployment that
// watches Players, Plays, Remotes, and Keymaps. It creates claims and
// pods, publishes each Remote's key table, and writes every status.
//
// With the argument `api` it is the media-api Deployment. That serves
// HTTPS for a Player, redirects screen and audio requests to the display
// and audio APIs, and muxes the two into one stream. It is a role of this
// program because it uses the same Player types, API client, metrics
// code, and version. It has its own image because the mux needs ffmpeg.
//
// The containers that this operator runs beside another program have Rust
// programs of their own. The player container of a playback pod runs the
// one in player/, which builds mpv's arguments and execs mpv. The one in
// sidecar/ runs in two places, and its argument says which. With
// `command` it is the command sidecar of a playback pod, which owns mpv's
// IPC socket, reads the controllers' key events and the commands topic,
// and publishes the report. With `remote` it is the pod of a Remote. It
// reads the controller's input nodes, translates each event through the
// key table that the operator publishes for that Remote, and publishes
// the kernel's key name to the bus.
//
// The roles divide along a trust boundary. The playback pod decodes
// media pulled off the network, so it is the least trusted process in
// the system and has no Kubernetes credentials. Its containers talk
// only to the bus and to the local mpv socket, and only the operator
// writes a Play's status.
package main

import "os"

// apiMode is the argument that selects the api. The operator runs with no
// argument.
const apiMode = "api"

func main() {
	if len(os.Args) > 1 && os.Args[1] == apiMode {
		runAPI()
		return
	}
	operate()
}
