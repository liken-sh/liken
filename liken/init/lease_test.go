package main

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

type leaseHost struct {
	*supervisorWorld
	kernel               *netKernel
	resolv               string
	renewal, rebind      time.Time
	renewals, rebindings chan *nclient4.Lease
	acquisitions         chan *nclient4.Lease
	networkReady         chan struct{}
}

func startLeaseHost(t *testing.T) *leaseHost {
	t.Helper()
	return startHostWithLease(t, labLease(t))
}

func startHostWithLease(t *testing.T, lease *nclient4.Lease) *leaseHost {
	t.Helper()
	h := &leaseHost{
		supervisorWorld: startSupervisor(t),
		resolv:          useResolvConf(t),
		kernel:          useNetKernel(t, netLoopback(), netCard("eth0", 3)),
		renewals:        make(chan *nclient4.Lease, 1),
		rebindings:      make(chan *nclient4.Lease, 1),
		acquisitions:    make(chan *nclient4.Lease, 1),
		networkReady:    make(chan struct{}, 1),
	}
	useFakeDHCP(t, lease, nil)
	conns, _, err := bringUpNetwork(machine.NetworkSpec{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.state.conns = conns
	h.state.clusterDoc.Spec.Network.NodeCIDR = "192.168.1.0/24"
	requestLease = func(string) (*nclient4.Lease, error) {
		select {
		case next := <-h.acquisitions:
			return next, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}
	orig := sendLeaseRequest
	t.Cleanup(func() { sendLeaseRequest = orig })
	sendLeaseRequest = func(ctx context.Context, c *connection, dest *net.UDPAddr, request *dhcpv4.DHCPv4) (*dhcpv4.DHCPv4, error) {
		if request.MessageType() != dhcpv4.MessageTypeRequest || !request.ClientIPAddr.Equal(c.addr.IP) || request.ServerIdentifier() != nil {
			t.Errorf("unexpected DHCP request %v", request)
		}
		replies := h.renewals
		if dest.IP.Equal(net.IPv4bcast) {
			replies = h.rebindings
			h.rebind = time.Now()
		} else {
			if !dest.IP.Equal(c.server) {
				t.Errorf("renew sent to %v", dest)
			}
			h.renewal = time.Now()
		}
		select {
		case reply := <-replies:
			return reply.ACK, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- watchRadios(conns, nil, nil, h.state.tree, h.state.clusterDoc, h.networkChanges, h.networkReady)(t.Context())
	}()
	t.Cleanup(func() { <-done })
	synctest.Wait()
	return h
}

func TestDHCPRenewalAcrossAK3sExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := startLeaseHost(t)
		h.renewals <- labLease(t)
		start := time.Now()
		h.k3s(t, 0).end()
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		if !h.renewal.Equal(start.Add(30*time.Minute)) || h.starts() != 2 {
			t.Fatalf("renewal at %s, k3s started %d times", h.renewal, h.starts())
		}
		if got := h.factFile(t, "network/leaseExpires"); got != start.Add(90*time.Minute).UTC().Format(time.RFC3339) {
			t.Fatalf("expiry %s", got)
		}
		if h.kernel.valid != 3600 || len(h.kernel.addrs) != 2 || len(h.kernel.routes) != 1 {
			t.Errorf("kernel after renewal %+v", h.kernel)
		}
	})
}

func TestDHCPRenewalWithTheSameNetworkKeepsTheClockQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := startLeaseHost(t)
		h.renewals <- labLease(t)
		start := time.Now()
		time.Sleep(30 * time.Minute)
		synctest.Wait()

		if got, want := h.state.conns[0].leaseExpires, start.Add(90*time.Minute); !got.Equal(want) {
			t.Errorf("the supervisor has lease expiry %s, want %s", got, want)
		}
		select {
		case <-h.networkReady:
			t.Error("a renewal with the same address, gateway and DNS woke the boot clock")
		default:
		}
	})
}

func TestDHCPRebindingChangesNodeIP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := startLeaseHost(t)
		start := time.Now()

		reply := labLease(t)
		reply.ACK.YourIPAddr = net.ParseIP("192.168.1.30")
		reply.ACK.UpdateOption(dhcpv4.OptServerIdentifier(net.ParseIP("192.168.1.2")))
		reply.ACK.UpdateOption(dhcpv4.OptRouter(net.ParseIP("192.168.1.2")))
		reply.ACK.UpdateOption(dhcpv4.OptDNS(net.ParseIP("192.168.1.2")))
		h.rebindings <- reply
		time.Sleep(52*time.Minute + 30*time.Second)
		synctest.Wait()
		if !h.rebind.Equal(start.Add(52*time.Minute + 30*time.Second)) {
			t.Fatalf("rebinding at %s", h.rebind)
		}
		if got := h.factFile(t, "network/interfaces/eth0/address"); got != "192.168.1.30/24" {
			t.Errorf("address %q", got)
		}
		if got := readFile(t, h.resolv); got != "nameserver 192.168.1.2\n" {
			t.Errorf("resolver %q", got)
		}
		select {
		case <-h.networkReady:
		default:
			t.Error("the new address did not wake the boot clock")
		}
		if h.starts() != 2 || len(h.bootConfigs) != 1 || h.state.conns[0].addr.IP.String() != "192.168.1.30" {
			t.Errorf("k3s did not follow the rebind")
		}
		if len(h.kernel.deleted) != 2 || len(h.kernel.routes) != 2 || h.kernel.routes[1] != "eth0 via 192.168.1.2" {
			t.Errorf("kernel after rebind %+v", h.kernel)
		}
	})
}

