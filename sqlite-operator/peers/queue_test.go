package peers

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestFullQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.agent(0), w.agent(1)
		a.cfg.QueueBytes = 16
		blocked := make(chan struct{})
		b.cfg.Message = func(ctx context.Context, node string, body []byte) {
			b.events <- string(body)
			select {
			case <-ctx.Done():
			case <-blocked:
			}
		}
		a.start(t)
		b.start(t)
		receive(t, a.events)
		receive(t, b.events)
		synctest.Wait()
		a.Send("n1", Message{Body: []byte("first")})
		equal(t, receive(t, b.events), "first")
		a.Send("n1", Message{Body: []byte("second")})
		synctest.Wait()
		equal(t, a.Send("n1", Message{Body: []byte("queued")}), true)
		equal(t, a.Send("n1", Message{Body: []byte("overflow")}), false)
		equal(t, a.Send("n1", Message{Flow: "other", Body: []byte("other")}), true)
		close(blocked)
		equal(t, receive(t, b.events), "second")
		equal(t, receive(t, b.events), "queued")
		equal(t, receive(t, b.events), "other")
		synctest.Wait()
		equal(t, a.Send("n1", Message{Body: []byte("after")}), true)
		equal(t, receive(t, b.events), "after")
		equal(t, len(a.events), 0)
	})
}

func TestSmallMessagePassesFill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.start(t)
		// Queue both lanes before a route exists.
		a.Send("n1", Message{Body: []byte("batch"), Bulk: true})
		a.Send("n1", Message{Body: []byte("marker"), Bulk: true})
		a.Send("n1", Message{Body: []byte("edit")})
		a.Send("n1", Message{Body: []byte("receipt")})
		b := w.agent(1)
		b.start(t)
		equal(t, receive(t, b.events), "n0 hello n0")
		equal(t, receive(t, b.events), "n0 edit")
		equal(t, receive(t, b.events), "n0 batch")
		equal(t, receive(t, b.events), "n0 receipt")
		equal(t, receive(t, b.events), "n0 marker")
	})
}

func TestAGreetingGoesBeforeEverything(t *testing.T) {
	var q queue
	for _, m := range []Message{{Body: []byte("edit")}, {Body: []byte("batch"), Bulk: true}, {Body: []byte("more")}, {Body: []byte("greeting"), First: true}} {
		q.add(m)
	}
	for _, want := range []string{"greeting", "edit", "batch", "more"} {
		equal(t, string(q.take()), want)
	}
	equal(t, q.bytes, 0)
}

func TestTheQueueIsBoundedWhileDisconnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.cfg.QueueBytes = 10
		a.start(t)
		equal(t, a.Send("n1", Message{Body: []byte("a")}), true)
		synctest.Wait()
		equal(t, a.queued("n1"), 6)
		equal(t, a.Send("n1", Message{Body: []byte("b")}), false)
		equal(t, a.Send("n1", Message{Flow: "other", Body: []byte("too big")}), false)
		synctest.Wait()
		equal(t, a.queued("n1"), 6)
		equal(t, len(a.events), 0)
	})
}
