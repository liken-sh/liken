package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestPublishableKeepsOnlyBindableEvents(t *testing.T) {
	cases := []struct {
		name  string
		event inputEvent
		want  bool
	}{
		{
			name:  "a button press",
			event: inputEvent{Type: evKey, Code: 0x130, Value: 1},
			want:  true,
		},
		{
			name:  "a button release",
			event: inputEvent{Type: evKey, Code: 0x130, Value: 0},
			want:  true,
		},
		{
			name:  "a hat axis",
			event: inputEvent{Type: evAbs, Code: 0x11, Value: -1},
			want:  true,
		},
		{
			name:  "an analog stick",
			event: inputEvent{Type: evAbs, Code: 0x00, Value: 128},
			want:  false,
		},
		{
			name:  "a sync frame",
			event: inputEvent{Type: 0x00, Code: 0x00, Value: 0},
			want:  false,
		},
		{
			name:  "a misc event",
			event: inputEvent{Type: 0x04, Code: 0x04, Value: 589825},
			want:  false,
		},
	}

	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			mustMatch(t, publishable(each.event), each.want)
		})
	}
}

// testReader returns a reader connected to a fake broker. Call it in a
// synctest bubble, so waiting for a publish uses the fake clock.
func testReader(t *testing.T) (*reader, *fakeBroker) {
	t.Helper()
	bus, brokers, connected := startBus(t, 1, nil, nil)
	waitForConnect(t, connected)
	return &reader{
		bus:               bus,
		eventsTopic:       remoteEventsTopic(defaultTopicBase, "house", "sofa"),
		availabilityTopic: remoteAvailabilityTopic(defaultTopicBase, "house", "sofa"),
		codesTopic:        remoteCodesTopic(defaultTopicBase, "house", "sofa"),
		keysTopic:         remoteKeysTopic(defaultTopicBase, "house", "sofa"),
		repeatCtx:         t.Context(),
		keys:              keyState{table: baseKeys},
	}, brokers[0]
}

// The operator's report of unbound codes survives a broker restart only
// when the reader publishes its codes again on reconnect.
func TestTheReaderRepublishesItsRetainedStateOnConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, broker := testReader(t)
		r.publishCodes(remoteCodes{Keys: []uint16{0x130}})
		waitForPublish(t, broker.pubs)

		r.onConnect(r.bus)

		availability := waitForPublish(t, broker.pubs)
		mustMatch(t, availability.topic, remoteAvailabilityTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(availability.payload), availabilityOnline)
		mustMatch(t, availability.retained, true)

		codes := waitForPublish(t, broker.pubs)
		mustMatch(t, codes.topic, remoteCodesTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(codes.payload), `{"keys":[304]}`)
		mustMatch(t, codes.retained, true)
	})
}

func TestTheDeclaredCodesAreTheUnionOverTheKeptNodes(t *testing.T) {
	nodes := []openNode{
		{
			keys: bitmapOf(keyBitmapBytes, 0x131, 0x130),
			axes: bitmapOf(absBitmapBytes, 0x11),
		},
		{
			keys: bitmapOf(keyBitmapBytes, 0x130, 0x14a),
			axes: bitmapOf(absBitmapBytes, 0x00, 0x10),
		},
	}

	codes := declaredCodes(nodes)

	mustMatchAll(t, codes.Keys, []uint16{0x130, 0x131, 0x14a})
	mustMatchAll(t, codes.Axes, []uint16{0x10, 0x11})
}

func TestTheReaderLogsAScanOnlyWhenItsLinesChange(t *testing.T) {
	var log bytes.Buffer
	r := &reader{log: &log}

	r.logScan([]string{"event3 \"pad\" keep: 2 key codes, no hat axes"})
	first := log.String()
	r.logScan([]string{"event3 \"pad\" keep: 2 key codes, no hat axes"})
	mustMatch(t, log.String(), first)

	r.logScan([]string{"event4 \"pad\" reject: no key codes, no hat axes"})
	mustMatch(t, strings.Contains(log.String(), "event4"), true)
	mustMatch(t, strings.HasPrefix(first, "remote: event3"), true)
}

func TestTheReaderPublishesTheDeclaredCodesRetained(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, broker := testReader(t)

		r.publishCodes(remoteCodes{Keys: []uint16{0x130}, Axes: []uint16{0x10}})

		published := waitForPublish(t, broker.pubs)
		mustMatch(t, published.topic, remoteCodesTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, published.retained, true)
		mustMatch(t, string(published.payload), `{"keys":[304],"axes":[16]}`)

		r.onConnect(r.bus)
		waitForPublish(t, broker.pubs)
		again := waitForPublish(t, broker.pubs)
		mustMatch(t, again.topic, remoteCodesTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(again.payload), `{"keys":[304],"axes":[16]}`)

		r.clearCodes()
		cleared := waitForPublish(t, broker.pubs)
		mustMatch(t, cleared.topic, remoteCodesTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, len(cleared.payload), 0)
		mustMatch(t, cleared.retained, true)
	})
}

