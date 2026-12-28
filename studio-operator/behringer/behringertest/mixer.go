// Package behringertest is a fake X Air mixer on an in-memory network.
// It speaks the protocol from the bytes up and shares no code with the
// behringer driver, so an encoding fault in the driver doesn't pass
// unnoticed. Its connections block on channels, so a test runs in a
// synctest bubble.
//
// The fake fails the test when it receives any packet that isn't a query
// on its allowlist, the one request for levels, or a mute of an input. So
// each test that connects the driver to it also checks that the driver
// changes no other setting.
package behringertest

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// subscription is how long a mixer sends changes after an /xremote, and
// levels after a request for them.
const subscription = 10 * time.Second

// allowed matches the address of each query that a driver may send.
var allowed = regexp.MustCompile(`^(/xinfo|/xremote|/ch/(0[1-9]|1[0-6])/(config/name|config/insrc|config/rtnsrc|preamp/rtnsw|mix/on|mix/fader)|/rtn/aux/(config/name|mix/on)|/headamp/(0[1-9]|1[0-6])/(gain|phantom)|/routing/usb/(0[1-9]|1[0-8])/(src|pos))$`)

// muted matches the address of the only settings that a driver may change.
var muted = regexp.MustCompile(`^(/ch/(0[1-9]|1[0-6])|/rtn/aux)/mix/on$`)

// levelRequest is the only other packet with an argument that a program may
// send. It subscribes to the levels of the bank /meters/1.
const levelRequest = "/meters\x00,s\x00\x00/meters/1\x00\x00\x00"

// bankSize is how many levels the bank /meters/1 has.
const bankSize = 40

// Violation says what is wrong with a packet that a driver must not
// send, and returns an empty string for an allowed one. An allowed packet
// is exactly an address on the allowlist and an empty type tag string, the
// switch of an input with the integer 0 or 1, or the request for levels.
func Violation(packet []byte) string {
	if string(packet) == levelRequest {
		return ""
	}
	address, rest, terminated := bytes.Cut(packet, []byte{0})
	if !terminated {
		return fmt.Sprintf("%q has no terminated address", packet)
	}
	if !allowed.Match(address) {
		return fmt.Sprintf("%q is not on the allowlist", address)
	}
	if bytes.Equal(packet, encode(string(address))) {
		return ""
	}
	if _, isMute := switched(packet, string(address)); isMute {
		return ""
	}
	return fmt.Sprintf("%q is followed by %q, and a query has no arguments", address, rest)
}

// switched returns the position in a packet that mutes an input or ends its
// mute, and false for any other packet.
func switched(packet []byte, address string) (position int, isMute bool) {
	for position := range 2 {
		if muted.MatchString(address) && bytes.Equal(packet, encode(address, position)) {
			return position, true
		}
	}
	return 0, false
}

// Mixer is one fake mixer. Its zero settings are an XR18 with no input
// names, whose USB channel N carries input N before the EQ. Input N takes
// the preamp N, has the USB channel N behind its switch, is on, and has
// its fader at 0 dB. The aux input is on and has no name.
type Mixer struct {
	t testing.TB

	mu       sync.Mutex
	off      bool
	settings map[string]any
	identity []any
	// expires has the end of each connection's subscription.
	expires map[*conn]time.Time
	// metered has the end of each connection's subscription to levels.
	metered  map[*conn]time.Time
	open     map[*conn]bool
	dials    int
	received []string
	// mutes has each packet that muted an input or ended its mute.
	mutes  []string
	times  map[string][]time.Time
	silent map[string]int
	before map[string]func()
}

// New returns a mixer that is on. It fails t for each packet that isn't
// allowed.
func New(t testing.TB) *Mixer {
	m := &Mixer{
		t:        t,
		settings: map[string]any{},
		expires:  map[*conn]time.Time{},
		metered:  map[*conn]time.Time{},
		open:     map[*conn]bool{},
		times:    map[string][]time.Time{},
		silent:   map[string]int{},
		before:   map[string]func(){},
	}
	m.Identify("XR18", "1.17")
	for input := 1; input <= 16; input++ {
		m.settings[fmt.Sprintf("/ch/%02d/config/name", input)] = ""
		m.settings[fmt.Sprintf("/ch/%02d/config/insrc", input)] = input - 1
		m.settings[fmt.Sprintf("/ch/%02d/mix/on", input)] = 1
		m.settings[fmt.Sprintf("/ch/%02d/mix/fader", input)] = 0.75
		m.settings[fmt.Sprintf("/headamp/%02d/gain", input)] = 0.25
		m.settings[fmt.Sprintf("/headamp/%02d/phantom", input)] = 0
		m.settings[fmt.Sprintf("/ch/%02d/preamp/rtnsw", input)] = 0
		m.settings[fmt.Sprintf("/ch/%02d/config/rtnsrc", input)] = input - 1
	}
	m.settings["/rtn/aux/config/name"] = ""
	m.settings["/rtn/aux/mix/on"] = 1
	for channel := 1; channel <= 18; channel++ {
		m.settings[fmt.Sprintf("/routing/usb/%02d/src", channel)] = channel - 1
		m.settings[fmt.Sprintf("/routing/usb/%02d/pos", channel)] = 4
	}
	return m
}

