package main

// The connections to the mixers. Each Mixer has one unit, whose driver
// holds the mixer's only connection, because a mixer serves few clients
// and the apps that people mix with need the other places.

import (
	"cmp"
	"context"
	"maps"
	"net"
	"slices"
	"sync"

	"github.com/liken-sh/liken/studio-operator/behringer"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// dialFunc has the signature of net.Dialer.DialContext. A test passes
// one that connects to its fake mixers.
type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// newDriver returns the driver for the block that the spec has, or nil
// for a spec with no block that this operator knows. A spec can have
// such a block when a newer release wrote the CRD.
func newDriver(spec studio.MixerSpec, dial dialFunc, changed func()) mixer.Driver {
	if spec.Behringer != nil {
		client := behringer.NewClient(spec.Behringer.Address, changed)
		client.Dial = dial
		return client
	}
	return nil
}

// endpoint returns where the driver of a spec connects, and an empty
// string for a spec that has no driver. Two specs with one endpoint reach
// one mixer. A new driver adds a case.
func endpoint(spec studio.MixerSpec) string {
	if spec.Behringer != nil {
		return behringer.Endpoint(spec.Behringer.Address)
	}
	return ""
}

// owners has the name of the Mixer that reads each endpoint.
type owners map[string]string

// connectionOwners gives each endpoint to the oldest Mixer that has it,
// and to the first name among Mixers of one age. Neither changes during
// the life of a Mixer, so the connection doesn't move between passes. Two
// addresses that DNS resolves to one mixer count as two endpoints.
func connectionOwners(mixers []studio.Mixer) owners {
	byAge := slices.Clone(mixers)
	slices.SortFunc(byAge, func(a, b studio.Mixer) int {
		return cmp.Or(a.Metadata.CreationTimestamp.Compare(b.Metadata.CreationTimestamp), cmp.Compare(a.Metadata.Name, b.Metadata.Name))
	})
	found := owners{}
	for _, item := range byAge {
		at := endpoint(item.Spec)
		if _, taken := found[at]; !taken && at != "" {
			found[at] = item.Metadata.Name
		}
	}
	return found
}

// owner returns the name of the Mixer that reads the mixer of a spec.
func (o owners) owner(spec studio.MixerSpec) string { return o[endpoint(spec)] }

// mixerUnit is one running driver.
type mixerUnit struct {
	driver mixer.Driver
	// uid and address are what the driver was started for. A change of
	// either one needs a new driver.
	uid, address string
	cancel       context.CancelFunc
	done         chan struct{}
}

// stop ends the driver and returns when its connection is closed.
func (u *mixerUnit) stop() {
	u.cancel()
	<-u.done
}

// mixerUnits has the running drivers by the name of their Mixer. The
// goroutine that runs the passes starts and stops them, and the watch of
// the Mixers looks them up to send a command.
type mixerUnits struct {
	dial dialFunc
	// changed starts a pass. A driver calls it for each new state.
	changed func()

	// mutex is never held while a driver stops, because that can take a
	// moment, and a command must not wait for another mixer.
	mutex sync.Mutex
	units map[string]*mixerUnit
}

func newMixerUnits(dial dialFunc, changed func()) *mixerUnits {
	return &mixerUnits{dial: dial, changed: changed, units: map[string]*mixerUnit{}}
}

// follow starts a driver for each Mixer that owns its endpoint and has
// no driver. It stops the driver of each Mixer that is gone, has another
// address, or isn't the owner. It waits for the old connection to close
// before it opens a new one, so a mixer never has two.
func (m *mixerUnits) follow(ctx context.Context, mixers []studio.Mixer, owned owners) {
	wanted := map[string]studio.Mixer{}
	for _, item := range mixers {
		if owned.owner(item.Spec) == item.Metadata.Name {
			wanted[item.Metadata.Name] = item
		}
	}
	for name, unit := range m.running() {
		if item, exists := wanted[name]; !exists || item.Metadata.UID != unit.uid || item.Spec.Address() != unit.address {
			m.set(name, nil)
			unit.stop()
		}
	}
	for name, item := range wanted {
		if m.unit(name) != nil {
			continue
		}
		driver := newDriver(item.Spec, m.dial, m.changed)
		if driver == nil {
			continue
		}
		running, cancel := context.WithCancel(ctx)
		unit := &mixerUnit{driver: driver, uid: item.Metadata.UID, address: item.Spec.Address(), cancel: cancel, done: make(chan struct{})}
		go func() {
			defer close(unit.done)
			driver.Run(running)
		}()
		m.set(name, unit)
	}
}

func (m *mixerUnits) running() map[string]*mixerUnit {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return maps.Clone(m.units)
}

func (m *mixerUnits) unit(name string) *mixerUnit {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.units[name]
}

// set keeps the unit of a Mixer, or forgets it when unit is nil.
func (m *mixerUnits) set(name string, unit *mixerUnit) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if unit == nil {
		delete(m.units, name)
		return
	}
	m.units[name] = unit
}

// driver returns the driver that was started for this copy of a Mixer. It
// returns nil when there is none, such as for a Mixer whose new address no
// pass has seen yet.
func (m *mixerUnits) driver(item *studio.Mixer) mixer.Driver {
	unit := m.unit(item.Metadata.Name)
	if unit == nil || unit.uid != item.Metadata.UID || unit.address != item.Spec.Address() {
		return nil
	}
	return unit.driver
}

// state returns what the driver of a Mixer has learned from the mixer at
// this address. It returns the zero State when the driver was started for
// another address, or when there is none.
func (m *mixerUnits) state(name, address string) mixer.State {
	unit := m.unit(name)
	if unit == nil || unit.address != address {
		return mixer.State{}
	}
	return unit.driver.State()
}

func (m *mixerUnits) stopAll() {
	for name, unit := range m.running() {
		m.set(name, nil)
		unit.stop()
	}
}