func TestADiscoveringReaderLogsEachEventAndPublishesItAnyway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, broker := testReader(t)
		r.discovery = true
		var log bytes.Buffer
		r.log = &log

		read, write, err := os.Pipe()
		mustSucceed(t, err)
		_, err = write.Write(eventBytes(inputEvent{Type: evKey, Code: 0x130, Value: 1}))
		mustSucceed(t, err)
		mustSucceed(t, write.Close())

		r.readAndPublish(context.Background(), []openNode{
			{file: read, path: "/dev/input/event3", name: "Wireless Controller"},
		})

		published := waitForPublish(t, broker.pubs)
		mustMatch(t, published.topic, remoteEventsTopic(defaultTopicBase, "house", "sofa"))
		mustMatch(t, string(published.payload), `{"key":"KEY_ENTER","value":1}`)

		written := log.String()
		for _, want := range []string{
			`event3 "Wireless Controller"`, "EV_KEY (1)", "BTN_SOUTH (304)", "press (1)",
			"- press: BTN_SOUTH", "key: " + keymapKeyHint,
		} {
			mustMatch(t, strings.Contains(written, want), true)
		}
	})
}

func TestAnOrdinaryReaderLogsThePressItPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, broker := testReader(t)
		var log logBuffer
		r.log = &log

		read, write, err := os.Pipe()
		mustSucceed(t, err)
		_, err = write.Write(eventBytes(inputEvent{Type: evKey, Code: 0x130, Value: 1}))
		mustSucceed(t, err)
		mustSucceed(t, write.Close())

		r.readAndPublish(context.Background(), []openNode{
			{file: read, path: "/dev/input/event3", name: "Wireless Controller"},
		})

		waitForPublish(t, broker.pubs)
		mustLogOnce(t, &log, `remote: event3 "Wireless Controller": BTN_SOUTH (304) pressed, published KEY_ENTER to `+
			remoteEventsTopic(defaultTopicBase, "house", "sofa"))
	})
}

func TestTheReaderLogsAControllerConnectingAndLeaving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, broker := testReader(t)
		var log logBuffer
		r.log = &log

		read, write, err := os.Pipe()
		mustSucceed(t, err)
		mustSucceed(t, write.Close())

		r.serve(context.Background(), []openNode{{
			file: read, path: "/dev/input/event3", name: "Wireless Controller",
			keys: bitmapOf(keyBitmapBytes, 0x130, 0x131),
		}})

		waitForPublish(t, broker.pubs)
		mustMatchAll(t, log.lines(), []string{
			`remote: controller connected on event3 "Wireless Controller": 2 key codes, no hat axes`,
			`remote: controller disconnected from event3 "Wireless Controller": its input nodes closed`,
		})
	})
}

// A stopping pod writes no disconnect line, because the controller did
// not leave.
func TestAStoppingPodLogsNoDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _ := testReader(t)
		var log logBuffer
		r.log = &log
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		read, write, err := os.Pipe()
		mustSucceed(t, err)
		defer write.Close()

		r.serve(ctx, []openNode{{file: read, path: "/dev/input/event3", name: "pad"}})

		mustLogOnce(t, &log, "remote: controller connected on event3")
	})
}

// The kubelet stops a Remote's pod with SIGTERM, and the reader then
// closes its nodes to end their reads. An event node is a character
// device that the reader opens with open(2), and a read(2) of a blocking
// descriptor does not end when another thread closes it. The reader then
// waited for the next press, or for the kubelet's SIGKILL at the end of
// the grace period. This test runs outside a synctest bubble, because a
// goroutine in read(2) is not durably blocked, and a bubble's clock would
// not move.
func TestAStoppingReaderEndsTheReadOfANodeOpenedBlocking(t *testing.T) {
	r, broker := testReader(t)
	r.log = io.Discard
	var pipe [2]int
	mustSucceed(t, syscall.Pipe2(pipe[:], syscall.O_CLOEXEC))
	read := nodeFile(pipe[0], "/dev/input/event3")
	write := os.NewFile(uintptr(pipe[1]), "pipe")
	t.Cleanup(func() { write.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.readAndPublish(ctx, []openNode{{file: read, path: "/dev/input/event3", name: "pad"}})
	}()
	// The published press shows that the reader read the node, and is
	// in its next read.
	_, err := write.Write(eventBytes(inputEvent{Type: evKey, Code: 0x130, Value: 1}))
	mustSucceed(t, err)
	waitForPublish(t, broker.pubs)

	cancel()

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the reader still read the node 5 s after its context ended")
	}
}