// Identify sets the model and firmware that the mixer reports.
func (m *Mixer) Identify(model, firmware string) {
	m.IdentifyAs("192.0.2.10", model+"-00-00-00", model, firmware)
}

// IdentifyAs sets every argument of the reply to /xinfo.
func (m *Mixer) IdentifyAs(arguments ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.identity = arguments
}

// Preset changes a setting without telling the subscribers, as a setting
// that the mixer had before it started.
func (m *Mixer) Preset(address string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings[address] = value
}

// Set changes a setting the way a person at the mixer does. Each
// subscriber receives the change.
func (m *Mixer) Set(address string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set(address, value)
}

func (m *Mixer) set(address string, value any) {
	m.settings[address] = value
	if m.off {
		return
	}
	for subscriber, end := range m.expires {
		if time.Now().Before(end) {
			subscriber.deliver(encode(address, value))
		}
	}
}

// SendLevels sends the bank /meters/1 once to each connection that asked
// for it, as the mixer does about 20 times a second. levels has the dBFS
// of a place in the bank, and every other place is at -128, which is
// silence.
func (m *Mixer) SendLevels(levels map[int]float64) {
	blob := binary.LittleEndian.AppendUint32(nil, bankSize)
	for place := range bankSize {
		level, given := levels[place]
		if !given {
			level = -128
		}
		blob = binary.LittleEndian.AppendUint16(blob, uint16(int16(level*256)))
	}
	packet := binary.BigEndian.AppendUint32(slices.Concat(terminated("/meters/1"), terminated(",b")), uint32(len(blob)))
	packet = append(packet, blob...)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.off {
		return
	}
	for subscriber, end := range m.metered {
		if time.Now().Before(end) {
			subscriber.deliver(packet)
		}
	}
}

// Send sends raw bytes to every open connection.
func (m *Mixer) Send(packet []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for c := range m.open {
		c.deliver(packet)
	}
}

// Off turns the mixer off. It then receives and sends nothing, and it
// forgets its subscribers.
func (m *Mixer) Off() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.off = true
	clear(m.expires)
	clear(m.metered)
}

// On turns the mixer on again.
func (m *Mixer) On() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.off = false
}

// Refuse makes each open connection return ECONNREFUSED, as a host does
// that is up with nothing listening on the port.
func (m *Mixer) Refuse() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for c := range m.open {
		c.fail(&net.OpError{Op: "read", Net: "udp", Err: os.NewSyscallError("recvfrom", syscall.ECONNREFUSED)})
	}
}

// Drop loses the next count packets for address before the mixer
// receives them. A mute has the address of the query for it.
func (m *Mixer) Drop(address string, count int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.silent[address] = count
}

// Before runs act once, when the next packet for address arrives and
// before the mixer replies to it.
func (m *Mixer) Before(address string, act func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.before[address] = act
}

// Received returns the address of each packet so far, lost ones too.
func (m *Mixer) Received() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.received)
}

// Times returns when each packet for address was sent.
func (m *Mixer) Times(address string) []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.times[address])
}

// Mutes returns the address and the position of each mute so far, such as
// "/ch/09/mix/on 0", lost ones too. 0 is muted.
func (m *Mixer) Mutes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.mutes)
}

// Dials returns how many connections were opened, and Open how many are
// open now.
func (m *Mixer) Dials() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dials
}

func (m *Mixer) Open() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.open)
}

