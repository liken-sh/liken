package indi

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// DialTimeout is the longest a Run waits for its TCP dial. Canceling
// the caller's context ends the dial sooner.
const DialTimeout = 10 * time.Second

// writeTimeout is the deadline of each write. A server that reads
// nothing for this long is stuck, and the write fails so that it does
// not block the caller. A failed write closes the connection (writeTo).
const writeTimeout = 10 * time.Second

var (
	// ErrRunning is returned by a Run that starts while another Run of
	// the same Client has not returned.
	ErrRunning = errors.New("indi: the client is already running")
	// ErrNotConnected is returned by a send when the client has no
	// connection.
	ErrNotConnected = errors.New("indi: no connection to the server")
	// ErrDisconnected is returned by a wait when the connection ends,
	// and by a send whose write fails, because that ends the connection.
	ErrDisconnected = errors.New("indi: the connection ended")
	// ErrNotDefined is returned by a send to a property that the
	// device has not defined.
	ErrNotDefined = errors.New("indi: the property is not defined")
	// ErrDeleted is returned by a wait on a property that the device
	// deleted. indiserver deletes every property of every device of a
	// driver that exits.
	ErrDeleted = errors.New("indi: the property was deleted")
	// ErrInvalid is returned by a send that the property's definition
	// forbids: the wrong type, a read-only property, a member that the
	// property does not have, or switch values that break the
	// property's switch rule.
	ErrInvalid = errors.New("indi: the property's definition forbids this change")
)

// Client is a client of one INDI server. Its methods are safe to call
// from several goroutines.
type Client struct {
	address string
	dialer  Dialer

	// mutex guards every field below it. The read loop applies each
	// element and publishes its event while holding the mutex, so a
	// caller that reads the store never sees half of an element
	// applied.
	mutex sync.Mutex
	store Store
	conn  net.Conn
	// writeErr is the first error of a write to conn. That write closed
	// conn, so Run returns writeErr in place of the reader's error,
	// which says only that the connection is closed.
	writeErr    error
	running     bool
	subscribers map[*subscriber]struct{}
	// changed is closed and replaced on every change, which wakes each
	// WaitFor to evaluate its condition again.
	changed chan struct{}
	blobs   []blobRequest

	// writing serializes the writes to the connection, so that two
	// messages never interleave on the wire.
	writing sync.Mutex
}

// NewClient returns a client of the server at address, such as
// "indiserver.observatory:7624". It opens no connection until Run.
func NewClient(address string, options ...Option) *Client {
	// net.Dialer enables TCP keep-alive by default. That ends the
	// connection to a server that disappeared without closing it, so
	// Run cannot block forever on a silent socket. INDI has no
	// heartbeat of its own.
	c := &Client{
		address:     address,
		dialer:      &net.Dialer{Timeout: DialTimeout},
		subscribers: map[*subscriber]struct{}{},
		changed:     make(chan struct{}),
	}
	for _, option := range options {
		option(c)
	}
	return c
}

// Dialer opens the connection for each Run. *net.Dialer implements it.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// DialerFunc is a function that implements Dialer.
type DialerFunc func(ctx context.Context, network, address string) (net.Conn, error)

func (f DialerFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return f(ctx, network, address)
}

// Option configures a Client in NewClient.
type Option func(*Client)

// WithDialer makes each Run open its connection through dialer. A test
// passes a dialer that returns one end of an in-memory pipe, so the
// test can run on the fake clock of testing/synctest, which a real
// socket would stop.
func WithDialer(dialer Dialer) Option {
	return func(c *Client) { c.dialer = dialer }
}

