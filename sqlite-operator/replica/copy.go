package replica

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// Config is what the logic must know about the database.
type Config struct {
	Copies  int  // how many durable copies make a write safe
	Durable bool // whether this copy is one of them
	// Registered is whether the API server has the object of this copy. Before
	// that, the other nodes do not know that there is one more durable copy, so
	// a program there could catch up without its edits. It changes with
	// SetRegistered.
	Registered bool
	// NewSite returns a random site, for the edits after a damaged row or after the
	// file went back. It must not be nil.
	NewSite func() int64
	// Unsealed is the last Output.Unsealed of this file.
	Unsealed []Unsealed
	// UnsealedLost is whether there was such a list, and its file is damaged.
	UnsealedLost bool
}

// Copy is the replication logic of one copy of a database. Each method is an
// event. It takes the time in milliseconds since the Unix epoch, and returns
// what the caller must do. A Copy is not safe for concurrent use.
//
// After an error the memory of a Copy no longer matches its store, so the
// caller must close its connections and Open the store again.
type Copy struct {
	store   Store
	config  Config
	session uint64 // names this life of the copy
	links   uint64 // how many links this life has made
	sent    uint64 // the messages of this session
	losses  uint64 // the times when it was not whole any more, in this session
	moves   uint64 // TellRoot.Moves
	ids     uint64 // the last number of a chunk or a request

	now   int64
	out   Output
	peers []*peer // sorted by name
	tree  tree
	loads int // how many branches of the tree were read alone since Rest
	lost  lostDays
	// held is State.HeldThrough, or later: it is written with the next seal.
	held int64
	seen State // as of the last event, to notice a change
	// counter is the greatest change counter that this copy read.
	counter int64
	site    int64 // the site that State should have

	// unknownSite is whether the file named a site at Open that this copy
	// never had.
	unknownSite bool

	created createdLost
	own     map[int64]bool // the answers of Tx.Own
	waits   []*wait
	told    []toldEdits // edits that a peer reported as lost, not merged here yet
	// toldBefore has the edits that told had no room for.
	toldBefore []Run

	suspects []Key
	unread   []Sum // the lost records that a read did not find
	opened   int64 // the counter when this copy started
	// replaced is the counter of the last row that took the place of contents that
	// nobody knew to be true. Before the start of this copy, any row could have.
	replaced int64
	doubtful map[string]int64
	recount  bool // doubtful can be wrong
	doubted  bool // a doubtful version is new or lost here, so compare with every peer
	reindex  bool // the index of the leaves differs from the tables
	missing  bool // the fingerprints had something that the store does not have any more
	scrubbed int64
	// strays is whether the scrub is past the versions, and looks for rows
	// without one, after the key strayed.
	strays  bool
	strayed Key
	// mending is whether it is past those too, and checks the lost records
	// after the checksum mended.
	mending bool
	// leftForStrays is whether this pass over the rows with no version took a new site.
	leftForStrays bool
	mended        []byte
	sealAt        int64 // when to seal the new rows, or zero
	started       bool
	unsealed      map[int64]Unsealed // the checksums that are not in the store yet
	sealed        Unsealed           // the last entry with no Sum
	lastListed    int64              // the greatest Seq of the list that the agent has
	kept          bool               // the agent has a list, perhaps an old one
	leaving       []Change           // the rows in the messages of this event that have no checksum yet
	more          bool               // an event stopped early, so that it does not take too long

	foreignSeq int64 // the counter of the last row of another node, or of any row at the start
	records    int   // how many lost records of other nodes came since, and one for those before
	quietAt    int64 // when to compare for the rows of other nodes, or zero
	dueAt      int64 // when to compare also while they write, or zero

	contents   Announce // after the last event
	announceAt int64    // or zero
}

// Peer is another copy of the database. The name is that of its node, so a
// durable node counts once, whatever number of connections or agents it has.
type Peer struct {
	Name    string
	Durable bool
}

