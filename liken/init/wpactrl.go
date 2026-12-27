package main

// A client for wpa_supplicant's control interface, which is plain text
// over a UNIX datagram socket. init needs only ATTACH and the events
// that follow it, so it uses this client in place of wpa_cli. The
// events are the only way to tell a refused passphrase from an access
// point that never answered.

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

// wpaMessageMax is the size of the buffer that reads one datagram. A
// longer datagram is truncated. wpa_supplicant's own client uses the
// same size.
const wpaMessageMax = 4096

// wpaSocketTimeout is how long attach waits for the control socket.
// The supplicant creates the socket a moment after its process starts,
// so the path can be missing when the start returns.
const wpaSocketTimeout = 10 * time.Second

// watchWPASocket opens the inotify watch of a control socket's name. It
// is a variable so that a test of superviseSupplicant, which builds its
// own control client, can supply a watch with no inotify descriptor.
var watchWPASocket = machine.WatchName

// wpaAttached is the name of an event that the client itself puts on
// the stream each time ATTACH succeeds. The supplicant does not replay
// what happened while no client was attached, such as an association
// during a restart, so a reader sends STATUS when it receives this
// event.
const wpaAttached = "LIKEN-ATTACHED"

// wpaEvent is one message the supplicant pushed to an attached client.
type wpaEvent struct {
	// name is the first word of the message, for example
	// CTRL-EVENT-CONNECTED.
	name string

	// fields are the key=value pairs in the message.
	fields map[string]string

	// text is the message without its priority, for console lines.
	text string
}

// parseWPAEvent parses one message from the socket. It returns false
// when the message has no text.
//
// A message is the priority in angle brackets, then the event name,
// then key=value pairs. The supplicant's global socket also puts an
// IFNAME= prefix before the priority. This client uses the
// per-interface socket, which does not, but the parser accepts both. A
// value can be in double quotes, such as an SSID with a space in it.
func parseWPAEvent(message string) (wpaEvent, bool) {
	text := strings.TrimRight(message, "\r\n")
	if rest, found := strings.CutPrefix(text, "IFNAME="); found {
		_, text, _ = strings.Cut(rest, " ")
	}
	if strings.HasPrefix(text, "<") {
		if end := strings.Index(text, ">"); end > 0 {
			text = text[end+1:]
		}
	}
	if text == "" {
		return wpaEvent{}, false
	}
	name, _, _ := strings.Cut(text, " ")
	return wpaEvent{name: name, fields: parseWPAFields(text), text: text}, true
}

// parseWPAFields returns the key=value pairs of one message. It splits
// on spaces, so it joins the tokens of a double-quoted value back
// together.
func parseWPAFields(text string) map[string]string {
	fields := map[string]string{}
	tokens := strings.Fields(text)
	for i := 0; i < len(tokens); i++ {
		key, value, found := strings.Cut(tokens[i], "=")
		// CTRL-EVENT-CONNECTED wraps its pairs in square brackets
		// ("[id=0 id_str=]"). Without trimming them the first key would
		// be "[id", which no caller looks up.
		key = strings.TrimPrefix(key, "[")
		value = strings.TrimSuffix(value, "]")
		if !found || key == "" {
			continue
		}
		if strings.HasPrefix(value, `"`) {
			for !strings.HasSuffix(value, `"`) || len(value) < 2 {
				if i+1 >= len(tokens) {
					break
				}
				i++
				value += " " + tokens[i]
			}
			value = strings.TrimSuffix(strings.TrimPrefix(value, `"`), `"`)
		}
		fields[key] = value
	}
	return fields
}

// correctThePassphrase ends the message of each refused passphrase.
const correctThePassphrase = "Correct the passphrase on the install media, because the running machine cannot change it"

// saeWrongKeyMessage is the message for a passphrase that an access
// point refused with SAE.
const saeWrongKeyMessage = "the access point refused the passphrase (SAE). " + correctThePassphrase

// refusesSAEConfirm reports whether an event is an access point's
// refusal of the SAE confirm. In SAE (authentication type 3), both sides
// prove the passphrase in the second message, the confirm. The
// supplicant sends WRONG_KEY only for the WPA2 handshake, so this event
// is the only sign of a wrong passphrase with WPA3.
//
// Access points refuse a wrong confirm with either of two statuses.
// hostapd 2.12 sends 15 (challenge failure), or 1 (unspecified failure)
// when it has another password to try with this radio. In a test with
// a wrong passphrase, the hostapd of Debian trixie sent 1.
func refusesSAEConfirm(event wpaEvent) bool {
	if event.name != "CTRL-EVENT-AUTH-REJECT" || event.fields["auth_type"] != "3" || event.fields["auth_transaction"] != "2" {
		return false
	}
	return event.fields["status_code"] == "1" || event.fields["status_code"] == "15"
}