func TestLeaseExpiresWithoutAnAPI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := startLeaseHost(t)

		time.Sleep(time.Hour + time.Second)
		synctest.Wait()
		if len(h.kernel.deleted) != 2 || h.kernel.deleted[0] != "192.168.1.1" || h.kernel.deleted[1] != "192.168.1.20/24" {
			t.Fatalf("deleted %v", h.kernel.deleted)
		}
		if got := h.factFile(t, "network/interfaces/eth0/address"); got != "" {
			t.Errorf("expired address %q", got)
		}
		if got := readFile(t, h.resolv); got != "" {
			t.Errorf("expired DNS %q", got)
		}
		if len(h.k3s(t, 0).received()) == 0 || h.starts() != 1 {
			t.Fatalf("expected k3s to wait for the network")
		}
		h.acquisitions <- labLease(t)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if h.starts() != 2 || h.factFile(t, "network/interfaces/eth0/address") != "192.168.1.20/24" {
			t.Fatalf("failed to reacquire lease locally")
		}
	})
}

func TestChangedAddressRetriesWritingK3sSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := startLeaseHost(t)
		write := h.state.writeBootConfig
		tries := 0
		h.state.writeBootConfig = func(doc *cluster.Cluster, m *machine.Machine, conns []*connection) (api.Role, error) {
			tries++
			if tries == 1 {
				return "", unix.ENOSPC
			}
			return write(doc, m, conns)
		}
		reply := labLease(t)
		reply.ACK.YourIPAddr = net.ParseIP("192.168.1.30")
		h.renewals <- reply
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		if len(h.k3s(t, 0).received()) == 0 || h.starts() != 1 {
			t.Fatalf("k3s should wait for settings")
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if tries != 2 || h.starts() != 2 {
			t.Fatalf("after recovery, %d writes and %d starts", tries, h.starts())
		}
	})
}

func TestAnotherPortsLeaseDoesNotRestartAKnownNodeIP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.state.clusterDoc.Spec.Network.NodeCIDR = "192.168.1.0/24"
		node := addressed("eth0", "192.168.1.20/24")
		w.state.conns = []*connection{node, addressed("eth1", "10.1.1.1/24")}
		w.networkChanges <- []*connection{node, addressed("eth1", "10.1.1.2/24")}
		synctest.Wait()
		if w.starts() != 1 || w.state.conns[1].addr.IP.String() != "10.1.1.2" {
			t.Fatal("expected a fresh snapshot with the same child")
		}
	})
}

func TestReturningAddressRepairsAnInterruptedSettingsWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		before := []*connection{addressed("eth0", "192.168.1.20/24")}
		w.state.conns = before
		write := w.state.writeBootConfig
		w.state.writeBootConfig = func(*cluster.Cluster, *machine.Machine, []*connection) (api.Role, error) {
			return "", unix.ENOSPC
		}
		w.networkChanges <- []*connection{addressed("eth0", "192.168.1.30/24")}
		synctest.Wait()
		w.state.writeBootConfig = write
		w.networkChanges <- before
		synctest.Wait()
		if len(w.bootConfigs) != 1 || w.starts() != 2 {
			t.Fatalf("the returning address got %d settings writes and %d child starts", len(w.bootConfigs), w.starts())
		}
	})
}

func TestAddressChangesDuringASlowStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.state.conns = []*connection{addressed("eth0", "192.168.1.20/24")}
		child := w.k3s(t, 0)
		child.hang()
		w.networkChanges <- []*connection{addressed("eth0", "192.168.1.30/24")}
		synctest.Wait()
		w.networkChanges <- []*connection{addressed("eth0", "192.168.1.40/24")}
		child.end()
		synctest.Wait()
		if w.starts() != 2 || w.state.conns[0].addr.IP.String() != "192.168.1.40" {
			t.Fatalf("got %d starts and %v, want one replacement with the latest IP", w.starts(), w.state.conns[0].addr)
		}
	})
}

func TestAStuckNetworkRestartClearsWaitingAtReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.state.conns = []*connection{addressed("eth0", "192.168.1.20/24")}
		child := w.k3s(t, 0)
		child.hang()
		w.networkChanges <- []*connection{addressed("eth0", "192.168.1.30/24")}
		time.Sleep(k3sStopGrace + k3sKillDeadline + time.Second)
		synctest.Wait()
		child.end()
		synctest.Wait()
		w.sendReady(w.k3s(t, 1).pid())
		synctest.Wait()
		if got := w.restartState(t).State; got != machine.K3sRestartReady {
			t.Fatalf("after readiness, state %s", got)
		}
	})
}

func TestServerDeadlinesAndRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := labLease(t)
		lease.ACK.UpdateOption(dhcpv4.OptRenewTimeValue(time.Minute))
		lease.ACK.UpdateOption(dhcpv4.OptRebindingTimeValue(2 * time.Minute))
		h := startHostWithLease(t, lease)
		nak := labLease(t)
		nak.ACK.UpdateOption(dhcpv4.OptMessageType(dhcpv4.MessageTypeNak))
		h.rebindings <- nak
		start := time.Now()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !h.renewal.Equal(start.Add(time.Minute)) || !h.rebind.Equal(start.Add(2*time.Minute)) {
			t.Fatalf("renew %s, rebind %s", h.renewal, h.rebind)
		}
		if len(h.kernel.deleted) != 2 || len(h.k3s(t, 0).received()) == 0 {
			t.Fatal("the NAK did not retire the address")
		}
	})
}
