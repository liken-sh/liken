package simulate

import (
	"bytes"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// do runs one step.
func (w *World) do(s Step) {
	i := s.Node
	n := w.nodes[i]
	other := (i + 1 + s.A%(Nodes-1)) % Nodes
	switch s.Kind {
	case "shape", "late":
		// It applies to the whole history.
	case "register":
		w.register(i, true)
	case "catchup":
		w.catchUp(i)
	case "turns":
		w.turns(s)
	case "quiet":
		w.quiet(s)
	case "import":
		w.imports(s)
	case "busy":
		w.busy(s)
	case "astray":
		w.astray(s)
	case "slow":
		w.slow(s)
	case "steady":
		w.steady(s)
	case "skew":
		n.skew = skews[s.A%len(skews)]
	case "write", "delete", "large":
		w.write(i, s)
	case "race":
		n.races = append(n.races, race{after: s.B % 7, step: Step{Kind: "write", Node: i, A: s.A, B: s.B / 7}})
	case "answer":
		n.answers = append(n.answers, s.B)
	case "setback":
		n.races = append(n.races, race{after: s.B % 7, step: s})
	case "lock":
		n.locked = 1 + s.A%3
	case "die":
		n.dies = []string{"kill", "power"}[s.A%2]
	case "early":
		w.early(i, s)
	case "rest":
		w.rest(i)
	case "wake":
		w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(i)) })
	case "wait":
		w.wait(i, s)
	case "ask":
		w.ask(i)
	case "cancel":
		for id := w.waits; id > 0 && n.store != nil; id-- {
			if _, ok := n.asked[id]; ok {
				delete(n.asked, id)
				n.copy.Cancel(id)
				break
			}
		}
	case "compare":
		w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Compare(w.clock(i), nodeName(other)) })
	case "scrub":
		w.event(i, func(c *replica.Copy) (replica.Output, error) {
			out, _, err := c.Scrub(w.clock(i), 1+s.A%4)
			return out, err
		})
	case "time":
		w.now += []int64{1_000, 6_000, 31_000}[s.A%3]
		w.ticks()
	case "days":
		w.now += int64(1+s.A%20) * day
		w.ticks()
	case "follow":
		w.follow(i)
	case "report":
		w.report(i)
	case "retire":
		w.retire(i)
	default:
		w.network(s, i, other)
		w.damage(s, i)
	}
}

// write is one commit of a program. It returns the edit, or zero.
func (w *World) write(i int, s Step) int {
	n := w.nodes[i]
	if n.full || n.store == nil {
		return 0
	}
	w.pass()
	w.look(i)
	k := s.A % Keys
	if s.Kind == "large" {
		k = s.A % plays
	}
	var columns []replica.Column
	column := func(name string, value int) {
		if value != 0 {
			columns = append(columns, replica.Column{Name: name, Value: replica.Value{Type: replica.Integer, Integer: int64(value)}})
		}
	}
	dead := s.Kind == "delete"
	switch {
	case dead:
	case s.Kind == "large":
		// Two of these do not fit into one message.
		w.Stats["large rows"]++
		body := bytes.Repeat([]byte{byte(s.B)}, 90_000)
		columns = append(columns, replica.Column{Name: "position", Value: replica.Value{Type: replica.Blob, Bytes: body}})
	case k >= plays:
		column("body", s.B%5)
	default:
		column("position", s.B%5)
		if n.schema >= 1 {
			column("rating", s.B/5%3)
		}
	}
	changed, err := n.disk.Edit(w.clock(i), keyOf(k), dead, columns)
	w.must(err)
	if !changed {
		return 0
	}
	var row replica.Change
	w.must(n.raw.View(func(tx replica.Tx) (err error) { row, _, err = tx.Row(keyOf(k)); return err }))
	w.overtaken(i, "an edit")
	parent := n.view.rows[k]
	if n.lost[k] != 0 {
		parent = 0 // the trigger found no version, so the edit does not say that it saw one
	}
	if w.oracle.edits[parent].madeOf != 0 {
		w.Stats["edits on damaged contents that nobody can notice"]++
	}
	id := w.oracle.add(edit{key: k, parent: parent, node: i, step: w.moment, stamp: row.Version.Stamp, forked: n.forked, onDamage: n.garbled[k], version: row.Version}, identity(row.Row))
	w.log("      node %d: edit %d on key %d, on top of edit %d, stamp %v", i, id, k, parent, row.Version.Stamp)
	n.view.rows[k], n.view.damaged[k], n.view.seq = id, false, row.Seq
	n.strayed[k] = false
	n.find(k, w.moment)
	if n.forked && n.relists(row) {
		w.Stats["edits with a number on the list of a newer file"]++
		n.view.damaged[k], n.flipped[k] = true, w.moment
		e := &w.oracle.edits[id]
		e.flipped, e.garbled = e.flipped|1<<i, true
	}
	n.view.dirty = append(n.view.dirty, id)
	n.raced, n.newest = true, id
	return id
}

// wait commits one to three edits of a program that wants to know when they
// are durable. It asks at once, or in a later step.
func (w *World) wait(i int, s Step) {
	n := w.nodes[i]
	if n.store == nil || n.full {
		return
	}
	p := program{site: w.state(i).Site, from: w.seq(i)}
	for x := range 1 + s.A%3 {
		if id := w.write(i, Step{Kind: "write", Node: i, A: s.A/3 + x*s.B, B: s.B/3 + x}); id != 0 {
			p.edits = append(p.edits, id)
		}
	}
	p.through = w.seq(i)
	n.asks = append(n.asks, p)
	if s.B%2 == 0 {
		w.event(i, func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(i)) })
	}
	if s.B%3 == 0 {
		w.ask(i)
	}
}

