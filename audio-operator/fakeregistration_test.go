package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"
)

// registrationBus speaks the subset of the D-Bus protocol used by the
// supervisor. Each dial has its own connection, like a replacement bus.
type registrationBus struct {
	t          *testing.T
	socket     net.Conn
	mu         sync.Mutex
	objects    map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	matches    []string
	reads      int
	dials      int
	stall      string
	duringRead []bool
	cancel     context.CancelFunc
	done       chan struct{}
	lost       bool
	serving    sync.WaitGroup
}

func watchRadio(t *testing.T, registered bool) *registrationBus {
	bus := &registrationBus{t: t}
	bus.register(registered)
	bus.start()
	return bus
}

func (bus *registrationBus) start() {
	t := bus.t
	ctx, cancel := context.WithCancel(t.Context())
	bus.cancel = cancel
	bus.done = make(chan struct{})
	go func() {
		defer close(bus.done)
		bus.lost = registrationLost(ctx, bus.dial)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-bus.done:
			bus.serving.Wait()
		case <-time.After(testTimeout):
			t.Fatal("the registration watch did not stop")
		}
	})
	synctest.Wait()
}

func (b *registrationBus) register(on bool) {
	hosted := []string{a2dpSourceUUID}
	var advertised []string
	if on {
		advertised = hosted
	}
	b.publish(managedObjects(advertised, hosted))
}

func (b *registrationBus) publish(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects = objects
}

func (b *registrationBus) pause(method string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stall = method
}

func (b *registrationBus) dial(context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	b.socket = server
	b.dials++
	b.matches = nil
	b.serving.Go(func() { b.serve(server) })
	return client, nil
}

func (b *registrationBus) serve(socket net.Conn) {
	defer socket.Close()
	in := bufio.NewReader(socket)
	for _, answer := range []string{"REJECTED EXTERNAL\r\n", "OK 12345678901234567890123456789012\r\n", ""} {
		if _, err := in.ReadString('\n'); err != nil {
			return
		}
		if answer != "" {
			if _, err := io.WriteString(socket, answer); err != nil {
				return
			}
		}
	}
	for {
		call, err := dbus.DecodeMessage(in)
		if err != nil {
			return
		}
		member := call.Headers[dbus.FieldMember].Value().(string)
		b.mu.Lock()
		stall, objects := b.stall, b.objects
		b.mu.Unlock()
		if member == stall {
			continue
		}
		reply := dbus.Message{Type: dbus.TypeMethodReply, Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
		}}
		switch member {
		case "Hello":
			reply.Body = []any{":1.4"}
		case "AddMatch":
			b.matches = append(b.matches, call.Body[0].(string))
		case "GetManagedObjects":
			b.reads++
			reply.Body = []any{objects}
			if len(b.matches) < 4 {
				b.t.Error("read BlueZ before installing all subscriptions")
			}
			b.changeBeforeReply(socket)
		default:
			b.t.Errorf("unexpected D-Bus method %s", member)
			return
		}
		reply.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(reply.Body...))
		if err := reply.EncodeTo(socket, binary.LittleEndian); err != nil {
			return
		}
	}
}

func writeSignal(socket net.Conn, iface, member string, body ...any) error {
	signal := dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldPath:      dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci0")),
		dbus.FieldInterface: dbus.MakeVariant(iface),
		dbus.FieldMember:    dbus.MakeVariant(member),
		dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(body...)),
		dbus.FieldSender:    dbus.MakeVariant("org.freedesktop.DBus"),
	}, Body: body}
	return signal.EncodeTo(socket, binary.LittleEndian)
}

func (b *registrationBus) emit(iface, member string, body ...any) {
	b.t.Helper()
	if err := writeSignal(b.socket, iface, member, body...); err != nil {
		b.t.Fatalf("sending %s: %v", member, err)
	}
	synctest.Wait()
}

func (b *registrationBus) changed() {
	b.emit(propertiesInterface, "PropertiesChanged", adapterInterface, map[string]dbus.Variant{}, []string{"UUIDs"})
}

func (b *registrationBus) after(wait time.Duration, lost bool) {
	b.t.Helper()
	time.Sleep(wait)
	synctest.Wait()
	select {
	case <-b.done:
		if !lost || !b.lost {
			b.t.Fatalf("the watch stopped after %s with loss=%v, want loss=%v", wait, b.lost, lost)
		}
	default:
		if lost {
			b.t.Fatalf("the watch still runs after %s, want it to report a lost registration", wait)
		}
	}
}

// Change the registration after BlueZ took the snapshot but before
// it returned the snapshot to the watcher.
func (b *registrationBus) changeDuringReads(signals []bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.duringRead = signals
}

func (b *registrationBus) changeBeforeReply(socket net.Conn) {
	b.mu.Lock()
	if len(b.duringRead) == 0 {
		b.mu.Unlock()
		return
	}
	on := b.duringRead[0]
	b.duringRead = b.duringRead[1:]
	b.mu.Unlock()
	b.register(on)
	err := writeSignal(socket, propertiesInterface, "PropertiesChanged",
		adapterInterface, map[string]dbus.Variant{}, []string{"UUIDs"})
	if err != nil {
		b.t.Error(err)
	}
}
