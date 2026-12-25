package simulate

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// World runs one history. Failure names the first property that it broke.
type World struct {
	Failure string
	Stats   map[string]int
	Log     func(format string, args ...any) // for a person, or nil

	without string // a reason that does not count
	newDisk func() (Disk, error)
	nodes   [Nodes]*node
	oracle  oracle
	random  random // for sites and sessions only
	now     int64
	// moment numbers what happens: each event of an agent, each edit, and each
	// fault. The oracle orders things with it. One step of a history can have
	// many of them, so the number of the step would make them all equal.
	moment int
	net    []flight
	cut    map[[2]int]bool
	given  []int64 // the sites that newSite returned during this event
	// victim is the one durable node whose disk the faults may damage, or -1.
	// The promise is for fewer than copies of them.
	victim int
	waits  uint64
	// The first durable nodes keep every edit, and copies of them make it safe.
	durable, copies int
	// registered has the nodes with an object. In some histories the object of a
	// durable copy comes late.
	registered [Nodes]bool
	late       bool
	links      [Nodes][Nodes]int
	// loose is a network that breaks the promise of replica.Copy.Receive. Only a
	// saved history asks for it, and no random one.
	loose bool
}

type flight struct {
	from, to int
	moment   int // when it was sent
	bytes    []byte
	announce bool
	push     bool
	bulk     bool
	link     int // how many links the sender made before
}

const (
	day = 24 * 60 * 60 * 1000
	// start is noon, so that the skewed clocks begin on the same day.
	start = 20_000*day + day/2
)

var skews = []int64{0, 0, 3, -5, 1_000_000, -1_000_000}

// Kind is the property that the history broke, or empty.
func (w *World) Kind() string {
	kind, _, _ := strings.Cut(w.Failure, ":")
	return kind
}

// Run runs a history and then checks that the copies settle.
func Run(history []Step, newDisk func() (Disk, error)) *World {
	return RunLogged(history, newDisk, nil)
}

// RunWithout leaves out one of the reasons of the oracle, such as
// "early-ack: forked", and writes what happens to log, or not when that is nil.
func RunWithout(reason string, history []Step, newDisk func() (Disk, error), log func(string, ...any)) *World {
	return run(reason, history, newDisk, log)
}

// RunLogged also writes what happens to log.
func RunLogged(history []Step, newDisk func() (Disk, error), log func(string, ...any)) *World {
	return run("", history, newDisk, log)
}

func run(without string, history []Step, newDisk func() (Disk, error), log func(string, ...any)) *World {
	loose := len(history) > 0 && history[0].Kind == "loose"
	if loose {
		history = history[1:]
	}
	w := &World{without: without, loose: loose, Stats: map[string]int{}, Log: log, newDisk: newDisk, oracle: newOracle(), random: 1, now: start, cut: map[[2]int]bool{}, victim: -1, durable: Durable, copies: Copies}
	if len(history) > 0 && history[0].Kind == "shape" {
		// One durable node, and programs on the others.
		w.durable, w.copies = 1, 1
	}
	w.late = len(history) > 0 && history[0].Kind == "late"
	if w.late {
		w.copies = 1 + history[0].A%2
	}
	for i := range w.nodes {
		w.registered[i] = !w.late || i != history[0].Node
		w.nodes[i] = &node{}
		w.fresh(i)
	}
	for i := range w.nodes {
		w.boot(i)
		if w.Failure == "" {
			w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.SetWhole(w.clock(i)) })
		}
	}
	for i, s := range history {
		if w.Failure != "" {
			return w
		}
		w.pass()
		w.log("%3d %s node %d (%d, %d)", i, s.Kind, s.Node, s.A, s.B)
		w.now += 10
		w.do(s)
	}
	if w.Failure == "" {
		w.finish()
	}
	w.Stats["edits"] += len(w.oracle.edits) - 1
	return w
}

func (w *World) log(format string, args ...any) {
	if w.Log != nil {
		w.Log(format, args...)
	}
}

func (w *World) clock(i int) int64 { return w.now + w.nodes[i].skew }

func (w *World) today() int64 { return w.now / day }

func (w *World) newSite() int64 {
	site := int64(w.random.next()>>1) | 1
	w.given = append(w.given, site)
	return site
}

