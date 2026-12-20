package main

import (
	"context"
	"net"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestSidecarSubscribesBeforeAPlayAndClearsItsReportAtEOF(t *testing.T) {
	t.Setenv(playNamespaceVariable, "media")
	t.Setenv(playNameVariable, "show")
	t.Setenv(playerNameVariable, "studio")
	t.Setenv(podUIDVariable, "pod-1")
	t.Setenv(playerVolumeTopicVariable, "studio/volume")
	t.Setenv(remoteEventsTopicsVariable, "keys/events")
	t.Setenv(remoteFocusTopicsVariable, "keys/focus")
	t.Setenv(topicBaseVariable, "")
	t.Setenv(metricsAddressVariable, "")
	t.Setenv(playClockVariable, "")
	t.Setenv(attemptVariable, "1")
	synctest.Test(t, func(t *testing.T) {
		cmd, err := newCommandSidecar(pipeTarget)
		mustSucceed(t, err)
		broker := podBroker(t, cmd.bus)
		local, mpv := net.Pipe()
		defer mpv.Close()
		done := make(chan struct{})
		go func() {
			defer close(done)
			cmd.runSidecar(nil, func(context.Context, string) (net.Conn, error) { return local, nil })
		}()
		skipObserves(t, readAsync(mpv))
		got := []string{waitForString(t, broker.subs), waitForString(t, broker.subs), waitForString(t, broker.subs), waitForString(t, broker.subs)}
		slices.Sort(got)
		want := []string{"keys/events", "keys/focus", "studio/volume", playCommandsTopic(defaultTopicBase, "media", "show")}
		slices.Sort(want)
		mustMatchAll(t, got, want)
		online := waitForPublish(t, broker.pubs)
		mustMatch(t, string(online.payload), string(playAvailability(availabilityOnline, "pod-1")))
		broker.forward("keys/events", []byte("{"))
		broker.forward("keys/focus", []byte("studio"))
		synctest.Wait()
		mustSucceed(t, mpv.Close())
		clear := waitForPublish(t, broker.pubs)
		mustMatch(t, clear.topic, playStatusTopic(defaultTopicBase, "media", "show"))
		mustMatch(t, clear.retained, true)
		mustMatch(t, len(clear.payload), 0)
		offline := waitForPublish(t, broker.pubs)
		mustMatch(t, offline.topic, online.topic)
		mustMatch(t, string(offline.payload), string(playAvailability(availabilityOffline, "pod-1")))
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("command stayed up after EOF")
		}
	})
}

func TestCommandDoesNotJoinTheBrokerWithAnInvalidAttempt(t *testing.T) {
	t.Setenv(metricsAddressVariable, "")
	t.Setenv(attemptVariable, "zero")
	cmd, err := newCommandSidecar(pipeTarget)
	mustFail(t, err)
	mustMatch(t, cmd == nil, true)
}

func TestBlocksServeObservesTheLocalSocketAndStopsWithIt(t *testing.T) {
	t.Setenv(mpvSocketVariable, "local.sock")
	synctest.Test(t, func(t *testing.T) {
		local, mpv := net.Pipe()
		defer mpv.Close()
		done := make(chan struct{})
		go func() {
			defer close(done)
			serveBlocks(t.Context(), func(_ context.Context, path string) (net.Conn, error) {
				mustMatch(t, path, "local.sock")
				return local, nil
			})
		}()
		skipObserves(t, readAsync(mpv))
		mustSucceed(t, mpv.Close())
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("block server stayed up after EOF")
		}
	})
}

func TestCommandStartupWithNoSocket(t *testing.T) {
	t.Setenv(mpvSocketVariable, "")
	dial := func(_ context.Context, path string) (net.Conn, error) {
		mustMatch(t, path, mpvSocketPath)
		return nil, context.DeadlineExceeded
	}
	serveBlocks(t.Context(), dial)
	cmd := &commander{}
	cmd.report(t.Context(), dial)
	mustMatch(t, cmd.haveReport, false)
}

func TestCommandStartupWithAClosedSocket(t *testing.T) {
	local, mpv := net.Pipe()
	defer local.Close()
	mustSucceed(t, mpv.Close())
	cmd := &commander{}
	cmd.drive(t.Context(), local, func(playReport) error { t.Error("unexpected report"); return nil })
	mustMatch(t, cmd.haveReport, false)
}