// Run dials the server, sends getProperties, and applies the server's
// messages to the store until the connection fails or ctx ends. It
// always returns an error: the reason the connection ended, or the
// error of ctx.
//
// Run opens one connection. The caller decides when to call it again,
// for example when the server's Service has a ready endpoint again,
// instead of on a timer. Each new connection empties the store and
// fills it from the server's new baseline. Every subscriber receives
// Connected when a connection opens and Disconnected when it ends.
func (c *Client) Run(ctx context.Context) error {
	c.mutex.Lock()
	if c.running {
		c.mutex.Unlock()
		return ErrRunning
	}
	c.running = true
	c.mutex.Unlock()
	defer func() {
		c.mutex.Lock()
		c.running = false
		c.mutex.Unlock()
	}()

	conn, err := c.dialer.DialContext(ctx, "tcp", c.address)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	// getProperties must go first. When indiserver receives an
	// enableBLOB that names a device before any getProperties, it
	// treats the client as interested in that device alone and sends
	// nothing from the other devices (ClInfo::crackBLOBHandling and
	// ClInfo::findDevice). A subscriber can call EnableBLOB as soon as it
	// receives Connected, so Run sends getProperties before it sets conn
	// and publishes Connected.
	if err := c.writeTo(conn, getProperties()); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return err
	}

	c.mutex.Lock()
	c.conn, c.writeErr = conn, nil
	c.store.reset(true)
	c.publish(Event{Kind: Connected})
	blobs := append([]blobRequest(nil), c.blobs...)
	c.mutex.Unlock()

	err = c.read(conn, blobs)
	c.mutex.Lock()
	// Run reads writeErr before it closes conn, because its own close
	// can make a write fail too, and that error is not the reason.
	if c.writeErr != nil {
		err = c.writeErr
	}
	c.mutex.Unlock()
	conn.Close()
	if ctx.Err() != nil {
		err = ctx.Err()
	}

	c.mutex.Lock()
	c.conn = nil
	c.store.reset(false)
	c.publish(Event{Kind: Disconnected, Err: err})
	c.mutex.Unlock()
	return err
}

// read sends the BLOB requests, then applies each element that the
// server sends until the stream ends.
func (c *Client) read(conn net.Conn, blobs []blobRequest) error {
	for _, r := range blobs {
		if err := c.writeTo(conn, enableBLOB(r)); err != nil {
			return err
		}
	}
	decoder := xml.NewDecoder(&xmlText{from: bufio.NewReaderSize(conn, 64*1024)})
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("indi: the server closed the connection: %w", err)
			}
			return err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if err := c.receive(conn, decoder, start); err != nil {
			return err
		}
	}
}