// Output is what the caller must do after an event, in any order.
type Output struct {
	Sends    []Send
	Answers  []Answer
	Compared []Compared
	Alerts   []Alert
	// Lost is how many lost records are new in this copy, by their reason.
	Lost map[string]int
	// Changed is set when the change counter or the site moved.
	Changed *Changed
	// NotWhole is whether this event found that the copy can lack an edit that was
	// durable. State.Whole is false then. It can have been false before, and then the
	// comparisons since that time do not count either.
	NotWhole bool
	// Unsealed is not nil when the agent has to replace its list of checksums. It puts
	// the new list on the disk before it sends anything. The rows on it leave with this
	// event, or left before, and a program kept the write lock, so the store does not
	// have their checksums. The list has one entry with no Sum when the store has them all.
	Unsealed *[]Unsealed
}

// Send is a message for a peer. If the caller has to drop it, it reports the
// peer as Overflowed.
type Send struct {
	Peer string
	// Bulk is for the rows and the lists of a comparison, which can wait for
	// the edits and the receipts. The two kinds can overtake each other.
	Bulk    bool
	Message Message
}

// Changed is what a program that follows the changes has to know.
type Changed struct {
	Seq, Site int64
}

// Compared reports the end of a comparison that began at Begun. This copy
// then has every row that the peer had at Begun, except the Unknown ones and
// those that are damaged on the peer. When Complete is true, no row was left
// out on either side, so the peer also has every row and every lost record
// that this copy had at Begun.
type Compared struct {
	Peer     string
	Begun    int64
	Complete bool
	// Given is whether the peer has every row and every lost record that this copy had at
	// Begun. It is true without Complete when rows of the peer wait here for a schema, and
	// nothing else was left out.
	Given bool
	// Whole is whether the peer still has every edit that it ever confirmed. Only
	// then does the comparison count for a program that catches up.
	Whole bool
	// Rows is how many rows differed: this copy sent the row, asked for it, or
	// both. When it is often over zero, pushes miss something. A row whose
	// push or receipt was still under way counts too, so a comparison while
	// programs write can find some with no fault. Lost records do not count.
	Rows int
	// Unknown is how many rows this copy left out because it does not know
	// their table or a column.
	Unknown int
}

// AlertKind says what a person has to know about.
type AlertKind string

const (
	// AlertSameStamp: two versions have one stamp, so a file went back.
	AlertSameStamp AlertKind = "SameStamp"
	// AlertDoubtful: a row was damaged here, and the copy made its contents a
	// doubtful version. A peer that has a whole version replaces it, often at once.
	// Copy.Doubtful has the rows that still wait for that.
	AlertDoubtful AlertKind = "Doubtful"
	// AlertDamaged: something about a row was damaged, and its contents here are
	// whole: the place of its checksum, or what a peer sent.
	AlertDamaged AlertKind = "Damaged"
	// AlertDamagedLost: a lost record was damaged, and this copy removed it. A
	// peer that has the record sends it again. When no peer has it, the edit in
	// it is gone. The alert has the table, and the day as the time of the stamp.
	AlertDamagedLost AlertKind = "DamagedLostRecord"
	// AlertStray: the table has rows that no trigger saw: something wrote with
	// the triggers disabled, or the key of a row was damaged. This copy made a
	// doubtful version of each, so every node has them now. The alert has the table, and
	// Count is the number of rows.
	AlertStray AlertKind = "Stray"
	// AlertSite: the stored site was not the one of this copy. It is again, and
	// the edits that have the other one count as local.
	AlertSite AlertKind = "Site"
	// AlertWentBack: the file lacks an edit that it had. A peer has an edit of this
	// site that this copy does not have, or, with no Peer, the fingerprints in memory
	// had a row that the file does not. The copy has a new site, and is not whole.
	AlertWentBack AlertKind = "WentBack"
	// AlertUnchecked: the checksums of these rows are gone, so nobody would notice if they
	// were damaged. The copy goes on with them as they are. The alert has the table, and
	// Count is the number of rows. It has neither when Config.UnsealedLost is set and no
	// row needed the list.
	AlertUnchecked AlertKind = "Unchecked"
	// AlertFuture: the stamp of a row is more than a day in the future.
	AlertFuture AlertKind = "Future"
	// AlertTooLarge: a row is larger than MaxRow and cannot leave the node.
	AlertTooLarge AlertKind = "TooLarge"
)

