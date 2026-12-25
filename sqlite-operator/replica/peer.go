package replica

// peer is what this copy knows about another one.
//
// Its credit answers one question: through which counter does the peer have
// every local edit? Two things can give credit. A comparison proves it for
// everything through the counter at its begin. After that, an unbroken stream
// of pushes with receipts extends it. A stream breaks when the peer refuses a
// row, or when messages might be lost. Then only a new comparison counts.
type peer struct {
	name      string
	durable   bool
	connected bool

	// token names the link, and session the life of the peer that answered on
	// it. Another session on one link means that the peer restarted, maybe
	// without its disk.
	token   uint64
	session uint64
	pinned  bool

	confirmed int64 // the peer has every local edit through here
	lostHeld  int   // and every record of createdLost before this position
	lacks     foreign

	// site is the one in the last message that the peer sent, siteOf the session of
	// that message, and heard its number.
	site   int64
	siteOf uint64
	heard  uint64

	stream     int // numbers the streams
	based      int // the stream that a finished comparison reaches
	through    int64
	streamLost int
	cursor     int64 // the counter through which rows were read for the stream
	lostCursor int
	chunks     []chunk
	extra      *extra // the one under way for the programs that wait
	paused     bool   // no pushes until the next comparison starts

	compare *comparison
	again   bool // another comparison was asked for
	stale   bool // a comparison is needed
	begun   int64
	tries   int // the comparisons that began since a complete one, on this link

	unknown int // rows of this peer that this copy left out, since a comparison

	progress int64 // when the peer last answered, or was first asked
}

// chunk is a push without a receipt.
type chunk struct {
	id      uint64
	sent    int64
	stream  int         // or zero
	compare *comparison // for the rows that a comparison sends
	bytes   int
	rows    []named
	wire    int64 // the Through of the push
	last    bool  // the read found no more rows, so the chunk has a credit:
	upto    int64 // what the peer has when this chunk and all before it arrived
	lostTo  int
	acked   bool
	lost    bool // a later push has its receipt already
	refused bool
	omitted bool // a row could not leave the node
}

// named is a row and the stamp of one version of it.
type named struct {
	key  Key
	gone []toldEdits // what the program must hear of when the row loses
}

const (
	// chunkBytes is the size of a message, unless one row is larger.
	chunkBytes = 128<<10 - 4<<10
	// windowBytes is what a peer can leave without a receipt. The queue of a
	// peer has 4 MiB, and one more row of 1 MiB can follow.
	windowBytes = 1 << 20
	windowCount = 16
)

// fits reports whether another item of n bytes goes into the chunk.
func (ch *chunk) fits(n int) bool { return ch.bytes == 0 || ch.bytes+n <= chunkBytes }

func (p *peer) room() bool {
	bytes := 0
	for _, ch := range p.chunks {
		bytes += ch.bytes
	}
	return len(p.chunks) < windowCount && bytes < windowBytes
}

// waiting reports whether the peer owes an answer.
func (p *peer) waiting() bool {
	return p.connected && (len(p.chunks) > 0 || p.extra != nil || p.compare != nil)
}

// overdueAt is when a peer that owes an answer is late. Each answer gives it more
// time for the others, because a link can be slow, but one question or one push
// that got lost must not wait for as long as others arrive.
func (p *peer) overdueAt() int64 {
	at := p.progress + answerWithin
	if p.compare != nil && p.compare.request != 0 {
		at = min(at, p.compare.asked+mostAnswerWithin)
	}
	if len(p.chunks) > 0 {
		at = min(at, p.chunks[0].sent+mostAnswerWithin)
	}
	if p.extra != nil {
		at = min(at, p.extra.sent+mostAnswerWithin)
	}
	return at
}

func (p *peer) disconnect() {
	p.connected = false
	p.chunks, p.extra, p.compare = nil, nil, nil
}

// pause drops what is under way. The rows that the peer might miss are not
// kept in memory: a comparison finds them later.
func (p *peer) pause() {
	p.chunks, p.extra, p.compare = nil, nil, nil
	p.breakStream()
	p.paused, p.stale = true, true
}

func (p *peer) breakStream() {
	p.stream++
	p.through, p.streamLost = 0, 0
}