// fresh gives a node an empty disk.
func (w *World) fresh(i int) {
	n := w.nodes[i]
	disk, err := w.newDisk()
	w.must(err)
	*n = node{disk: disk, skew: n.skew, full: false, replaced: w.moment, schema: n.schema}
	w.must(disk.Migrate(n.schema))
	n.site = w.newSite()
	w.oracle.unmark(i)
}

// overtaken counts the announcements that are on their way when something changes
// for their sender.
func (w *World) overtaken(i int, by string) {
	if slices.ContainsFunc(w.net, func(f flight) bool { return f.announce && f.from == i }) {
		w.Stats["announcements overtaken by "+by]++
	}
}

// boot starts the agent of a node.
func (w *World) boot(i int) {
	n := w.nodes[i]
	w.overtaken(i, "a new life")
	if w.Failure != "" {
		return
	}
	// The programs live on. They ask the next agent again, and write while it starts.
	waiting := slices.Concat(slices.Collect(inOrder(n.asked)), n.asks)
	w.Stats["programs that outlived the agent"] += len(waiting)
	n.asks, n.asked, n.claims, n.catching = waiting, map[uint64]program{}, map[claimKey]claim{}, nil
	n.questions = map[uint64]question{}
	n.races = slices.DeleteFunc(n.races, func(r race) bool { return r.step.Kind != "write" })
	n.store, n.back = nil, counterFault{}
	raw, err := n.disk.Open(n.site)
	w.must(err)
	n.raw = raw
	if n.full {
		return // the agent is down until there is room
	}
	n.store = &watched{Store: raw, w: w, node: i}
	if n.newSite {
		w.look(i) // the last life can have written with the old site
		// The store does this before any program can open the file.
		n.newSite, n.forked, n.recorded, n.site = false, false, n.boot, w.newSite()
		w.Stats["new sites"]++
		w.must(raw.Update(func(tx replica.Tx) error { return replica.Renew(tx, n.site, false) }))
		w.must(raw.Sync())
	}
	config := replica.Config{Copies: w.copies, Durable: i < w.durable, Registered: w.registered[i], NewSite: w.newSite}
	if config.UnsealedLost = n.listLost; !n.listLost {
		config.Unsealed = n.unsealed
	} else {
		w.uncheck(i, listUnchecked)
		w.reload(i) // from here on, nobody can notice damage from before
	}
	n.fresh = true
	n.copy, err = replica.Open(n.store, w.random.next(), config)
	w.must(err)
	w.must(raw.View(func(tx replica.Tx) error {
		st, err := tx.State()
		n.announced = replica.Changed{Seq: st.Seq, Site: st.Site}
		return err
	}))
	w.list(i)
	for j := range w.nodes {
		if j != i {
			w.connect(i, j)
		}
	}
}

// inOrder has the programs in the order in which they asked.
func inOrder(asked map[uint64]program) iter.Seq[program] {
	return func(yield func(program) bool) {
		for _, id := range slices.Sorted(maps.Keys(asked)) {
			if !yield(asked[id]) {
				return
			}
		}
	}
}

// counts reports whether a node is one of the durable copies that the others
// know.
func (w *World) counts(i int) bool { return i < w.durable && w.registered[i] }

// list gives a node the present list of its peers.
func (w *World) list(i int) {
	var peers []replica.Peer
	for j := range w.nodes {
		if j != i {
			peers = append(peers, replica.Peer{Name: nodeName(j), Durable: w.counts(j)})
		}
	}
	w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.SetPeers(w.clock(i), peers) })
}

// register creates or deletes the object of a node. The node hears of it after
// the API server has it, and the others hear of it too.
func (w *World) register(i int, there bool) {
	if w.registered[i] == there {
		return
	}
	w.registered[i] = there
	if there {
		w.Stats["objects that came late"]++
	}
	w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.SetRegistered(w.clock(i), there) })
	for j := range w.nodes {
		if j != i {
			w.list(j)
		}
	}
}