// Alert names the row, and the peer that the evidence came from, if any.
type Alert struct {
	Kind AlertKind
	Peer string
	Key  Key
	Stamp
	Count int // for AlertStray and AlertUnchecked
}

// ErrWentBack means that the change counter is lower than one that the copy read
// before. The caller opens the store again, which checks it.
var ErrWentBack = errors.New("the change counter went back while the agent ran")

// Open starts the logic on a store. The session must be a new random number.
func Open(store Store, session uint64, config Config) (*Copy, error) {
	c := &Copy{store: store, config: config, session: session, own: map[int64]bool{}}
	err := store.View(func(tx Tx) (err error) {
		if c.seen, err = c.state(tx); err != nil {
			return err
		}
		own, err := tx.Own(c.seen.Site)
		if err != nil {
			return err
		}
		if c.site = c.seen.Site; c.site <= 0 {
			return fmt.Errorf("the site %d of the copy is not positive, and no edit can have it", c.site)
		}
		// A counter that never was must not hide the edits before it.
		if c.held = c.seen.HeldThrough; c.held > c.seen.Seq {
			c.held = 0
		}
		c.unknownSite = !own
		c.foreignSeq, c.opened, c.replaced = c.seen.Seq, c.seen.Seq, c.seen.Seq
		if err := c.loadLost(tx); err != nil {
			return err
		}
		if err := c.remember(tx, config.Unsealed); err != nil {
			return err
		}
		if c.doubtful, err = tx.Doubtful(); err != nil {
			return err
		}
		return tx.Sums(c.tree.add)
	})
	c.contents = Announce{Root: c.tree.root, Lost: c.lost.all()}
	c.records = 1 // the ones in the store, which no peer has proved yet
	return c, err
}

// Renew gives a file another site, because it could be older than what the copy sent. The
// store calls it in the transaction that opens the file, so it always comes before Open.
// older is whether the file is known to lack something. A crash between that and a later
// commit would leave an older file that says that it is whole.
func Renew(tx Tx, site int64, older bool) error {
	st, err := tx.State()
	if err != nil {
		return err
	}
	if st.Site != 0 {
		// SetState keeps the site. When a fault changed it while no agent ran, programs
		// wrote with it, and those edits are local too.
		if err := tx.SetState(st); err != nil {
			return err
		}
	}
	st.Site, st.Whole = site, st.Whole && !older
	return tx.SetState(st)
}

// distrust runs when damage took an edit away that can be one of this copy, and
// nobody can tell which. The copy takes a new site: no later edit may claim that
// one, and each program that waits for it, or asks for it later, reads its rows
// again. The new site is on the disk with the transaction, so that is also true
// after a crash. The copy is not whole, because the edit could have been durable.
func (c *Copy) distrust(u *update) error {
	if err := c.leaveSite(u); err != nil {
		return err
	}
	return c.notWhole(u)
}

func (c *Copy) notWhole(u *update) error {
	st, err := c.state(u.tx)
	if err != nil {
		return err
	}
	st.Whole = false
	u.then(func() { c.out.NotWhole = true; c.losses++ })
	return u.tx.SetState(st)
}

// leaveSite takes a new site, one for each transaction. The next transaction needs
// another one, because a program can have read a row and its site in between.
func (c *Copy) leaveSite(u *update) error {
	if u.left {
		return nil
	}
	return c.changeSite(u, c.config.NewSite())
}

func (c *Copy) changeSite(u *update, site int64) error {
	st, err := c.state(u.tx)
	if err != nil {
		return err
	}
	st.Site = site
	u.left = true
	u.then(func() {
		c.endWaits()
		c.own[site], c.site = true, site
		for _, p := range c.peers {
			if p.connected {
				c.send(p, Hello{Protocol: Protocol}) // with the new site
			}
		}
	})
	return u.tx.SetState(st)
}