// retryAt is when a stale peer gets its next comparison. A peer can lack a table
// for hours, and each comparison sends it the same rows again.
func (p *peer) retryAt() int64 {
	return p.begun + retryAfter<<min(max(p.tries-1, 0), mostDoubled)
}

// longBacklog is how many counters a push can be behind at the start of a
// link. A comparison sends the rows of a longer one, and only once.
const longBacklog = 1000

func (c *Copy) connect(p *peer) error {
	p.disconnect()
	c.links++
	p.connected, p.pinned, p.paused, p.tries = true, false, false, 0
	p.token = c.session + c.links
	p.progress = c.now
	if p.based == p.stream {
		p.cursor, p.lostCursor = p.confirmed, p.lostHeld
	} else {
		p.breakStream()
		p.cursor, p.lostCursor = max(p.confirmed, c.held), c.created.first
	}
	if c.seen.Seq-p.cursor > longBacklog {
		p.pause()
	}
	c.send(p, Hello{Protocol: Protocol})
	return c.startCompare(p)
}

func (c *Copy) send(p *peer, body Body) {
	c.out.Sends = append(c.out.Sends, Send{Peer: p.name, Message: c.message(p.token, body)})
}

// reply answers a message with the token that it came with.
func (c *Copy) reply(p *peer, to Message, body Body) {
	_, receipt := body.(Receipt)
	c.out.Sends = append(c.out.Sends, Send{Peer: p.name, Bulk: !receipt, Message: c.message(to.Token, body)})
}

func (c *Copy) message(token uint64, body Body) Message {
	c.sent++
	return Message{Session: c.session, Number: c.sent, Site: c.site, Token: token, Body: body}
}

func (c *Copy) receive(p *peer, m Message) error {
	if err := c.hear(p, m); err != nil {
		return err
	}
	switch body := m.Body.(type) {
	case Hello:
		if p.session != m.Session {
			return c.restarted(p)
		}
		return nil
	case Push:
		return c.receivePush(p, m, body)
	case Announce:
		return c.announced(p, m, body)
	case AskRoot:
		return c.tellRoot(p, m, body)
	case AskLeaves:
		return c.tellLeaves(p, m, body)
	case AskVersions:
		return c.tellVersions(p, m, body)
	case AskRows:
		return c.tellRows(p, m, body)
	case AskLost:
		return c.tellLost(p, m, body)
	}
	if !p.connected || m.Token != p.token {
		return nil // an answer on an earlier link
	}
	if !p.pinned {
		if p.session != m.Session {
			c.forget(p)
		}
		p.session, p.pinned = m.Session, true
	} else if p.session != m.Session {
		return c.restarted(p)
	}
	switch body := m.Body.(type) {
	case Receipt:
		c.receipt(p, body)
	case TellRoot:
		return c.gotRoot(p, body)
	case TellLeaves:
		return c.gotLeaves(p, body)
	case TellVersions:
		return c.gotVersions(p, body)
	case TellRows:
		return c.gotRows(p, body)
	case TellLost:
		return c.gotLost(p, body)
	}
	return nil
}

// restarted drops the credit at once. A program that asks before the first
// answer on the new link would otherwise count a disk that might be gone.
func (c *Copy) restarted(p *peer) error {
	c.forget(p)
	if !p.connected || !p.pinned {
		return nil // the next answer on the link comes from the new life
	}
	return c.connect(p)
}

// forget drops the credit of a peer that restarted. It could have lost its
// disk. The comparison of this link began after the start of the stream, so
// it can still give the stream its base.
func (c *Copy) forget(p *peer) {
	p.confirmed, p.lostHeld, p.lacks = 0, 0, c.unproved()
	for _, w := range c.waits {
		delete(w.proved, p)
	}
	old := p.stream
	p.breakStream()
	for i := range p.chunks {
		if p.chunks[i].stream == old {
			p.chunks[i].stream = p.stream
		}
	}
	if p.compare != nil {
		p.compare.stream = p.stream
	}
}

// credit extends what the peer has by the stream, if the stream has a base.
func (c *Copy) credit(p *peer) {
	if p.based == p.stream {
		p.confirmed = max(p.confirmed, p.through)
		p.lostHeld = max(p.lostHeld, p.streamLost)
	}
	c.held = max(c.held, p.confirmed)
}