func (w *World) seq(i int) int64 { return w.state(i).Seq }

func (w *World) state(i int) (st replica.State) {
	w.must(w.nodes[i].raw.View(func(tx replica.Tx) (err error) { st, err = tx.State(); return err }))
	return st
}

// turns is a row that changes hands while the durable node is away. A program
// of one node writes it and wants to know when the edit is durable, and then
// the other two write it in turns. At the end the durable node comes back, or
// it stays away for the other steps.
func (w *World) turns(s Step) {
	first := 1 + s.Node%(Nodes-1)
	others := []int{1 + first%(Nodes-1), 1 + (first+1)%(Nodes-1)}
	for i := 1; i < Nodes; i++ {
		w.disconnect(i, 0)
		w.disconnect(0, i)
	}
	w.wait(first, Step{Kind: "wait", Node: first, A: 3 * (s.A % 2), B: 2 + 6*(1+s.B%4)})
	w.deliverAmong()
	for turn := range 2 + s.A/2%12 {
		w.now += 10
		w.write(others[turn%2], Step{Kind: "write", Node: others[turn%2], A: s.A % 2, B: turn + 1})
		w.event(others[turn%2], func(c *replica.Copy) (replica.Output, error) { return c.Wake(w.clock(others[turn%2])) })
		w.deliverAmong()
	}
	w.Stats["rows that changed hands"]++
	if s.B%3 == 0 {
		return
	}
	for i := 1; i < Nodes; i++ {
		w.connect(i, 0)
		w.connect(0, i)
	}
	for len(w.nodes[first].asks) > 0 && w.nodes[first].store != nil && w.Failure == "" {
		w.ask(first)
	}
}

// deliverAmong delivers every message that is not from or for the first node.
func (w *World) deliverAmong() {
	for x := 0; x < len(w.net) && w.Failure == ""; {
		if f := w.net[x]; f.from != 0 && f.to != 0 {
			w.net = slices.Delete(w.net, x, x+1)
			w.deliver(f)
			x = 0
		} else {
			x++
		}
	}
}

func (w *World) ask(i int) {
	n := w.nodes[i]
	if n.store == nil || len(n.asks) == 0 {
		return
	}
	p := n.asks[0]
	n.asks = n.asks[1:]
	w.look(i)
	p.goneBefore = slices.DeleteFunc(slices.Clone(p.edits), func(id int) bool {
		k := w.oracle.edits[id].key
		return n.view.rows[k] == id && n.lost[k] == 0
	})
	w.waits++
	id := w.waits
	n.asked[id] = p
	w.event(i, func(c *replica.Copy) (replica.Output, error) {
		return c.Wait(w.clock(i), id, p.site, p.from, p.through)
	})
}

// follow is a program that reads the changes since its last one and keeps a
// copy of the table.
func (w *World) follow(i int) {
	n := w.nodes[i]
	if n.store == nil {
		return // no program can open the file before the copy has its site
	}
	w.must(n.raw.View(func(tx replica.Tx) error {
		st, err := tx.State()
		if err != nil {
			return err
		}
		if st.Site != n.followedS {
			n.mirror, n.followed, n.followedS = [Keys]replica.Sum{}, 0, st.Site
		}
		if err := tx.Changes(n.followed, func(ch replica.Change) bool {
			n.mirror[keyNumber(ch.Key)] = ch.Row.Sum()
			w.Stats["changes followed"]++
			return true
		}); err != nil {
			return err
		}
		n.followed = st.Seq
		for k := range Keys {
			row, ok, err := tx.Row(keyOf(k))
			if err != nil {
				return err
			}
			if ok && !n.view.damaged[k] && row.Row.Sum() != n.mirror[k] {
				w.violate("skipped-change", "a program that follows node %d has another version of key %d than the table, which has %v", i, k, row.Version.Stamp)
			}
		}
		return nil
	}))
}

// report asks a copy what it would write to its status.
func (w *World) report(i int) {
	n := w.nodes[i]
	if n.store == nil {
		return
	}
	w.look(i)
	unsent, err := n.copy.Unsent()
	if w.stopped(i, err) {
		return
	}
	if unsent.Count == 0 {
		w.Stats["reports with nothing unsent"]++
		w.checkUnsent(i)
	}
	safe, err := n.copy.SafeToRemove(false)
	if w.stopped(i, err) {
		return
	}
	if safe {
		w.Stats["reports of a safe removal"]++
		w.checkSafe(i)
	}
	evict, err := n.copy.SafeToEvict()
	if w.stopped(i, err) {
		return
	}
	if evict {
		w.Stats["reports of a safe eviction"]++
		w.checkEvict(i)
	}
	w.checkTree(i)
}

// retire removes a node that says that it can be removed.
func (w *World) retire(i int) {
	n := w.nodes[i]
	if n.store == nil {
		return
	}
	w.look(i)
	safe, err := n.copy.SafeToRemove(false)
	if w.stopped(i, err) || !safe {
		return
	}
	w.Stats["nodes removed safely"]++
	w.checkSafe(i)
	w.register(i, i >= w.durable || !w.late)
	w.fresh(i)
	w.boot(i)
	// A person removes one node at a time, so the others notice that it is
	// gone before the next one goes.
	for j := range w.nodes {
		if j != i {
			w.disconnect(j, i)
			w.connect(j, i)
		}
	}
}