// SetPeers gives the list of all the other copies, reachable or not.
func (c *Copy) SetPeers(now int64, peers []Peer) (Output, error) {
	return c.event(now, func() error {
		old := c.peers
		c.peers = nil
		for _, listed := range peers {
			if slices.ContainsFunc(c.peers, func(p *peer) bool { return p.name == listed.Name }) {
				continue
			}
			i := slices.IndexFunc(old, func(p *peer) bool { return p.name == listed.Name })
			p := &peer{name: listed.Name, stream: 1, lacks: c.unproved()}
			if i >= 0 {
				p = old[i]
				if listed.Durable && !p.durable && !p.lacks.none() {
					c.quietAt = now + quietAfter // nobody asked what it has before
				}
			}
			p.durable = listed.Durable
			c.peers = append(c.peers, p)
		}
		slices.SortFunc(c.peers, func(a, b *peer) int { return cmp.Compare(a.name, b.name) })
		return nil
	})
}

// SetWhole notes that this copy has every durable edit. The caller compared it with
// enough other copies since State.Whole ended.
func (c *Copy) SetWhole(now int64) (Output, error) {
	return c.event(now, func() error {
		return c.update(func(u *update) error {
			st, err := c.state(u.tx)
			if err != nil {
				return err
			}
			st.Whole = true
			return u.tx.SetState(st)
		})
	})
}

// SetRegistered says whether the API server has the object of this copy now.
// The links and what the peers confirmed stay as they are.
func (c *Copy) SetRegistered(now int64, registered bool) (Output, error) {
	return c.event(now, func() error { c.config.Registered = registered; return nil })
}

// Wake runs after a program of this node committed.
func (c *Copy) Wake(now int64) (Output, error) {
	return c.event(now, func() error { return nil })
}

// Connected starts a new link to a peer. It ignores a peer that is not in the
// list, as every method with a peer does.
func (c *Copy) Connected(now int64, name string) (Output, error) {
	return c.withPeer(now, name, c.connect)
}

// Disconnected ends the link.
func (c *Copy) Disconnected(now int64, name string) (Output, error) {
	return c.withPeer(now, name, func(p *peer) error {
		p.disconnect()
		return c.authorGone(p.site)
	})
}

// Overflowed reports that a message for the peer was dropped. The peer gets
// no more pushes until a comparison starts.
func (c *Copy) Overflowed(now int64, name string) (Output, error) {
	return c.withPeer(now, name, func(p *peer) error {
		p.pause()
		return nil
	})
}

// Compare asks for a comparison that begins now or later.
func (c *Copy) Compare(now int64, name string) (Output, error) {
	return c.withPeer(now, name, func(p *peer) error {
		if !p.connected {
			return nil
		}
		if p.compare != nil {
			p.again = true
			return nil
		}
		return c.startCompare(p)
	})
}

// Receive handles a message of a peer. The caller promises two things about the
// order:
//   - The messages of a link with one value of Send.Bulk arrive in the order in
//     which the copy sent them. A message can be lost.
//   - No message of an earlier link arrives after one of a later link.
//
// The error is ErrProtocol for a peer that uses another protocol. The caller then
// closes the connection, and the Copy stays usable.
func (c *Copy) Receive(now int64, name string, m Message) (Output, error) {
	if hello, ok := m.Body.(Hello); ok && hello.Protocol != Protocol {
		return Output{}, ErrProtocol
	}
	return c.withPeer(now, name, func(p *peer) error { return c.receive(p, m) })
}

const (
	answerWithin = 30_000 // how long a peer can leave a message unanswered
	// mostAnswerWithin is the same while it answers others.
	mostAnswerWithin = 2 * answerWithin
	retryAfter       = 5_000 // between two starts of a comparison after a failure
	mostDoubled      = 4     // how often that doubles while no comparison is complete
	sealAfter        = 1_000 // how long a new row can wait for its checksum
	// heldAfter is how long a new HeldThrough can wait when every row has its checksum.
	// The next merge writes it too, so a copy that gets a row each second does not commit
	// once more for each. A copy that ends before that only reads some rows again.
	heldAfter = 10_000
)