// renamed takes over the site that a copy has after an event. The copy changes it by
// itself only because of a loss or a damaged site, and it has to tell of both. Damage that
// turns the site into an earlier one of this copy is no such change.
func (w *World) renamed(i int, out replica.Output) {
	n := w.nodes[i]
	was := n.site // the one in the store before the event can be damaged
	n.site = w.state(i).Site
	if n.site != was && slices.Contains(w.given, n.site) && !out.NotWhole && !slices.ContainsFunc(out.Alerts, func(a replica.Alert) bool { return a.Kind == replica.AlertSite }) {
		w.violate("quiet-loss", "node %d took a new site, and the event does not say why", i)
	}
}

// pass begins another moment. Every second one is a millisecond later, so some
// events of a step share their time and others do not.
func (w *World) pass() {
	w.moment++
	w.now += int64(w.moment % 2)
}

// event gives one event to the agent of a node and does what it says.
func (w *World) event(i int, f func(*replica.Copy) (replica.Output, error)) {
	n := w.nodes[i]
	if n.store == nil || w.Failure != "" {
		return
	}
	w.pass()
	before := claim{rows: n.view.rows, damaged: n.view.damaged, lost: n.view.lost, step: w.moment}
	begun := w.clock(i) // an edit during the event takes time
	was, wasWhole := w.state(i).Site, w.saysWhole(i)
	unchecked, lost := 0, n.fresh && n.listLost
	if n.fresh {
		unchecked = w.uncheckedRows(i)
	}
	w.given = w.given[:0]
	n.begun = len(w.oracle.edits)
	out, err := f(n.copy)
	if w.stopped(i, err) {
		return
	}
	n.fresh = false
	w.checkUnchecked(i, unchecked, lost, out.Alerts)
	if n.dies != "" && (out.Unsealed != nil || len(out.Sends) > 0 && n.locked == 0) {
		kind := n.dies
		n.dies = ""
		w.Stats["agents that died before their messages"]++
		if out.Unsealed != nil {
			w.Stats["agents that died before they saved the list"]++
		}
		w.renamed(i, out)
		w.doubts(i, wasWhole, out.NotWhole)
		w.damage(Step{Kind: kind, Node: i}, i)
		return
	}
	w.look(i) // with the site from before the event, which can change it
	w.renamed(i, out)
	if w.unharmed() && w.unlost() {
		w.Stats["events with no damage so far"]++
		if n.site != was || wasWhole && !w.saysWhole(i) {
			w.violate("needless-doubt", "node %d took a new site or is not whole any more, and no disk lost or damaged anything", i)
		}
	}
	if out.Unsealed != nil {
		n.unsealed, n.listLost = *out.Unsealed, false
		for _, u := range n.unsealed {
			if u.Sum != (replica.Sum{}) {
				w.Stats["rows that left with no checksum"]++
			}
		}
	}
	w.doubts(i, wasWhole, out.NotWhole)
	healed := map[int]int{}
	for _, r := range out.Compared {
		w.log("      node %d: compared with node %s, begun at %d, complete %v", i, r.Peer, r.Begun, r.Complete)
		if r.Complete {
			healed[nodeNumber(r.Peer)] = n.claims[claimKey{nodeNumber(r.Peer), r.Begun}].step
		}
		w.caughtUp(i, r)
		w.compared(i, r)
	}
	for _, a := range out.Answers {
		w.log("      node %d: the wait %d is answered, overwritten %v and %d with no name", i, a.ID, a.Overwritten, a.Unnamed)
		w.answered(i, a)
	}
	if len(out.Sends) > 0 {
		n.sent = max(n.sent, w.seq(i))
	}
	for _, s := range out.Sends {
		to := nodeNumber(s.Peer)
		if _, ok := s.Message.Body.(replica.Hello); ok {
			n.token[to], n.heard[to] = s.Message.Token, 0
		}
		if ask, ok := s.Message.Body.(replica.AskRoot); ok {
			n.questions[ask.Request] = question{peer: to, asked: w.moment}
			at := claimKey{to, begun}
			if _, ok := n.claims[at]; !ok {
				n.claims[at] = before
			}
		}
		encoded := s.Message.Encode()
		if len(encoded) > replica.MaxMessage {
			w.violate("too-large", "node %d sends a message of %d bytes", i, len(encoded))
		}
		_, announce := s.Message.Body.(replica.Announce)
		rows, push := s.Message.Body.(replica.Push)
		w.checkSealed(i, rows.Rows)
		if told, ok := s.Message.Body.(replica.TellRows); ok {
			w.checkSealed(i, told.Rows)
		}
		w.net = append(w.net, flight{i, to, w.moment, encoded, announce, push, s.Bulk, w.links[i][to]})
	}
	if !n.raced {
		w.checkDoubtful(i)
	}
	w.checkAnnounced(i, out.Changed)
	wentBack := false
	for _, a := range out.Alerts {
		w.Stats["alert "+string(a.Kind)]++
		w.log("      node %d: alert %s for %v", i, a.Kind, a.Key)
		wentBack = wentBack || a.Kind == replica.AlertWentBack
	}
	if wentBack {
		for _, a := range out.Alerts {
			if a.Kind == replica.AlertWentBack && a.Peer == "" && len(n.everLost) > 0 {
				w.Stats["lost rows that the copy noticed"]++
				continue
			}
			// An edit on top of a garbled version can name an edit that this
			// copy never made. A new site does no harm then.
			if a.Kind == replica.AlertWentBack && !w.allowed("false-alarm", reason{"forked", n.forked}, reason{"history was damaged", w.fromDamage(i, a)},
				reason{"an edit here has a damaged time", w.oracle.earlierByDamage(i, a)},
				reason{"the disk lost the row", a.Peer != "" && w.everLostAt(i, keyNumber(a.Key))}, reason{"a checksum was damaged", a.Peer == "" && n.unsummed}) {
				w.violate("false-alarm", "node %d says that its file went back in time", i)
			}
		}
		n.forked = false // the copy took a new site itself
	}
	w.heal(i, healed)
}

