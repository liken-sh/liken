package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

type binding struct {
	link netlink.Link
	spec machine.InterfaceSpec
	ack  *dhcpv4.DHCPv4
}

var (
	addrReplace      = netlink.AddrReplace
	addrDel          = netlink.AddrDel
	routeDel         = netlink.RouteDel
	sendLeaseRequest = exchangeLease
)

func hasLease(conns []*connection) bool {
	for _, c := range conns {
		if c.lease != nil {
			return true
		}
	}
	return false
}

// The kernel also expires the address. A lease can end while boot is
// waiting for a different interface, before the network watch starts.
func applyLease(link netlink.Link, lease *nclient4.Lease, ifc machine.InterfaceSpec) (*connection, error) {
	return installLease(&binding{link, ifc, lease.ACK}, nil)
}

func installLease(b *binding, old *connection) (*connection, error) {
	ack := b.ack
	lifetime := ack.IPAddressLeaseTime(0)
	if lifetime <= 0 || ack.YourIPAddr.To4() == nil || ack.YourIPAddr.IsUnspecified() || ack.SubnetMask() == nil || ack.ServerIdentifier() == nil {
		return nil, fmt.Errorf("incomplete DHCP ACK on %s", b.link.Attrs().Name)
	}
	c := &connection{
		ifname: b.link.Attrs().Name, mac: b.link.Attrs().HardwareAddr,
		addr:   &net.IPNet{IP: ack.YourIPAddr, Mask: ack.SubnetMask()},
		method: machine.MethodDHCP, nameservers: ack.DNS(), leaseTime: lifetime,
		leaseExpires: time.Now().Add(lifetime), server: ack.ServerIdentifier(), lease: b,
	}
	for _, raw := range b.spec.Nameservers {
		if ns := net.ParseIP(raw); ns != nil {
			c.nameservers = append(c.nameservers, ns)
		}
	}
	if routers := ack.Router(); len(routers) > 0 {
		c.gateway = routers[0]
	}
	add := addrAdd
	unchanged := old != nil && old.addr.String() == c.addr.String() && old.gateway.Equal(c.gateway)
	if unchanged {
		add = addrReplace
	} else if old != nil {
		withdrawLease(old)
	}
	seconds := int(lifetime / time.Second)
	if err := add(b.link, &netlink.Addr{IPNet: c.addr, ValidLft: seconds, PreferedLft: seconds}); err != nil {
		return nil, fmt.Errorf("assigning %s: %w", c.addr, err)
	}
	if c.gateway != nil && !unchanged {
		if err := routeAdd(c.defaultRoute()); err != nil {
			removeAddress(c)
			return nil, fmt.Errorf("default route via %s: %w", c.gateway, err)
		}
	}
	return c, nil
}

func (c *connection) defaultRoute() *netlink.Route {
	return &netlink.Route{LinkIndex: c.lease.link.Attrs().Index, Gw: c.gateway}
}

func withdrawLease(c *connection) {
	if c.gateway != nil {
		if err := routeDel(c.defaultRoute()); err != nil && !errors.Is(err, unix.ESRCH) {
			fmt.Fprintf(os.Stderr, "liken: removing route via %s: %v\n", c.gateway, err)
		}
	}
	removeAddress(c)
}

func removeAddress(c *connection) {
	if err := addrDel(c.lease.link, &netlink.Addr{IPNet: c.addr}); err != nil && !errors.Is(err, unix.EADDRNOTAVAIL) {
		fmt.Fprintf(os.Stderr, "liken: removing %s: %v\n", c.addr, err)
	}
}