// receive handles one packet and replies the way a mixer does.
func (m *Mixer) receive(from *conn, packet []byte) {
	if violation := Violation(packet); violation != "" {
		m.t.Errorf("the driver sent a packet that it must not send: %s", violation)
	}
	end := max(bytes.IndexByte(packet, 0), 0)
	address := string(packet[:end])

	m.mu.Lock()
	act := m.before[address]
	delete(m.before, address)
	m.mu.Unlock()
	if act != nil {
		act()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.received = append(m.received, address)
	m.times[address] = append(m.times[address], time.Now())
	position, isMute := switched(packet, address)
	if isMute {
		m.mutes = append(m.mutes, fmt.Sprintf("%s %d", address, position))
	}
	if m.silent[address] > 0 {
		m.silent[address]--
		return
	}
	if m.off {
		return
	}
	if isMute {
		// A mixer sends no reply to a change. It sends the change to each
		// subscriber, and the client that made it is one of them.
		m.set(address, position)
		return
	}
	switch address {
	case "/xinfo":
		from.deliver(encode(address, m.identity...))
	case "/xremote":
		m.expires[from] = time.Now().Add(subscription)
	case "/meters":
		m.metered[from] = time.Now().Add(subscription)
	default:
		if value, known := m.settings[address]; known {
			from.deliver(encode(address, value))
		}
	}
}

// Network connects a dial to the fake mixer at an address.
type Network struct {
	mu     sync.Mutex
	mixers map[string]*Mixer
}

// Connect puts a mixer at an address, such as mixer.example.com:10024.
func (n *Network) Connect(address string, m *Mixer) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.mixers == nil {
		n.mixers = map[string]*Mixer{}
	}
	n.mixers[address] = m
}

// Dial has the signature of net.Dialer.DialContext. The name of an
// address with no mixer doesn't resolve.
func (n *Network) Dial(_ context.Context, network, address string) (net.Conn, error) {
	n.mu.Lock()
	m := n.mixers[address]
	n.mu.Unlock()
	host, _, _ := net.SplitHostPort(address)
	if m == nil {
		return nil, &net.OpError{Op: "dial", Net: network, Err: &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}}
	}
	if network != "udp" {
		return nil, fmt.Errorf("dialing %s over %s, want udp", address, network)
	}
	c := &conn{mixer: m, inbox: make(chan []byte, 256), closed: make(chan struct{}), failed: make(chan error, 1)}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dials++
	m.open[c] = true
	return c, nil
}

// conn is the client's end of a UDP connection. Each Write is one
// datagram, and each Read returns one.
type conn struct {
	mixer  *Mixer
	inbox  chan []byte
	failed chan error
	closed chan struct{}
	once   sync.Once
}

// deliver drops the packet when the inbox is full, as a socket does.
func (c *conn) deliver(packet []byte) {
	select {
	case c.inbox <- packet:
	default:
	}
}

func (c *conn) fail(err error) {
	select {
	case c.failed <- err:
	default:
	}
}

func (c *conn) Read(buffer []byte) (int, error) {
	select {
	case packet := <-c.inbox:
		return copy(buffer, packet), nil
	case err := <-c.failed:
		return 0, err
	case <-c.closed:
		return 0, net.ErrClosed
	}
}

func (c *conn) Write(packet []byte) (int, error) {
	select {
	case <-c.closed:
		return 0, errors.Join(net.ErrClosed, io.ErrClosedPipe)
	default:
	}
	c.mixer.receive(c, slices.Clone(packet))
	return len(packet), nil
}

func (c *conn) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.mixer.mu.Lock()
		defer c.mixer.mu.Unlock()
		delete(c.mixer.open, c)
		delete(c.mixer.expires, c)
		delete(c.mixer.metered, c)
	})
	return nil
}

func (c *conn) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 40000} }
func (c *conn) RemoteAddr() net.Addr             { return &net.UDPAddr{IP: net.IPv4(192, 0, 2, 10), Port: 10024} }
func (c *conn) SetDeadline(time.Time) error      { return nil }
func (c *conn) SetReadDeadline(time.Time) error  { return nil }
func (c *conn) SetWriteDeadline(time.Time) error { return nil }

// encode returns an OSC packet. It takes a string, an int, or a float64
// for each argument.
func encode(address string, arguments ...any) []byte {
	tags, body := ",", []byte{}
	for _, argument := range arguments {
		switch argument := argument.(type) {
		case string:
			tags += "s"
			body = append(body, terminated(argument)...)
		case int:
			tags += "i"
			body = binary.BigEndian.AppendUint32(body, uint32(int32(argument)))
		case float64:
			tags += "f"
			body = binary.BigEndian.AppendUint32(body, math.Float32bits(float32(argument)))
		default:
			panic(fmt.Sprintf("behringertest cannot encode the argument %v", argument))
		}
	}
	return slices.Concat(terminated(address), terminated(tags), body)
}

// terminated ends text with one to four zeros, up to a multiple of four
// bytes.
func terminated(text string) []byte {
	out := append([]byte(text), 0)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	return out
}