// Tick runs at the time that Deadline gave, or at any other time.
func (c *Copy) Tick(now int64) (Output, error) {
	return c.event(now, func() error {
		if err := c.expireLost(); err != nil {
			return err
		}
		if c.sealAt != 0 && now >= c.sealAt {
			if _, err := c.sealAll(); err != nil {
				return err
			}
		}
		for _, p := range c.peers {
			if p.waiting() && now >= p.overdueAt() {
				p.pause()
			}
			if p.connected && p.stale && p.compare == nil && now >= p.retryAt() {
				if err := c.startCompare(p); err != nil {
					return err
				}
			}
		}
		c.announce()
		return c.compareQuiet()
	})
}

// Deadline is when the next Tick is due, or zero for none.
func (c *Copy) Deadline() int64 {
	if c.more {
		return c.now
	}
	next := c.sealAt
	sooner := func(at int64) {
		if next == 0 || at < next {
			next = at
		}
	}
	if c.quietAt != 0 {
		sooner(c.quietAt)
	}
	if c.dueAt != 0 {
		sooner(c.dueAt)
	}
	if c.announceAt != 0 {
		sooner(c.announceAt)
	}
	for _, p := range c.peers {
		if p.waiting() {
			sooner(p.overdueAt())
		}
		if p.connected && p.stale && p.compare == nil {
			sooner(p.retryAt())
		}
	}
	if day, ok := c.lost.first(); ok {
		sooner((day + keepLost + 1) * dayLength)
	}
	return next
}

func (c *Copy) withPeer(now int64, name string, f func(*peer) error) (Output, error) {
	i := slices.IndexFunc(c.peers, func(p *peer) bool { return p.name == name })
	if i < 0 {
		return Output{}, nil
	}
	return c.event(now, func() error { return f(c.peers[i]) })
}

// event runs one event and then everything that can follow from it. The
// messages leave only after it returns, so one sync at the end is enough.
func (c *Copy) event(now int64, f func() error) (Output, error) {
	if now < c.now {
		c.clockWentBack(now)
	}
	c.now = now
	c.out = Output{}
	c.more = false
	if err := c.checkSite(); err != nil {
		return Output{}, err
	}
	if err := c.start(); err != nil {
		return Output{}, err
	}
	if err := f(); err != nil {
		return Output{}, err
	}
	if err := c.settle(); err != nil {
		return Output{}, err
	}
	if err := c.countDoubtful(); err != nil {
		return Output{}, err
	}
	if err := c.answerWaits(); err != nil {
		return Output{}, err
	}
	if err := c.dropList(); err != nil {
		return Output{}, err
	}
	// Programs commit without a sync, and a counter or a checkpoint of theirs
	// can hide that. So each claim syncs, also when nothing seems new. Only the
	// kernel knows what is not on the disk yet.
	if c.out.claims() {
		if err := c.store.Sync(); err != nil {
			return Output{}, err
		}
	}
	return c.out, nil
}

// state reads the counters. Every read of a Copy goes through here, because a
// program can set the counter back between two transactions of one event. The
// next edits would use numbers again, and a wait for the old ones would not end.
func (c *Copy) state(tx Tx) (State, error) {
	st, err := tx.State()
	if err == nil && st.Seq < c.counter {
		return State{}, ErrWentBack
	}
	c.counter = max(c.counter, st.Seq)
	return st, err
}

// checkSite finds that a fault changed the site in the file.
// Only NewSite changes the site. A program could already have written with the
// wrong one. No other copy has that site, and the counter goes on, so the site
// becomes one more of this copy, and its edits are local.
func (c *Copy) checkSite() error {
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return err
	}
	if st.Site == c.site && !c.unknownSite {
		return nil
	}
	c.alert(AlertSite, "", Key{}, Stamp{Site: st.Site})
	return c.update(func(u *update) error {
		u.then(func() { c.own[st.Site], c.unknownSite = true, false })
		// SetState keeps every site.
		if err := u.tx.SetState(st); err != nil {
			return err
		}
		st.Site = c.site
		return u.tx.SetState(st)
	})
}