// Renew by unicast. At T2, accept an ACK or NAK from any server.
// nclient4.Renew always filters by the original offer's server.
func renewLease(ctx context.Context, c *connection, broadcast bool) (*dhcpv4.DHCPv4, error) {
	request, err := dhcpv4.NewWithContext(ctx,
		dhcpv4.WithMessageType(dhcpv4.MessageTypeRequest),
		dhcpv4.WithHwAddr(c.mac), dhcpv4.WithClientIP(c.addr.IP),
		dhcpv4.WithRequestedOptions(dhcpv4.OptionSubnetMask, dhcpv4.OptionRouter, dhcpv4.OptionDomainNameServer))
	if err != nil {
		return nil, err
	}
	dest := nclient4.DefaultServers
	if !broadcast {
		dest = &net.UDPAddr{IP: c.server, Port: nclient4.ServerPort}
	}
	ack, err := sendLeaseRequest(ctx, c, dest, request)
	if err != nil {
		return nil, err
	}
	if ack.MessageType() == dhcpv4.MessageTypeNak {
		return nil, &nclient4.ErrNak{Nak: ack}
	}
	return ack, nil
}

func exchangeLease(ctx context.Context, c *connection, dest *net.UDPAddr, request *dhcpv4.DHCPv4) (*dhcpv4.DHCPv4, error) {
	matches := nclient4.IsMessageType(dhcpv4.MessageTypeAck, dhcpv4.MessageTypeNak)
	var options []nclient4.ClientOpt
	if !dest.IP.Equal(net.IPv4bcast) {
		options = append(options, nclient4.WithUnicast(&net.UDPAddr{IP: c.addr.IP, Port: nclient4.ClientPort}))
		matches = nclient4.IsAll(matches, nclient4.IsCorrectServer(c.server))
	}
	client, err := nclient4.New(c.ifname, options...)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.SendAndRead(ctx, dest, request, matches)
}

// RFC 2131 section 4.4.5 gives T1 and T2 and the retry intervals.
// Bound each exchange by the next transition even when the DHCP
// client's own retries would outlast the lease.
func refreshLease(ctx context.Context, c *connection) *connection {
	life := c.leaseTime
	t1, t2 := c.lease.ack.IPAddressRenewalTime(life/2), c.lease.ack.IPAddressRebindingTime(life/8*7)
	if t1 <= 0 || t1 >= t2 || t2 >= life {
		t1, t2 = life/2, life/8*7
	}
	start := c.leaseExpires.Add(-life)
	next := start.Add(t1)
	for sleepUnlessCancelled(ctx, time.Until(next)) && ctx.Err() == nil && time.Now().Before(c.leaseExpires) {
		deadline := start.Add(t2)
		broadcast := !time.Now().Before(deadline)
		if broadcast {
			deadline = c.leaseExpires
		}
		attempt, cancel := context.WithDeadline(ctx, deadline)
		reply, err := renewLease(attempt, c, broadcast)
		cancel()
		if err == nil && time.Now().Before(c.leaseExpires) {
			updated, err := installLease(&binding{c.lease.link, c.lease.spec, reply}, c)
			if err == nil {
				return updated
			}
			fmt.Fprintf(os.Stderr, "liken: renewing DHCP on %s: %v\n", c.ifname, err)
			break
		}
		var nak *nclient4.ErrNak
		if errors.As(err, &nak) {
			break
		}
		left := time.Until(deadline)
		next = time.Now().Add(min(left, max(time.Minute, left/2)))
	}
	if ctx.Err() == nil {
		withdrawLease(c)
	}
	return &connection{ifname: c.ifname, mac: c.mac, method: machine.MethodDHCP}
}

// Each interface has its own deadlines. Only the watch publishes
// snapshots, so a radio event cannot overwrite another port's lease.
func keepLease(ctx context.Context, c *connection, updates chan<- *connection) {
	b := c.lease
	for ctx.Err() == nil {
		if c.addr != nil {
			c = refreshLease(ctx, c)
		} else {
			next, err := addressInterface(b.link, b.spec)
			if err != nil {
				fmt.Fprintf(os.Stderr, "liken: acquiring DHCP on %s: %v\n", c.ifname, err)
				if !sleepUnlessCancelled(ctx, 10*time.Second) {
					return
				}
				continue
			}
			c = next
		}
		select {
		case updates <- c:
		case <-ctx.Done():
			return
		}
	}
}
