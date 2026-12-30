package sequencer

import (
	"encoding/binary"
	"os"
	"slices"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

const ownClient = 128

// fakeRouter answers the ioctls the way seq_clientmgr.c and seq_ports.c
// do, for the calls that this package makes.
type fakeRouter struct {
	version int32

	mu          sync.Mutex
	clients     []clientInfo
	ports       []portInfo
	connections []Connection

	// refuse has the error of a new subscription to a destination.
	refuse map[Address]error
	// deliver, when set, answers each event in place of the router.
	deliver func(event) error

	pool   clientPool
	sent   []event
	writes [][]byte
	reads  chan read
	once   sync.Once
}

type read struct {
	events []event
	raw    []byte
	err    error
}

func newRouter() *fakeRouter {
	r := &fakeRouter{version: protocolVersion, refuse: map[Address]error{}, reads: make(chan read)}
	r.addClient(clientInfo{client: 0, kind: clientTypeKernel, card: NoCard}, "System",
		fakePort{0, "Timer", CapRead | CapWrite | CapSubsRead, 0},
		fakePort{1, "Announce", CapRead | CapSubsRead, 0})
	r.addClient(clientInfo{client: ownClient, kind: clientTypeUser, card: NoCard}, "Client-128")
	return r
}

type fakePort struct {
	number     uint8
	name       string
	capability Capability
	kind       PortType
}

func (r *fakeRouter) addClient(info clientInfo, name string, ports ...fakePort) {
	copy(info.name[:], name)
	r.clients = append(r.clients, info)
	for _, p := range ports {
		port := portInfo{address: Address{uint8(info.client), p.number}, capability: uint32(p.capability), kind: uint32(p.kind)}
		copy(port.name[:], p.name)
		r.ports = append(r.ports, port)
	}
}

func (r *fakeRouter) join(t *testing.T) *Sequencer {
	t.Helper()
	s, err := join(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func (r *fakeRouter) port(a Address) *portInfo {
	for i := range r.ports {
		if r.ports[i].address == a {
			return &r.ports[i]
		}
	}
	return nil
}

func (r *fakeRouter) ioctl(request uint32, argument unsafe.Pointer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch request {
	case ioctlProtocolVersion:
		*(*int32)(argument) = r.version
	case ioctlClientID:
		*(*int32)(argument) = ownClient
	case ioctlGetClientInfo:
		*(*clientInfo)(argument) = *r.client(ownClient)
	case ioctlSetClientInfo:
		*r.client(ownClient) = *(*clientInfo)(argument)
	case ioctlCreatePort:
		p := (*portInfo)(argument)
		for r.port(p.address) != nil {
			p.address.Port++
		}
		r.ports = append(r.ports, *p)
	case ioctlSetClientPool:
		r.pool = *(*clientPool)(argument)
	case ioctlQueryNextClient:
		return r.nextClient((*clientInfo)(argument))
	case ioctlQueryNextPort:
		return r.nextPort((*portInfo)(argument))
	case ioctlQuerySubs:
		return r.querySubs((*querySubs)(argument))
	case ioctlSubscribe:
		return r.connect((*portSubscribe)(argument))
	case ioctlUnsubscribe:
		return r.disconnect((*portSubscribe)(argument))
	case ioctlGetSubscription:
		p := (*portSubscribe)(argument)
		if !slices.Contains(r.connections, Connection{p.sender, p.destination}) {
			return unix.ENOENT
		}
	default:
		return unix.ENOTTY
	}
	return nil
}

func (r *fakeRouter) client(number int32) *clientInfo {
	for i := range r.clients {
		if r.clients[i].client == number {
			return &r.clients[i]
		}
	}
	return nil
}

func (r *fakeRouter) nextClient(info *clientInfo) error {
	for number := info.client + 1; number < 192; number++ {
		if c := r.client(number); c != nil {
			*info = *c
			return nil
		}
	}
	return unix.ENOENT
}

func (r *fakeRouter) nextPort(info *portInfo) error {
	info.address.Port++
	for number := int(info.address.Port); number < 255; number++ {
		if p := r.port(Address{info.address.Client, uint8(number)}); p != nil {
			*info = *p
			return nil
		}
	}
	return unix.ENOENT
}

func (r *fakeRouter) querySubs(query *querySubs) error {
	index := query.index
	for _, c := range r.connections {
		if c.From != query.root {
			continue
		}
		if index == 0 {
			query.address = c.To
			return nil
		}
		index--
	}
	return unix.ENOENT
}

func (r *fakeRouter) connect(p *portSubscribe) error {
	if r.port(p.sender) == nil || r.port(p.destination) == nil {
		return unix.EINVAL
	}
	c := Connection{p.sender, p.destination}
	if slices.Contains(r.connections, c) {
		return unix.EBUSY
	}
	if err := r.refuse[p.destination]; err != nil {
		return err
	}
	r.connections = append(r.connections, c)
	return nil
}

func (r *fakeRouter) disconnect(p *portSubscribe) error {
	if r.port(p.sender) == nil || r.port(p.destination) == nil {
		return unix.ENXIO
	}
	i := slices.Index(r.connections, Connection{p.sender, p.destination})
	if i < 0 {
		return unix.ENOENT
	}
	r.connections = slices.Delete(r.connections, i, i+1)
	return nil
}

func (r *fakeRouter) write(buffer []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, slices.Clone(buffer))
	written := 0
	for len(buffer) >= eventSize {
		size := eventSize
		if buffer[1]&12 == 4 {
			size += int(binary.NativeEndian.Uint32(buffer[16:]))
			if size > len(buffer) {
				return written, unix.EINVAL
			}
		}
		if err := r.accept(decodeEvent(buffer)); err != nil {
			if written > 0 {
				return written, nil
			}
			return 0, err
		}
		written += size
		buffer = buffer[size:]
	}
	return written, nil
}

// accept refuses an event for a hardware port that nothing has opened,
// as event_process_midi does.
func (r *fakeRouter) accept(e event) error {
	if r.deliver != nil {
		if err := r.deliver(e); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(r.connections, func(c Connection) bool { return c.To == e.destination }) {
		return unix.ENODEV
	}
	r.sent = append(r.sent, e)
	return nil
}

func (r *fakeRouter) read(buffer []byte) (int, error) {
	next, open := <-r.reads
	if !open {
		return 0, os.ErrClosed
	}
	bytes := next.raw
	for _, e := range next.events {
		bytes = e.append(bytes)
	}
	return copy(buffer, bytes), next.err
}

func (r *fakeRouter) close() error {
	r.once.Do(func() { close(r.reads) })
	return nil
}
