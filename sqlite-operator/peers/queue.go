package peers

import "bytes"

// Message is a single frame. Bulk selects the independent fill lane. Flow
// names what the queue limit counts for, so a database with much to send
// takes no room from another one.
type Message struct {
	Flow string
	Body []byte
	Bulk bool
	// First goes before everything that waits, in both lanes. The owner uses
	// it for what it says about itself.
	First bool
}

type queue struct {
	first       []queued
	edits, bulk []queued
	bytes       int
	flows       map[string]int
	preferBulk  bool
}

type queued struct {
	flow string
	body []byte
}

func (q *queue) add(msg Message) {
	lane := &q.edits
	if msg.Bulk {
		lane = &q.bulk
	}
	if msg.First {
		lane = &q.first
	}
	*lane = append(*lane, queued{msg.Flow, bytes.Clone(msg.Body)})
	if q.flows == nil {
		q.flows = map[string]int{}
	}
	q.flows[msg.Flow] += header + len(msg.Body)
	q.bytes += header + len(msg.Body)
}

// Alternate only when both lanes have work, so neither can starve.
func (q *queue) take() []byte {
	lane := &q.edits
	bulk := len(q.edits) == 0 || q.preferBulk && len(q.bulk) > 0
	if bulk {
		lane = &q.bulk
	}
	if len(q.first) > 0 {
		lane = &q.first
	} else {
		q.preferBulk = !bulk
	}
	next := (*lane)[0]
	(*lane)[0] = queued{}
	*lane = (*lane)[1:]
	size := header + len(next.body)
	q.bytes -= size
	if q.flows[next.flow] -= size; q.flows[next.flow] == 0 {
		delete(q.flows, next.flow)
	}
	return next.body
}

// Send returns false for a nonmember, self, shutdown, an oversized message
// or a full flow. The stream goes on without the message, and the other
// flows notice nothing. So the owner of the flow must handle the gap before
// it sends anything that depends on the message.
func (m *Mesh) Send(node string, msg Message) bool {
	p := m.lookup(node)
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return false
	}
	if len(msg.Body) > MaxBody || len(msg.Body) > m.cfg.QueueBytes-p.q.flows[msg.Flow]-header {
		return false
	}
	p.q.add(msg)
	signal(p.report)
	signal(p.wake)
	return true
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