// fromDamage reports whether damage explains why a node thinks that a peer has an
// edit of it that it does not have. No program wrote that version, or one wrote it
// on top of damage. Or the node had the edit, or one on top of it, and that was
// damaged there, so a version of another node took its place.
func (w *World) fromDamage(i int, a replica.Alert) bool {
	if a.Peer == "" {
		return false
	}
	id := w.oracle.byStamp[stampKey{keyNumber(a.Key), a.Stamp}]
	here := func(e *edit) bool { return e.flipped&(1<<i) != 0 }
	return w.exempt(keyNumber(a.Key)) && (id == 0 || w.oracle.onDamage(id, 0)) || id != 0 && w.later(id, here)
}

// checkAnnounced checks that programs learn about every change.
func (w *World) checkAnnounced(i int, changed *replica.Changed) {
	n := w.nodes[i]
	if changed != nil {
		n.announced = *changed
	}
	w.must(n.raw.View(func(tx replica.Tx) error {
		st, err := tx.State()
		if (st.Seq != n.announced.Seq || st.Site != n.announced.Site) && !w.allowed("silent-change", reason{"an edit came during the event", n.raced}) {
			w.violate("silent-change", "node %d is at %d of site %d, and told its programs %d of site %d", i, st.Seq, st.Site, n.announced.Seq, n.announced.Site)
		}
		return err
	}))
	n.raced = false
}

// keyTables has the tables of the keys.
var keyTables = func() (tables []string) {
	for k := range Keys {
		if table := keyOf(k).Table; !slices.Contains(tables, table) {
			tables = append(tables, table)
		}
	}
	return tables
}()

// checkDoubtful checks the count that a person sees against the table.
func (w *World) checkDoubtful(i int) {
	got, looks := w.nodes[i].copy.Doubtful(), map[string]int64{}
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(ch replica.Change) bool {
			if ch.Version.Doubtful() {
				looks[ch.Key.Table]++
				w.Stats["doubtful rows after an event"]++
			}
			return true
		})
	}))
	if !slices.ContainsFunc(keyTables, func(table string) bool { return got[table] != looks[table] }) {
		return // the usual case, with no checksum to compute
	}
	// Damage can change the time to or from a doubtful one until a read finds it.
	want, unread := map[string]int64{}, map[string]int64{}
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(ch replica.Change) bool {
			switch {
			case ch.Sealed && ch.Sum != ch.Row.Sum() || !ch.Sealed && ch.Version.Doubtful():
				unread[ch.Key.Table]++
			case ch.Version.Doubtful():
				want[ch.Key.Table]++
			}
			return true
		})
	}))
	for k, id := range w.nodes[i].lost {
		if id != 0 {
			unread[keyOf(k).Table]++ // the count is as of the last event that changed it
		}
	}
	for _, table := range keyTables {
		if got[table] < want[table] || got[table] > want[table]+unread[table] {
			w.violate("doubtful", "node %d says that %d rows of %s are doubtful, and %d are", i, got[table], table, want[table])
		}
	}
}