// clockWentBack moves the times that the deadlines count from. Without it, a
// clock that is set back by an hour leaves a lost message unnoticed for that
// hour.
func (c *Copy) clockWentBack(now int64) {
	for _, p := range c.peers {
		p.progress = min(p.progress, now)
		p.begun = min(p.begun, now)
		if p.compare != nil {
			p.compare.asked = min(p.compare.asked, now)
		}
		for i := range p.chunks {
			p.chunks[i].sent = min(p.chunks[i].sent, now)
		}
		if p.extra != nil {
			p.extra.sent = min(p.extra.sent, now)
		}
	}
	if c.sealAt != 0 {
		c.sealAt = min(c.sealAt, now+sealAfter)
	}
	if c.quietAt != 0 {
		c.quietAt = min(c.quietAt, now+quietAfter)
	}
	if c.dueAt != 0 {
		c.dueAt = min(c.dueAt, now+dueAfter)
	}
	if c.announceAt != 0 {
		c.announceAt = min(c.announceAt, now+announceAfter)
	}
}

// claims reports whether the output says what this copy has. A question does
// not, and a peer counts nothing on it.
func (o Output) claims() bool {
	return len(o.Answers) > 0 || len(o.Compared) > 0 || slices.ContainsFunc(o.Sends, func(s Send) bool {
		switch s.Message.Body.(type) {
		case Hello, AskRoot, AskLeaves, AskVersions, AskRows, AskLost:
			return false
		}
		return true
	})
}

func (c *Copy) settle() error {
	var st State
	read := func(tx Tx) (err error) { st, err = c.state(tx); return err }
	// A step can find a damaged row, and its repair makes an edit to send.
	for range 3 {
		if err := c.repair(); err != nil {
			return err
		}
		for _, p := range c.peers {
			if err := c.advance(p); err != nil {
				return err
			}
		}
		if err := c.store.View(read); err != nil {
			return err
		}
		for _, p := range c.peers {
			// Often nothing is new since the last receipt.
			if p.through != st.Seq || p.cursor != st.Seq || p.streamLost != c.created.end() {
				if err := c.push(p, false); err != nil {
					return err
				}
			}
			if err := c.sendWaited(p); err != nil {
				return err
			}
		}
		if len(c.suspects) == 0 && len(c.unread) == 0 {
			break
		}
	}
	if c.missing {
		c.alert(AlertWentBack, "", Key{}, Stamp{Site: c.site})
		if err := c.update(c.distrust); err != nil {
			return err
		}
		c.missing = false
	}
	c.keepProving()
	if err := c.sealLeaving(); err != nil {
		return err
	}
	if err := c.store.View(read); err != nil {
		return err
	}
	c.recount = c.recount || st.Seq != c.seen.Seq && len(c.doubtful) > 0
	if st.Seq != c.seen.Seq || st.Site != c.seen.Site {
		c.out.Changed = &Changed{Seq: st.Seq, Site: st.Site}
	}
	c.seen = st
	if now := (Announce{Root: c.tree.root, Lost: c.lost.all()}); now != c.contents {
		c.contents, c.announceAt = now, c.now+announceAfter
	}
	if st.SealedThrough == st.Seq && st.HeldThrough == c.held {
		c.sealAt = 0
		return nil
	}
	at := c.now + sealAfter
	if st.SealedThrough == st.Seq {
		at = c.now + heldAfter
	}
	if c.sealAt == 0 || at < c.sealAt {
		c.sealAt = at
	}
	return nil
}

func (c *Copy) alert(kind AlertKind, peer string, key Key, stamp Stamp) {
	c.out.Alerts = append(c.out.Alerts, Alert{Kind: kind, Peer: peer, Key: key, Stamp: stamp})
}

func (c *Copy) id() uint64 {
	c.ids++
	return c.ids
}

// Root is the fingerprint of all the rows, as of the last seal. Two copies
// with the same rows have the same one.
func (c *Copy) Root() Sum { return c.tree.root }
