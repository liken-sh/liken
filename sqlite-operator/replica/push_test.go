package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func TestAnEditReachesEveryCopy(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(7))
	l.wake("a")
	l.deliver()
	l.want(1, 7, "a", "b", "c")
}

// pushes takes the pushes for a peer off the network.
func (l *lab) pushes(to string) (pushes []replica.Push) {
	var rest []sent
	for _, s := range l.sent {
		if p, ok := s.Body.(replica.Push); ok && s.to == to {
			pushes = append(pushes, p)
			continue
		}
		rest = append(rest, s)
	}
	l.sent = rest
	return pushes
}

func TestOnlyThePushThatReadToTheEndHasItsCounter(t *testing.T) {
	l := newLab(t, "a", "b")
	for id := range int64(3) {
		l.write("a", id, blob(60_000))
	}
	l.wake("a")
	pushes := l.pushes("b")
	if len(pushes) != 2 {
		t.Fatalf("got %d pushes, want 2", len(pushes))
	}
	if pushes[0].Through != 0 || pushes[1].Through != 3 {
		t.Errorf("the pushes go through %d and %d, want 0 and 3", pushes[0].Through, pushes[1].Through)
	}
}

func TestAPeerThatDoesNotAnswerGetsNoMorePushesThanItsWindow(t *testing.T) {
	l := newLab(t, "a", "b")
	sentBytes := 0
	for id := range int64(100) {
		l.write("a", id, blob(60_000))
		l.wake("a")
		for _, p := range l.pushes("b") {
			sentBytes += 60_000 * len(p.Rows)
		}
	}
	if sentBytes == 0 || sentBytes > 3<<19 {
		t.Errorf("%d bytes left with no receipt, want some and at most 1.5 MiB", sentBytes)
	}
}

func TestAComparisonBringsWhatASlowPeerMissed(t *testing.T) {
	for name, stop := range map[string]func(*lab){
		"no answer in time": func(l *lab) { l.tick(30_000) },
		"a dropped message": func(l *lab) { l.take("a")(l.nodes["a"].copy.Overflowed(l.now, "b")) },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			l.wake("a")
			l.pushes("b")
			stop(l)
			l.write("a", 2, value(2))
			l.wake("a")
			l.tick(5_000)
			l.deliver()
			l.want(1, 1, "b")
			l.want(2, 2, "b")
		})
	}
}

func TestAPeerWithADroppedMessageGetsNoPushBeforeTheComparison(t *testing.T) {
	l := newLab(t, "a", "b")
	l.take("a")(l.nodes["a"].copy.Overflowed(l.now, "b"))
	l.write("a", 1, value(1))
	l.wake("a")
	if n := len(l.pushes("b")); n != 0 {
		t.Errorf("the peer got %d pushes, want none", n)
	}
}

func TestReceiptsCountOnlyOnTheirLinkAndFromTheirSession(t *testing.T) {
	for name, between := range map[string]func(*lab){
		"another link": func(l *lab) {
			l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
		},
		"the peer lost its disk": func(l *lab) {
			disk := newLab(l.t, "b").nodes["b"].disk
			l.nodes["b"].disk = disk
			l.start("b")
			l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			l.wait("a", 1, 0)
			l.deliverOne() // the push
			receipts := l.sent
			between(l)
			l.sent = receipts
			l.deliver()
			if n := len(l.nodes["a"].answers); n != 0 {
				t.Errorf("a receipt from before gave the program its answer")
			}
		})
	}
}

func TestARowOverTheLimitStaysAndAnAlertNamesIt(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, blob(replica.MaxRow))
	l.write("a", 2, value(2))
	l.wake("a")
	l.deliver()
	l.want(1, -1, "b")
	l.want(2, 2, "b")
	if got := l.nodes["a"].alerts; len(got) == 0 || got[0] != replica.AlertTooLarge {
		t.Errorf("got the alerts %v, want %v", got, replica.AlertTooLarge)
	}
}

func TestARowOfOneMebibyteReachesEveryCopy(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, blob(1<<20))
	l.wake("a")
	l.deliver()
	l.want(1, 1<<20, "b")
	if l.largest > replica.MaxMessage {
		t.Errorf("a message has %d bytes, want at most %d", l.largest, replica.MaxMessage)
	}
}

func TestACopyWithNothingToDoHasNoDeadline(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(1_000) // the seal
	l.deliver()
	l.tick(2_000) // the announcement
	l.deliver()
	if at := l.nodes["a"].copy.Deadline(); at != 0 {
		t.Errorf("the next tick is due %d ms from now, want none", at-l.now)
	}
}

func TestAPeerWithAnotherProtocolIsRefused(t *testing.T) {
	l := newLab(t, "a", "b")
	_, err := l.nodes["a"].copy.Receive(l.now, "b", replica.Message{Session: 1, Body: replica.Hello{Protocol: replica.Protocol + 1}})
	if err != replica.ErrProtocol {
		t.Errorf("got error %v, want %v", err, replica.ErrProtocol)
	}
}