// mayDamage reports whether a fault may take data from the disk of a node.
func (w *World) mayDamage(i int) bool {
	if i < w.durable && w.victim < 0 && w.copies > 1 {
		w.victim = i
	}
	return i >= w.durable || w.victim == i
}

// ticks wakes the agents whose deadline came.
func (w *World) ticks() {
	for i, n := range w.nodes {
		if n.store == nil || w.Failure != "" {
			continue
		}
		if at := n.copy.Deadline(); at != 0 && at <= w.clock(i) {
			w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Tick(w.clock(i)) })
		}
	}
}

func (w *World) connect(i, j int) {
	w.nodes[i].apart[j] = false
	w.links[i][j]++
	w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Connected(w.clock(i), nodeName(j)) })
}

func (w *World) disconnect(i, j int) {
	w.nodes[i].apart[j] = true
	w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Disconnected(w.clock(i), nodeName(j)) })
}

func (w *World) deliverAll() {
	for count := 0; len(w.net) > 0 && w.Failure == ""; count++ {
		if count == 20_000 {
			w.violate("chatter", "the nodes still send messages after %d of them with no fault", count)
			return
		}
		f := w.net[0]
		w.net = w.net[1:]
		w.deliver(f)
	}
}

func (w *World) deliver(f flight) {
	if w.cut[[2]int{f.from, f.to}] {
		w.Stats["messages lost"]++
		return
	}
	m, err := replica.Decode(f.bytes)
	if err != nil {
		w.violate("encoding", "node %d cannot read a message of node %d: %v", f.to, f.from, err)
		return
	}
	w.Stats["messages"]++
	if w.Log != nil {
		w.log("      %d->%d %s", f.from, f.to, describe(m.Body))
	}
	// A session is a random number, so the time says which message is the last one.
	if to := w.nodes[f.to]; f.moment >= to.saidAt[f.from] {
		to.said[f.from], to.saidAt[f.from] = m.Site, f.moment
	}
	if to := w.nodes[f.to]; isAnswer(m.Body) && m.Token == to.token[f.from] {
		to.heard[f.from] = max(to.heard[f.from], f.moment)
		if tell, ok := m.Body.(replica.TellRoot); ok {
			if q, ok := to.questions[tell.Request]; ok && q.told == 0 {
				q.told = f.moment
				to.questions[tell.Request] = q
			}
		}
	}
	if ask, ok := m.Body.(replica.AskRows); ok && len(ask.Keys) > 0 && len(w.nodes[f.to].answers) > 0 {
		to := w.nodes[f.to]
		w.Stats["rows written before the answer with them"]++
		w.write(f.to, Step{Kind: "write", Node: f.to, A: keyNumber(ask.Keys[0]), B: to.answers[0]})
		to.answers = to.answers[1:]
	}
	w.event(f.to, func(c *replica.Copy) (replica.Output, error) { return c.Receive(w.clock(f.to), nodeName(f.from), m) })
}

func isAnswer(body replica.Body) bool {
	switch body.(type) {
	case replica.Receipt, replica.TellRoot, replica.TellLeaves, replica.TellVersions, replica.TellRows, replica.TellLost:
		return true
	}
	return false
}

// describe is one line about a message.
func describe(body replica.Body) string {
	name := strings.TrimPrefix(fmt.Sprintf("%T", body), "replica.")
	switch m := body.(type) {
	case replica.Push:
		var keys []int
		for _, r := range m.Rows {
			keys = append(keys, keyNumber(r.Key))
		}
		return fmt.Sprintf("%s %d of keys %v and %d lost records, through %d", name, m.Chunk, keys, len(m.Lost), m.Through)
	case replica.Receipt:
		return fmt.Sprintf("%s %d %v", name, m.Chunk, m.Results)
	case replica.TellRows:
		return fmt.Sprintf("%s %d of %d", name, len(m.Rows), m.Answered)
	}
	return name
}