// deterministicWPAReasons maps each reason of a
// CTRL-EVENT-SSID-TEMP-DISABLED event that a retry cannot fix to the
// message to report. WRONG_KEY means the access point rejected the
// handshake, and NO_PSK_AVAILABLE means the configuration has no key.
// The other reasons, such as CONN_FAILED, come from a failed
// association that a later attempt can complete.
var deterministicWPAReasons = map[string]string{
	"WRONG_KEY":        "the access point refused the passphrase (WRONG_KEY). " + correctThePassphrase,
	"NO_PSK_AVAILABLE": "the supplicant has no key for this network (NO_PSK_AVAILABLE)",
}

// classifyWirelessEvent returns the join state that an event proves and
// the message to report, or false when the event proves nothing. A
// scan that finds no network and an access point that goes away do not
// settle the join, because the next attempt can succeed.
func classifyWirelessEvent(event wpaEvent) (machine.WirelessState, string, bool) {
	switch event.name {
	case "CTRL-EVENT-CONNECTED":
		return machine.WirelessConnected, "", true
	case "CTRL-EVENT-SSID-TEMP-DISABLED":
		if message, final := deterministicWPAReasons[event.fields["reason"]]; final {
			return machine.WirelessWrongKey, message, true
		}
	case "CTRL-EVENT-AUTH-REJECT":
		if refusesSAEConfirm(event) {
			return machine.WirelessWrongKey, saeWrongKeyMessage, true
		}
	}
	return "", "", false
}

// describeWirelessEvent returns a console line for an event, or the
// empty string for an event that has no line. A machine has no shell,
// so these lines are the only record of what the radio did.
func describeWirelessEvent(ifname string, event wpaEvent) string {
	switch event.name {
	case "CTRL-EVENT-CONNECTED":
		return fmt.Sprintf("liken: wireless: %s associated", ifname)
	case "CTRL-EVENT-DISCONNECTED":
		return fmt.Sprintf("liken: wireless: %s lost the access point (reason %s)",
			ifname, orUnknown(event.fields["reason"]))
	case "CTRL-EVENT-SSID-TEMP-DISABLED":
		return fmt.Sprintf("liken: wireless: %s: the access point refused the join (%s), retrying in %ss",
			ifname, orUnknown(event.fields["reason"]), orUnknown(event.fields["duration"]))
	case "CTRL-EVENT-SCAN-RESULTS":
		return fmt.Sprintf("liken: wireless: %s finished a scan", ifname)
	case "CTRL-EVENT-NETWORK-NOT-FOUND":
		// The supplicant sends this when it has no access point to try
		// for the network. Either none answered the scan, or each one
		// that answered refused the supplicant earlier and is
		// temporarily ignored.
		return fmt.Sprintf("liken: wireless: %s has no access point left to try for its network", ifname)
	case "CTRL-EVENT-AUTH-REJECT":
		// This event gives the access point's address as the word after
		// the name, with no bssid= key.
		bssid := ""
		if words := strings.Fields(event.text); len(words) > 1 {
			bssid = words[1]
		}
		return fmt.Sprintf("liken: wireless: %s: %s refused the authentication (%s)",
			ifname, orUnknown(bssid), statusText(event))
	case "CTRL-EVENT-ASSOC-REJECT":
		return fmt.Sprintf("liken: wireless: %s: %s refused the association (%s)",
			ifname, orUnknown(event.fields["bssid"]), statusText(event))
	}
	return ""
}

// statusText describes the 802.11 status code in a rejection event.
func statusText(event wpaEvent) string {
	code, err := strconv.Atoi(event.fields["status_code"])
	if err != nil {
		return "no status code"
	}
	return machine.StatusCodeText(code)
}

// wpaControl is a client attached to one supplicant's control socket.
// It binds a socket path of its own, because the supplicant replies to
// the sender's address and an unbound datagram socket has none.
type wpaControl struct {
	socket string
	local  string
	out    chan wpaEvent

	// timeout is how long attach waits for the socket to appear. It is a
	// field so a test can shorten it.
	timeout time.Duration

	// watch opens the inotify watch on the socket's name, and dial
	// connects to the socket. Nil means watchWPASocket and
	// dialWPASocket. A test supplies fakes, because a real inotify
	// descriptor or socket stops the clock of a synctest bubble.
	watch func(ctx context.Context, dir, name string) (<-chan struct{}, error)
	dial  func(local, socket string) (net.Conn, error)

	mu     sync.Mutex
	conn   net.Conn
	reader sync.WaitGroup
	closed bool
}

// attachWPAControl connects to the supplicant's control socket and
// subscribes to its events.
func attachWPAControl(socket string) (*wpaControl, error) {
	c := &wpaControl{
		socket: socket,
		local:  filepath.Join(filepath.Dir(filepath.Dir(socket)), "client"),
		// A send to a full channel drops the event. read sends while
		// it holds c.mu, so a blocking send to a slow reader would
		// also block close.
		out:     make(chan wpaEvent, 64),
		timeout: wpaSocketTimeout,
	}
	if err := c.attach(context.Background()); err != nil {
		return nil, err
	}
	return c, nil
}

