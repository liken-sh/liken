// Command indi-shim connects indiserver to an INDI driver that runs in
// another pod.
//
// indiserver starts each driver as a child process and speaks INDI
// with it over the child's stdin and stdout. It starts the child with
// execlp and no arguments, so a driver in another pod needs a local
// program that stands in for it. Each device is a symbolic link to
// this one binary, named for the address of the device pod's Service,
// such as /run/indi/drivers/ccd.observatory:7625, and indiserver
// starts the link. The shim reads the address from its own name,
// connects, and copies bytes in both directions.
//
// In the server's pod, the shim also runs indiserver, and makes the
// links and starts and stops the drivers on the running server:
//
//	indi-shim serve <drivers file> <links dir> <fifo> <indiserver> [arg...]
//
// serve.go gives the design.
//
// The shim exits when either side closes, and indiserver restarts it.
// indiserver then does what a restarted driver needs: it sends
// delProperty for the device to every client, and getProperties to
// the new driver. So the shim parses no INDI message and keeps no
// state.
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// While the device pod is not up, its Service refuses the connection.
// The shim tries again after retryInterval. Without the wait, a shim
// whose pod is down would exit at once, indiserver would restart it at
// once, and the two would loop as fast as the CPU allows. After
// giveUpAfter the shim exits, and each such exit spends one of
// indiserver's restarts (-r), which never refill. At one exit a minute,
// a server started with -r 2147483647 runs out after about 4,000
// years.
const (
	retryInterval = time.Second
	giveUpAfter   = time.Minute
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		if len(os.Args) < 6 {
			fmt.Fprintln(os.Stderr, "usage: indi-shim serve <drivers file> <links dir> <fifo> <indiserver> [arg...]")
			os.Exit(2)
		}
		// The shim is process 1 of the server's container. The kernel
		// ignores a signal that process 1 does not handle, so the shim
		// handles SIGTERM, and the context's end kills indiserver.
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		self, err := os.Executable()
		if err == nil {
			err = serve(ctx, serveConfig{
				self: self, drivers: os.Args[2], links: os.Args[3], fifo: os.Args[4],
				server: os.Args[5:], output: os.Stderr,
			})
		}
		if ctx.Err() != nil {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	address, err := target(os.Args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	conn, err := dial(address, retryInterval, giveUpAfter)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	relay(os.Stdin, os.Stdout, conn)
}

// target reads the device's address from the name the shim runs
// under.
func target(argv0 string) (string, error) {
	name := filepath.Base(argv0)
	host, port, err := net.SplitHostPort(name)
	if err != nil || host == "" || port == "" {
		return "", fmt.Errorf("indi-shim runs as a link named host:port for the device it connects to, not as %q", name)
	}
	return name, nil
}

// silenceLimit is how long the machine of the device's pod can be silent
// before the connection to it ends. A machine that loses power or its
// network closes no connection, and INDI has no heartbeat, so without a
// limit the server goes on showing a device that is gone.
//
// Keep-alive probes find a silent machine while nothing waits to be
// sent. While a command waits for its acknowledgment the kernel sends no
// probe, and TCP_USER_TIMEOUT limits that wait. The kernel answers both
// for a driver that is busy. The shim writes only the server's messages
// to the connection. A camera's frames come the other way, and each
// packet that arrives starts the limit again, so a frame can take as
// long as it needs. The probes must add up to the limit, because the
// kernel compares it with the silence only when a probe is due.
//
// The package deadpeer of observatory-operator sets the same options and
// explains them. The shim can't import it: that operator depends on
// these images, and a pinned component depends only on pinned ones. So
// a change to the times there needs the same change here.
const (
	silenceLimit = 25 * time.Second
	probeAfter   = 10 * time.Second
	probeEvery   = 5 * time.Second
	probes       = int((silenceLimit - probeAfter) / probeEvery)
)

// tcpUserTimeout is TCP_USER_TIMEOUT of linux/tcp.h. The syscall package
// defines it only for some architectures, and amd64 is not one of them.
const tcpUserTimeout = 0x12

func limitUnacknowledged(_, _ string, conn syscall.RawConn) error {
	var failed error
	err := conn.Control(func(fd uintptr) {
		failed = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout, int(silenceLimit.Milliseconds()))
	})
	if err != nil {
		return err
	}
	return failed
}

// dial connects to the device, and tries again every interval until
// the deadline.
func dial(address string, interval, deadline time.Duration) (net.Conn, error) {
	dialer := net.Dialer{
		Timeout: interval,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable: true, Idle: probeAfter, Interval: probeEvery, Count: probes,
		},
		Control: limitUnacknowledged,
	}
	end := time.Now().Add(deadline)
	for {
		conn, err := dialer.Dial("tcp", address)
		if err == nil {
			return conn, nil
		}
		if time.Now().Add(interval).After(end) {
			time.Sleep(time.Until(end))
			return nil, fmt.Errorf("no device answered at %s for %v: %w", address, deadline, err)
		}
		time.Sleep(interval)
	}
}

// relay copies the server's messages to the device and the device's
// messages to the server, and returns when either side closes.
func relay(fromServer io.Reader, toServer io.Writer, device net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(device, fromServer)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(toServer, device)
		done <- struct{}{}
	}()
	<-done
	device.Close()
}