// receive reads one top-level element and applies it.
func (c *Client) receive(conn net.Conn, decoder *xml.Decoder, start xml.StartElement) error {
	tag := start.Name.Local
	t, isVector := vectorType(tag)
	switch {
	case isVector, tag == "delProperty", tag == "message", tag == "pingRequest":
	default:
		// Any other element, such as another client's new*Vector, is
		// not addressed to this client.
		return decoder.Skip()
	}
	var e element
	if err := decoder.DecodeElement(&e, &start); err != nil {
		return err
	}
	if tag == "pingRequest" {
		return c.writeTo(conn, pingReply(e.UID))
	}
	if tag == "delProperty" && !hasAttribute(start, "name") {
		e.wholeDevice = true
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if event, ok := c.apply(t, e); ok {
		c.publish(event)
	}
	return nil
}

// apply updates the store for one element and returns the event to
// publish. It returns false for an update of a property that the store
// does not hold, because the protocol tells a client to ignore those.
// The simulators send them: the telescope simulator updates
// TELESCOPE_MOUNT_TYPE before it defines it.
func (c *Client) apply(t Type, e element) (Event, bool) {
	event := Event{Device: e.Device, Property: e.Name, Message: e.Message}
	event.Timestamp, _ = parseTimestamp(e.Timestamp)
	invalid := func(err error) (Event, bool) {
		event.Kind, event.Err = Invalid, err
		return event, true
	}
	tag := e.XMLName.Local
	switch {
	case tag == "message":
		event.Kind, event.Property = Message, ""
	case tag == "delProperty" && e.wholeDevice:
		c.store.removeDevice(e.Device)
		event.Kind = Deleted
	case tag == "delProperty":
		c.store.remove(e.Device, e.Name)
		event.Kind = Deleted
	case tag[:3] == "def":
		p, err := e.definition(t)
		if err != nil {
			return invalid(err)
		}
		c.store.define(p)
		event.Kind = Defined
	default:
		entry := c.store.entry(e.Device, e.Name)
		if entry == nil {
			return Event{}, false
		}
		if entry.property.Type != t {
			return invalid(fmt.Errorf("the server sent %s for %s.%s, which is a %s property", tag, e.Device, e.Name, entry.property.Type))
		}
		p, blobs, err := e.updated(entry.property, c.wantsBLOBs(e.Device, e.Name))
		if err != nil {
			return invalid(err)
		}
		c.store.update(entry, p)
		event.Kind, event.BLOBs = Updated, blobs
	}
	return event, true
}

// hasAttribute reports whether an element has an attribute, even one
// with an empty value. A delProperty with no name attribute deletes the
// whole device, and one with name="" deletes a property named "", which
// no device defines. The receiver simulator sends the second form on
// disconnect, and libindi's client deletes nothing for it.
func hasAttribute(start xml.StartElement, name string) bool {
	for _, a := range start.Attr {
		if a.Name.Local == name {
			return true
		}
	}
	return false
}

// WaitFor waits until condition is true for the store, or until ctx
// ends. It evaluates the condition at once and again after each
// change, with no timer. The condition runs while the client holds its
// lock, so it must only read the Store it receives and must not call
// the Client.
func (c *Client) WaitFor(ctx context.Context, condition func(*Store) bool) error {
	return c.waitFor(ctx, func(s *Store) (bool, error) { return condition(s), nil })
}

// waitFor calls check on the store, at once and after each change,
// until check reports done or returns an error.
func (c *Client) waitFor(ctx context.Context, check func(*Store) (bool, error)) error {
	for {
		c.mutex.Lock()
		done, err := check(&c.store)
		changed := c.changed
		c.mutex.Unlock()
		if done || err != nil {
			return err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Connected reports whether the client has a connection to the server.
func (c *Client) Connected() bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.Connected()
}

// Devices returns the names of the devices that have at least one
// property, sorted.
func (c *Client) Devices() []string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.Devices()
}

// DeviceWithText returns the first device by name whose text property
// has the value in the named member, or "".
func (c *Client) DeviceWithText(property, member, value string) string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.DeviceWithText(property, member, value)
}

// Properties returns a device's properties in the order its driver
// first defined them.
func (c *Client) Properties(device string) []Property {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.Properties(device)
}

// Property returns one property of one device.
func (c *Client) Property(device, name string) (Property, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.Property(device, name)
}

// Revision returns the revision number of a property's last change,
// whether a definition or an update, or 0 when the device does not
// define the property. Each change gets a higher number than every
// earlier change, on this connection and on previous ones, so a caller
// that recorded a revision can tell whether the property has changed
// since.
func (c *Client) Revision(device, name string) uint64 {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if e := c.store.entry(device, name); e != nil {
		return e.updated
	}
	return 0
}

// DefinedAt identifies the driver process behind a property. defined is
// the revision at which the device first defined the property on this
// connection, or 0 when it defines none. A driver that answers a
// getProperties defines its properties again and defined stays the
// same. A driver that restarts gets a higher number, because
// indiserver deletes its device first. connection counts the client's
// connections: a new one reads every definition again, so a higher
// number there does not mean that the driver restarted.
func (c *Client) DefinedAt(device, name string) (defined, connection uint64) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if e := c.store.entry(device, name); e != nil {
		return e.defined, c.store.connection
	}
	return 0, c.store.connection
}

// Sequence returns the number of changes that the store has seen, for a
// comparison with CompletedAt.
func (c *Client) Sequence() uint64 {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.store.sequence
}

// CompletedAt returns the sequence number of the last update that
// completed a change of a switch property, whoever made the change: an
// update to Ok after Busy, or to Ok with other switches On, as when a
// person closes a stopped roof by hand and its end switch reports that.
// What a driver reports when it starts completes nothing. It returns 0
// when no update did.
func (c *Client) CompletedAt(device, name string) uint64 {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if e := c.store.entry(device, name); e != nil {
		return e.completed
	}
	return 0
}

// write sends one message on the current connection, or returns
// ErrNotConnected.
func (c *Client) write(message []byte) error {
	c.mutex.Lock()
	conn := c.conn
	c.mutex.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	return c.writeTo(conn, message)
}

// writeTo writes one message, and closes the connection when the write
// fails. A write that times out can leave part of the message on the
// wire, and the server would read the next message inside it. Closing
// the connection ends Run, and the next Run starts from a new baseline.
// The error wraps ErrDisconnected, so a caller can tell a server that
// stopped reading from a device that refused the change. Run returns the
// first such error of its connection. The caller must not hold mutex.
func (c *Client) writeTo(conn net.Conn, message []byte) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	err := conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if err == nil {
		_, err = conn.Write(message)
	}
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%w: writing to the server: %w", ErrDisconnected, err)
	// writeErr is set before the close, because the close ends the read
	// after which Run looks at writeErr.
	c.mutex.Lock()
	if c.conn == conn && c.writeErr == nil {
		c.writeErr = err
	}
	c.mutex.Unlock()
	conn.Close()
	return err
}