// waitForWPASocket waits until the supplicant creates its control
// socket, or until timeout passes. It opens an inotify watch of the
// socket's name before it looks for the socket, so a socket that the
// supplicant binds during the look still raises an event, and then it
// looks again on each event. A nil watch means watchWPASocket, which
// is machine.WatchName outside tests. The
// timeout is a deadline for a supplicant that never creates the
// socket, such as one that exits at start.
func waitForWPASocket(ctx context.Context, socket string, timeout time.Duration,
	watch func(ctx context.Context, dir, name string) (<-chan struct{}, error)) error {
	if watch == nil {
		watch = watchWPASocket
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events, err := watch(ctx, filepath.Dir(socket), filepath.Base(socket))
	if err != nil {
		return fmt.Errorf("waiting for the supplicant's control socket: %w", err)
	}
	exists := func() bool {
		_, err := os.Stat(socket)
		return err == nil
	}
	if exists() {
		return nil
	}
	expired := time.NewTimer(timeout)
	defer expired.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-expired.C:
			return fmt.Errorf("the supplicant did not create %s within %s", socket, timeout)
		case _, open := <-events:
			if exists() {
				return nil
			}
			if !open {
				return fmt.Errorf("waiting for %s: the inotify watch of its directory ended", socket)
			}
		}
	}
}

// attach connects to the socket, sends ATTACH, and starts reading
// events. It is also how the client resubscribes after a supplicant
// restart, because a new supplicant process has no record of the
// clients that were attached to the old one.
func (c *wpaControl) attach(ctx context.Context) error {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return fmt.Errorf("the control client for %s is closed", c.socket)
	}
	if err := waitForWPASocket(ctx, c.socket, c.timeout, c.watch); err != nil {
		return err
	}
	_ = os.Remove(c.local)
	dial := c.dial
	if dial == nil {
		dial = dialWPASocket
	}
	conn, err := dial(c.local, c.socket)
	if err != nil {
		return fmt.Errorf("dialing %s: %w", c.socket, err)
	}
	// A supplicant that died before replying cannot finish ATTACH.
	// Closing the socket interrupts both the write and the read.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	err = attachRequest(conn)
	stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && c.closed {
		err = fmt.Errorf("the control client for %s is closed", c.socket)
	}
	if err != nil {
		conn.Close()
		_ = os.Remove(c.local)
		return err
	}

	c.conn = conn
	select {
	case c.out <- wpaEvent{name: wpaAttached}:
	default:
	}
	c.reader.Go(func() { c.read(conn) })
	return nil
}

// detach keeps the events channel open across a process restart.
func (c *wpaControl) detach() {
	c.mu.Lock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
		_ = os.Remove(c.local)
	}
	c.mu.Unlock()
	c.reader.Wait()
}

// dialWPASocket binds the client's socket at local and connects it to
// the supplicant's socket.
func dialWPASocket(local, socket string) (net.Conn, error) {
	return net.DialUnix("unixgram",
		&net.UnixAddr{Name: local, Net: "unixgram"},
		&net.UnixAddr{Name: socket, Net: "unixgram"})
}

// attachRequest sends ATTACH and checks that the supplicant replies
// OK. The reply is OK or FAIL on one line.
func attachRequest(conn net.Conn) error {
	if _, err := conn.Write([]byte("ATTACH")); err != nil {
		return fmt.Errorf("sending ATTACH: %w", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	// Replies and events arrive on the same socket, and an event can
	// come before the reply to ATTACH. A reply has no priority prefix
	// and an event always has one, so the loop skips messages that
	// start with "<" or "IFNAME=".
	buf := make([]byte, wpaMessageMax)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return fmt.Errorf("reading the answer to ATTACH: %w", err)
		}
		message := string(buf[:n])
		if strings.HasPrefix(message, "<") || strings.HasPrefix(message, "IFNAME=") {
			continue
		}
		if answer := strings.TrimSpace(message); answer != "OK" {
			return fmt.Errorf("the supplicant refused ATTACH and answered %q", answer)
		}
		return conn.SetReadDeadline(time.Time{})
	}
}

// read parses messages from one connection and sends the events to the
// channel. It returns when the connection fails or the control closes.
//
// The send is under the lock because close closes the channel under it,
// and a send on a closed channel panics. Closing the connection does not
// stop a read that has already returned a message, so read also checks
// closed after it takes the lock.
func (c *wpaControl) read(conn net.Conn) {
	buf := make([]byte, wpaMessageMax)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		event, ok := parseWPAEvent(string(buf[:n]))
		if !ok {
			continue
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		select {
		case c.out <- event:
		default:
		}
		c.mu.Unlock()
	}
}

// events returns the channel of events from the supplicant. close
// closes it.
func (c *wpaControl) events() <-chan wpaEvent {
	return c.out
}

// close disconnects, removes the client's socket file, and closes the
// events channel. It is safe to call more than once.
func (c *wpaControl) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.out)
	}
	c.mu.Unlock()
	c.detach()
}
