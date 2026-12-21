// Package behringer reads the mixers of Behringer's X Air series over
// OSC on UDP port 10024. It asks for the mixer's model, the names of its
// inputs, and the routing of its USB interface, and it subscribes to
// changes. It changes no setting.
//
// The queries and their replies are in Behringer's "X AIR Mixer Series
// Remote Control Protocol", which names /info, /xinfo, /xremote, and the
// form of a query:
// https://web.archive.org/web/2024/https://cdn.mediavalet.com/aunsw/musictribe/hmivS7F05kKSJlWDYPGLpA/agTKkSIWS0y1bJl97YZEjg/Original/X%20AIR%20Remote%20Control%20Protocol.pdf
//
// That document leaves the list of settings to a file that comes with
// it. The addresses of the settings, and the label of each routing
// number, are from a community wiki:
// https://web.archive.org/web/2024/https://behringer.world/wiki/doku.php?id=x-air_osc
//
// An XR18 with firmware 1.19 answered every query that this package
// sends, and each value parsed. Its USB channels had the labels Ch01 to
// Ch16, AuxL, and AuxR, in that order, and the tap AIN. The other labels
// have not been checked against a mixer, and neither has a change of the
// routing or of an input's name while the driver is subscribed.
package behringer

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// Port is the UDP port that a mixer listens on.
const Port = "10024"

// Endpoint returns the host and port to dial for the address of a Mixer,
// which can leave out the port. An IPv6 address can have brackets or not.
func Endpoint(address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host, port = address, ""
		if inner, bracketed := strings.CutPrefix(address, "["); bracketed {
			host = strings.TrimSuffix(inner, "]")
		}
	}
	if port == "" {
		port = Port
	}
	// One IP address can be written in several ways, and the operator
	// compares endpoints to find two Mixers with one address.
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	}
	return net.JoinHostPort(strings.ToLower(host), port)
}

// query is the address of a message that the driver sends. The constants
// and functions below make every one of them.
type query string

const (
	// identify asks for the mixer's address, name, model, and firmware.
	identify query = "/xinfo"

	// subscribe asks the mixer to send this client every setting that
	// changes in the next 10 seconds. The mixer sends no reply to it.
	subscribe query = "/xremote"
)

func inputName(input int) query   { return query(fmt.Sprintf("/ch/%02d/config/name", input)) }
func usbSignal(channel int) query { return query(fmt.Sprintf("/routing/usb/%02d/src", channel)) }
func usbTap(channel int) query    { return query(fmt.Sprintf("/routing/usb/%02d/pos", channel)) }

// model is what the driver needs to know about a mixer to read it.
type model struct {
	inputs      int
	usbChannels int
}

// models has each model that the driver reads, by the name that the
// model reports. Each has an audio interface with 18 channels, and the
// driver reads the routing of those channels. An XR18 with firmware 1.19
// reports the name XR18V2.
var models = map[string]model{
	"X18":    {inputs: 16, usbChannels: 18},
	"XR18":   {inputs: 16, usbChannels: 18},
	"XR18V2": {inputs: 16, usbChannels: 18},
}

// settings returns the query of every setting that the driver reads from
// this model.
func (m model) settings() []query {
	var all []query
	for input := 1; input <= m.inputs; input++ {
		all = append(all, inputName(input))
	}
	for channel := 1; channel <= m.usbChannels; channel++ {
		all = append(all, usbSignal(channel), usbTap(channel))
	}
	return all
}

// signals has the label of each value of /routing/usb/NN/src, and taps
// the label of each value of /routing/usb/NN/pos. A value is an index.
var (
	signals = signalLabels()
	taps    = []string{"AIN", "AIN+M", "IN", "IN+M", "PREEQ", "PREEQ+M", "POSTEQ", "POSTEQ+M", "PRE", "PRE+M", "POST"}
)

// inputSignals is how many of the first signals are the inputs, in the
// order of their numbers.
const inputSignals = 16

func signalLabels() []string {
	var labels []string
	for input := 1; input <= inputSignals; input++ {
		labels = append(labels, fmt.Sprintf("Ch%02d", input))
	}
	labels = append(labels, "AuxL", "AuxR")
	for effect := 1; effect <= 4; effect++ {
		labels = append(labels, fmt.Sprintf("Fx%dL", effect), fmt.Sprintf("Fx%dR", effect))
	}
	for bus := 1; bus <= 6; bus++ {
		labels = append(labels, fmt.Sprintf("Bus%d", bus))
	}
	for send := 1; send <= 4; send++ {
		labels = append(labels, fmt.Sprintf("Send%d", send))
	}
	return append(labels, "L", "R")
}

// value is the parsed argument of one setting. text is the name or the
// label, and index is the number that the label stands for.
type value struct {
	text  string
	index int
}

// parse returns the value of the setting that a message reports. The
// error completes a sentence that starts with the address.
func parse(q query, arguments []any) (value, error) {
	if len(arguments) != 1 {
		return value{}, fmt.Errorf("came with %d arguments, want 1", len(arguments))
	}
	switch {
	case strings.HasSuffix(string(q), "/src"):
		return labelled(signals, arguments[0])
	case strings.HasSuffix(string(q), "/pos"):
		return labelled(taps, arguments[0])
	}
	name, isText := arguments[0].(string)
	if !isText {
		return value{}, fmt.Errorf("came with the value %v, want a string", arguments[0])
	}
	return value{text: name}, nil
}

func labelled(labels []string, argument any) (value, error) {
	index, isNumber := argument.(int32)
	if !isNumber {
		return value{}, fmt.Errorf("came with the value %q, want an integer", fmt.Sprint(argument))
	}
	if index < 0 || int(index) >= len(labels) {
		return value{}, fmt.Errorf("came with the value %d, want 0 to %d", index, len(labels)-1)
	}
	return value{text: labels[index], index: int(index)}, nil
}

// identity is the mixer's reply to identify.
type identity struct {
	model    string
	firmware string
}

// parseIdentity reads the four strings of an /xinfo reply: the mixer's
// IP address, its name, its model, and its firmware.
func parseIdentity(arguments []any) (identity, error) {
	var fields []string
	for _, argument := range arguments {
		field, isText := argument.(string)
		if !isText {
			return identity{}, fmt.Errorf("came with the value %v, want a string", argument)
		}
		fields = append(fields, field)
	}
	if len(fields) < 4 {
		return identity{}, fmt.Errorf("came with %d strings, want 4", len(fields))
	}
	return identity{model: fields[2], firmware: fields[3]}, nil
}
