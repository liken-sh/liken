// Package behringer reads the mixers of Behringer's X Air series over
// OSC on UDP port 10024. It asks for the mixer's model, the settings of
// its inputs, and the routing of its USB interface, and it subscribes to
// changes. For a program that shows levels, FollowLevels subscribes to
// those. The package changes one setting, the mute of an input, and only
// muteMessage makes the message for that.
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
// The wiki is wrong or unclear about two settings, so their values come
// from the catalog of a simulator, whose authors compared it with an XR18:
// https://github.com/placidorevilla/xair-simulator
//
// An XR18 with firmware 1.19 answered the queries of the names, the
// routing, the preamps' gain, the mutes, and the faders. Its USB channels
// had the labels Ch01 to Ch16, AuxL, and AuxR, in that order, and the tap
// AIN. It also sent the bank of levels. These have not been checked
// against a mixer: the other labels, phantom power, the jack of an input,
// the decibels of a gain or a fader, and the order of the levels after
// the inputs.
//
// An XR18 also answered the queries of the USB switch of an input
// (rtnsw), of its USB channel (rtnsrc), and of the name and the mute of
// the aux input. No mute has been sent to a mixer yet. The simulator's
// authors found on an XR18 that a client with a subscription also receives
// the changes that it made itself.
package behringer

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"strconv"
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
// and functions below make every one of them. A mute has the address of the
// query for it.
type query string

const (
	// identify asks for the mixer's address, name, model, and firmware.
	identify query = "/xinfo"

	// subscribe asks the mixer to send this client every setting that
	// changes in the next 10 seconds. The mixer sends no reply to it.
	subscribe query = "/xremote"
)

func inputName(input int) query      { return query(fmt.Sprintf("/ch/%02d/config/name", input)) }
func inputJack(input int) query      { return query(fmt.Sprintf("/ch/%02d/config/insrc", input)) }
func inputOn(input int) query        { return query(fmt.Sprintf("/ch/%02d/mix/on", input)) }
func fader(input int) query          { return query(fmt.Sprintf("/ch/%02d/mix/fader", input)) }
func preampGain(preamp int) query    { return query(fmt.Sprintf("/headamp/%02d/gain", preamp)) }
func preampPhantom(preamp int) query { return query(fmt.Sprintf("/headamp/%02d/phantom", preamp)) }
func usbSignal(channel int) query    { return query(fmt.Sprintf("/routing/usb/%02d/src", channel)) }
func usbTap(channel int) query       { return query(fmt.Sprintf("/routing/usb/%02d/pos", channel)) }

// An input takes its sound from its jack, or from the USB channel that
// its second setting names.
func inputFromUSB(input int) query { return query(fmt.Sprintf("/ch/%02d/preamp/rtnsw", input)) }
func inputReturn(input int) query  { return query(fmt.Sprintf("/ch/%02d/config/rtnsrc", input)) }

// The aux input is one stereo pair beside the numbered inputs.
const (
	auxName query = "/rtn/aux/config/name"
	auxOn   query = "/rtn/aux/mix/on"
)

// isMoved reports whether the setting is a control that a person moves
// through many values, and not one that has a few.
func (q query) isMoved() bool {
	return strings.HasSuffix(string(q), "/fader") || strings.HasSuffix(string(q), "/gain")
}

// model is what the driver needs to know about a mixer to read it. Each
// input has a jack with a preamp of the same number.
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
		all = append(all, inputName(input), inputJack(input), inputOn(input), fader(input), preampGain(input), preampPhantom(input), inputFromUSB(input), inputReturn(input))
	}
	all = append(all, auxName, auxOn)
	for channel := 1; channel <= m.usbChannels; channel++ {
		all = append(all, usbSignal(channel), usbTap(channel))
	}
	return all
}

// signals has the label of each value of /routing/usb/NN/src, taps of
// /routing/usb/NN/pos, jacks of /ch/NN/config/insrc, and switched of a
// setting that is off or on. A value is an index. The wiki lists the jacks
// with OFF first, and an XR18 has it last.
var (
	signals  = signalLabels()
	jacks    = jackLabels()
	switched = []string{"OFF", "ON"}
	taps     = []string{"AIN", "AIN+M", "IN", "IN+M", "PREEQ", "PREEQ+M", "POSTEQ", "POSTEQ+M", "PRE", "PRE+M", "POST"}
)

// usbReturns has the label of each value of /ch/NN/config/rtnsrc.
var usbReturns = usbReturnLabels()

func usbReturnLabels() []string {
	var labels []string
	for channel := 1; channel <= 18; channel++ {
		labels = append(labels, fmt.Sprintf("U%02d", channel))
	}
	return labels
}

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

func jackLabels() []string {
	var labels []string
	for jack := 1; jack <= inputSignals; jack++ {
		labels = append(labels, fmt.Sprintf("In%02d", jack))
	}
	return append(labels, "AuxL", "AuxR", "OFF")
}

// value is the parsed argument of one setting. text is the name, the
// label, or the decibels, and index is the number that a label stands for.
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
	case strings.HasSuffix(string(q), "/rtnsrc"):
		return labelled(usbReturns, arguments[0])
	case strings.HasSuffix(string(q), "/insrc"):
		return labelled(jacks, arguments[0])
	case strings.HasSuffix(string(q), "/on"), strings.HasSuffix(string(q), "/phantom"), strings.HasSuffix(string(q), "/rtnsw"):
		return labelled(switched, arguments[0])
	case strings.HasSuffix(string(q), "/gain"):
		return level(arguments[0], gainDecibels)
	case strings.HasSuffix(string(q), "/fader"):
		return level(arguments[0], faderDecibels)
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

// level parses a control whose position is from 0 to 1.
func level(argument any, decibels func(position float64) float64) (value, error) {
	position, isFloat := argument.(float32)
	if !isFloat {
		return value{}, fmt.Errorf("came with the value %q, want a float", fmt.Sprint(argument))
	}
	if !(position >= 0 && position <= 1) {
		return value{}, fmt.Errorf("came with the value %v, want 0 to 1", position)
	}
	// Adding zero turns the -0 of a value just below unity into 0.
	rounded := math.Round(decibels(float64(position))*10)/10 + 0
	return value{text: strings.ToLower(strconv.FormatFloat(rounded, 'f', -1, 64))}, nil
}

// gainDecibels returns the gain of a preamp, which has 145 positions
// from -12 to 60 dB. The wiki says -12 to 20, which is the range of the
// line inputs 17 and 18.
func gainDecibels(position float64) float64 { return -12 + 72*position }

// faderDecibels returns the level of a fader. It is a line of another
// slope in each of four ranges, as on Behringer's X32, and it is minus
// infinity at the bottom.
func faderDecibels(position float64) float64 {
	switch {
	case position >= 0.5:
		return 40*position - 30
	case position >= 0.25:
		return 80*position - 50
	case position >= 0.0625:
		return 160*position - 70
	case position > 0:
		return 480*position - 90
	}
	return math.Inf(-1)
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
