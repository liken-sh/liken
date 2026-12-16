package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	registrationGrace    = time.Minute
	registrationInterval = 20 * time.Second
	registrationMisses   = 3

	// If BlueZ changes its UUIDs without sending PropertiesChanged,
	// no signal reports the lost registration until another adapter
	// or profile changes.
	registrationResync = 5 * time.Minute
)

// The claim delivers a unix:path address (bluetooth-operator/cdi.go).
// Dial the socket ourselves so a bus stuck in Auth or Hello cannot
// keep the supervisor from reaping WirePlumber.
func dialMediaBus(ctx context.Context) (net.Conn, error) {
	path, ok := strings.CutPrefix(os.Getenv(busAddressVariable), "unix:path=")
	if !ok {
		return nil, fmt.Errorf("%s must name the media bus with unix:path=", busAddressVariable)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", path)
}

type registrationWatch struct {
	dial      func(context.Context) (net.Conn, error)
	firstMiss time.Time
	retry     time.Duration
}

// A new child has one minute to register. Count the three checks at
// 20, 40 and 60 seconds so a child that never registers gets the full
// minute. Once registration succeeds, a loss counts immediately.
func registrationLost(ctx context.Context, dial func(context.Context) (net.Conn, error)) bool {
	w := registrationWatch{
		dial:      dial,
		firstMiss: time.Now().Add(registrationGrace - (registrationMisses-1)*registrationInterval),
	}
	for {
		err := w.confirmLoss(ctx)
		if ctx.Err() != nil {
			return false
		}
		if err == nil {
			return true
		}
		if w.retry == 0 {
			w.retry = busRetryDelay
			fmt.Fprintf(os.Stderr, "watching WirePlumber's registration: %v, reconnecting in %s\n", err, w.retry)
		} else {
			w.retry = min(w.retry*2, registrationInterval)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(w.retry):
		}
	}
}

// confirmLoss returns nil only after three fresh misses. Each
// connection belongs to one subscription, so a reconnect drops every
// match rule and every observation of the previous BlueZ owner.
func (w *registrationWatch) confirmLoss(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	setup, stop := context.WithTimeout(ctx, probeBusTimeout)
	defer stop()
	socket, err := w.dial(setup)
	if err != nil {
		return err
	}
	defer socket.Close()
	signals := registrationSignals{changed: make(chan struct{}, 1), ownerChanged: cancel}
	conn, err := dbus.NewConn(socket, dbus.WithContext(ctx), dbus.WithSignalHandler(signals))
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := setup.Deadline()
	if err := socket.SetDeadline(deadline); err != nil {
		return err
	}
	if err := conn.Auth(nil); err != nil {
		return err
	}
	if err := conn.Hello(); err != nil {
		return err
	}
	if err := subscribeRegistration(setup, conn); err != nil {
		return err
	}
	stop()
	return w.observe(socket, conn, signals.changed)
}

func (w *registrationWatch) observe(socket net.Conn, conn *dbus.Conn, changed <-chan struct{}) error {
	var misses int
	var next time.Time
	for {
		started := time.Now()
		if err := socket.SetDeadline(started.Add(probeBusTimeout)); err != nil {
			return err
		}
		objects, err := readRegistration(conn.Context(), conn)
		if err != nil {
			return err
		}
		if err := socket.SetDeadline(time.Time{}); err != nil {
			return err
		}
		if err := conn.Context().Err(); err != nil {
			return err
		}
		if w.retry != 0 {
			w.retry = 0
			fmt.Println("reconnected to the Bluetooth media bus and read the adapter profiles")
		}
		adapters, registered := endpointsFrom(objects)
		now := time.Now()
		switch {
		case registered || adapters == 0:
			if registered {
				w.firstMiss = time.Time{}
			}
			misses = 0
			next = now.Add(registrationResync)
		case started.Before(w.firstMiss):
			next = w.firstMiss
		case misses == 0 || !started.Before(next):
			// A burst can reveal a recovery immediately, but another
			// miss counts only after a full confirmation interval.
			misses++
			if misses == registrationMisses {
				// BlueZ may have signaled a recovery while returning
				// this snapshot. Take one fresh look. More signals
				// must not put off a restart indefinitely.
				select {
				case <-changed:
					continue
				default:
				}
			}
			if misses >= registrationMisses {
				return nil
			}
			next = now.Add(registrationInterval)
		}
		select {
		case <-conn.Context().Done():
			return fmt.Errorf("the bus closed or bluetoothd changed owner")
		case <-changed:
		case <-time.After(time.Until(next)):
		}
	}
}

const (
	busInterface        = "org.freedesktop.DBus"
	managerInterface    = busInterface + ".ObjectManager"
	propertiesInterface = busInterface + ".Properties"
)

func subscribeRegistration(ctx context.Context, conn *dbus.Conn) error {
	properties := func(iface string) []dbus.MatchOption {
		return []dbus.MatchOption{
			dbus.WithMatchSender(bluezService), dbus.WithMatchInterface(propertiesInterface),
			dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, iface),
		}
	}
	for _, options := range [][]dbus.MatchOption{
		{
			dbus.WithMatchSender(busInterface), dbus.WithMatchInterface(busInterface),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, bluezService),
		},
		{dbus.WithMatchSender(bluezService), dbus.WithMatchInterface(managerInterface)},
		properties(adapterInterface), properties(mediaInterface),
	} {
		if err := conn.AddMatchSignalContext(ctx, options...); err != nil {
			return err
		}
	}
	return nil
}

// godbus delivers signals and method replies in order. Invalidate the
// subscription here so an owner change during GetManagedObjects also
// discards a reply that would have counted as a third miss.
type registrationSignals struct {
	changed      chan struct{}
	ownerChanged context.CancelFunc
}

func (s registrationSignals) DeliverSignal(iface, member string, signal *dbus.Signal) {
	body := signal.Body
	switch iface + "." + member {
	case busInterface + ".NameOwnerChanged":
		if len(body) == 3 && body[0] == bluezService {
			s.ownerChanged()
		}
		return
	case managerInterface + ".InterfacesAdded":
		if len(body) != 2 {
			return
		}
		added, _ := body[1].(map[string]map[string]dbus.Variant)
		if added[adapterInterface] == nil && added[mediaInterface] == nil {
			return
		}
	case managerInterface + ".InterfacesRemoved":
		if len(body) != 2 {
			return
		}
		removed, _ := body[1].([]string)
		if !slices.Contains(removed, adapterInterface) && !slices.Contains(removed, mediaInterface) {
			return
		}
	case propertiesInterface + ".PropertiesChanged":
		if len(body) != 3 {
			return
		}
		var key string
		switch body[0] {
		case adapterInterface:
			key = "UUIDs"
		case mediaInterface:
			key = "SupportedUUIDs"
		default:
			return
		}
		changed, _ := body[1].(map[string]dbus.Variant)
		invalidated, _ := body[2].([]string)
		if _, ok := changed[key]; !ok && !slices.Contains(invalidated, key) {
			return
		}
	default:
		return
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
}
