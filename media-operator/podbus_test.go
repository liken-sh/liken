package main

import (
	"context"
	"net"
	"testing"
)

// podBroker accepts one MQTT session from a role configured by its pod.
func podBroker(t *testing.T, bus *Bus) *fakeBroker {
	t.Helper()
	near, far := net.Pipe()
	t.Cleanup(func() { near.Close(); far.Close() })
	bus.dial = func(context.Context, *busTarget) (net.Conn, error) { return near, nil }
	return newFakeBroker(far)
}
