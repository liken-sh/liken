package main

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/beevik/ntp"
)

// querySources queries each declared source in turn and returns the first
// valid reply.
func querySources(ctx context.Context, sources []string) (*timeSync, error) {
	var lastErr error
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		measured, err := queryTimeSource(ctx, source)
		if err == nil {
			return measured, nil
		}
		lastErr = fmt.Errorf("%s: %w", source, err)
	}
	return nil, lastErr
}

func queryTimeSource(ctx context.Context, source string) (*timeSync, error) {
	var address net.IP
	var stop func() bool
	dial := func(local, remote string) (net.Conn, error) {
		// Name resolution uses the remaining boot budget. The SNTP
		// reply timeout starts after dialing, so DNS can use another
		// configured resolver if the first one does not answer.
		conn, err := dialTimeSource(ctx, local, remote)
		if err != nil {
			return nil, err
		}
		// The SNTP library sets its own read deadline after dialing.
		// Close the socket to end that read when the boot budget expires
		// or the network changes.
		stop = context.AfterFunc(ctx, func() { conn.Close() })
		if udp, ok := conn.RemoteAddr().(*net.UDPAddr); ok {
			address = udp.IP
		}
		return conn, nil
	}
	response, err := ntp.QueryWithOptions(source, ntp.QueryOptions{Dialer: dial})
	if stop != nil {
		stop()
	}
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		err = response.Validate()
	}
	if err != nil {
		return nil, err
	}
	return &timeSync{
		source:  source,
		address: address,
		stratum: int(response.Stratum),
		offset:  response.ClockOffset,
		delay:   response.RTT,
		at:      time.Now(),
	}, nil
}

func dialUDP(ctx context.Context, localAddress, remoteAddress string) (net.Conn, error) {
	dialer := net.Dialer{}
	if localAddress != "" {
		// Init never sets QueryOptions.LocalAddress. If a caller
		// supplies one, the library requires a literal IP.
		localIP := net.ParseIP(localAddress)
		if localIP == nil {
			return nil, fmt.Errorf("invalid local NTP address %q", localAddress)
		}
		dialer.LocalAddr = &net.UDPAddr{IP: localIP}
	}
	return dialer.DialContext(ctx, "udp", remoteAddress)
}

// Tests replace network exchanges and syscalls that require PID 1's
// privileges. Only tests assign to these variables.
var (
	queryTimeSources  = querySources
	dialTimeSource    = dialUDP
	setSystemClock    = clockSettime
	slewSystemClock   = slewClock
	pendingSlew       = readPendingSlew
	saveHardwareClock = writeRTC
)
