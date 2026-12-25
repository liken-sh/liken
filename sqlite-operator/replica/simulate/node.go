package simulate

import (
	"errors"
	"strconv"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The cluster of a history. The step "shape" can change what is durable.
const (
	Nodes   = 4
	Durable = 3 // the nodes 0, 1 and 2
	Copies  = 2
	Keys    = 7
	plays   = 5 // the first keys are in the table plays, the others in notes
)

func keyOf(k int) replica.Key {
	table := "plays"
	if k >= plays {
		table = "notes"
	}
	return replica.Key{Table: table, Values: []replica.Value{{Type: replica.Integer, Integer: int64(k)}}}
}

func keyNumber(k replica.Key) int { return int(k.Values[0].Integer) }

func nodeName(i int) string { return strconv.Itoa(i) }

func nodeNumber(name string) int {
	i, _ := strconv.Atoi(name)
	return i
}

// node is one node: its disk, its agent, and its programs.
type node struct {
	disk   Disk
	raw    replica.Store // for the oracle
	store  *watched      // for the agent, or nil while the agent is down
	copy   *replica.Copy
	schema int
	skew   int64
	site   int64
	forked bool
	// forks has each site of this disk whose file went back unnoticed. An image
	// can bring such a site back.
	forks map[int64]bool
	lies  bool
	full  bool
	// newSite is whether the next start needs another site.
	newSite  bool
	replaced int       // the step that last took data from the disk
	flipped  [Keys]int // and from a row
	// garbled has the rows whose version is damaged now. An edit on top of one
	// takes over its time and its history, because a trigger cannot check them.
	garbled [Keys]bool
	// spoiled has the edits whose record was damaged on this disk. Until the
	// scrub, the copy counts on the record.
	spoiled map[int]int // the step
	// unreadable has the records that were damaged here and that the agent knows
	// of, also after a scrub dropped them. The writer still has to hear.
	unreadable map[int]lostEdit
	// strayed has the rows that are in the table with no version.
	strayed [Keys]bool
	// lost has the edits whose row or version the disk lost, until the agent sees
	// that key again.
	lost [Keys]int
	// confirmed has the doubtful versions whose contents a whole one had too.
	confirmed map[int]bool
	newest    int          // the last edit that a program made here
	adrift    bool         // it lost a row that the agent counts in a wrong leaf, until a comparison
	unsummed  bool         // a stored checksum was damaged, which looks like a lost row
	said      [Nodes]int64 // the site that each peer named last
	saidAt    [Nodes]int   // and when it sent that
	everLost  map[int]bool // the edits that this disk lost at some time
	found     map[int]int  // the step in which the agent no longer counted on such an edit
	gone      bool         // it lost a row together with its version

	boot      int // the boot ID
	recorded  int // the one in the file, from the last start of the agent
	image     any // an older state of the disk
	imageBoot int // and the boot ID in it
	// heard is the step in which each peer sent its last answer on the present
	// link, and token names that link.
	heard [Nodes]int
	token [Nodes]uint64
	apart [Nodes]bool // the peers that this one has no link to
	view  view
	races []race
	// answers has one new value for each row that a program writes between the question
	// of a peer for it and the answer.
	answers []int
	asks    []program // committed, and not asked yet
	asked   map[uint64]program
	told    []program // answered, and the programs can ask again
	claims  map[claimKey]claim
	// catching has the programs that wait for every edit that was durable when
	// they asked.
	catching []*catchUp
	// healed has the peers that a complete comparison reached since the copy last
	// was not whole, which was in the step doubted.
	healed   [Nodes]bool
	doubted  int
	wasWhole bool
	losses   []int // each step in which the copy said that it is not whole
	// questions has the roots that it asked for, by the number of the question.
	questions map[uint64]question

	followed  int64 // the cursor of a program that follows the changes
	followedS int64 // and its site
	mirror    [Keys]replica.Sum
	// sent is the counter in /run: the one at the last message of this boot.
	sent      int64
	announced replica.Changed
	raced     bool // a program wrote since the last event
	begun     int  // the first edit that can have come during the event

	back counterFault

	// locked is how many times the agent does not get the write lock, because a program
	// keeps it. unsealed is what the agent saved about the rows that left meanwhile.
	locked int
	// dies is the fault, "kill" or "power", that ends the agent after its next event
	// with messages or a new list, before it saves or sends anything.
	dies     string
	unsealed []replica.Unsealed
	listLost bool // the file with that list is damaged
	fresh    bool // no event came since the start
}

type claimKey struct {
	peer  int
	begun int64
}

// program is one that waits until its edits are durable.
type program struct {
	site          int64
	from, through int64
	edits         []int
	again         bool  // it asks a second time, when no fault is left
	goneBefore    []int // its edits that were in no row when it asked
	reread        bool  // it read its rows again after a new site
}

// race is what another process does while the agent handles an event: an edit,
// or a change counter that goes back.
type race struct {
	after int // how many transactions of the agent come first
	step  Step
}

var errFull = errors.New("the disk is full")

// watched is the store that the agent gets. It lets programs write between
// two transactions, and tells the oracle what the agent did.
type watched struct {
	replica.Store
	w    *World
	node int
}

func (s *watched) race() {
	n := s.w.nodes[s.node]
	if len(n.races) == 0 {
		return
	}
	if n.races[0].after--; n.races[0].after < 0 {
		step := n.races[0].step
		n.races = n.races[1:]
		if step.Kind == "setback" {
			s.w.setBack(s.node, step)
			return
		}
		s.w.Stats["edits during an event"]++
		s.w.write(s.node, step)
	}
}

func (s *watched) View(f func(replica.Tx) error) error {
	s.race()
	return s.Store.View(func(tx replica.Tx) error {
		return f(&watchedTx{Tx: tx, node: s.w.nodes[s.node]})
	})
}

func (s *watched) Update(f func(replica.Tx) error) error {
	s.race()
	n := s.w.nodes[s.node]
	if n.full {
		return errFull
	}
	s.w.look(s.node)
	tx := &watchedTx{node: n}
	err := s.Store.Update(func(inner replica.Tx) error {
		tx.Tx = inner
		return f(tx)
	})
	if err != nil {
		return err
	}
	for _, l := range tx.lost {
		s.w.Stats["lost records written"]++
		id := s.w.oracle.byRow[identity(l.Row)]
		if id == 0 && l.Reason != replica.LostDamaged {
			// A damaged copy of the edit lost to a later one. The record does
			// not keep the edit, but it is a loss that the writer hears of.
			id = s.w.oracle.byStamp[stampKey{keyNumber(l.Row.Key), l.Row.Version.Stamp}]
			if e := &s.w.oracle.edits[id]; id != 0 && !e.lost {
				e.lost, e.day = true, l.Day
			}
			continue
		}
		if id != 0 {
			s.w.log("      node %d: lost record of edit %d, day %d, %s", s.node, id, l.Day, l.Reason)
			if e := &s.w.oracle.edits[id]; !e.lost || l.Day < e.day {
				e.lost, e.day = true, l.Day
			}
			// An edit that the node had already can come again, with a repeated
			// push. Or its record comes to the next disk of the node, after the
			// receipt for the edit itself was sent.
			if e := &s.w.oracle.edits[id]; n.view.rows[e.key] != id && l.Reason != replica.LostDamaged && e.ever&(1<<s.node) == 0 {
				e.beaten |= 1 << s.node
			}
			n.view.addLost(id, l)
			n.view.dirty = append(n.view.dirty, id)
		}
	}
	return nil
}

func (s *watched) TryUpdate(f func(replica.Tx) error) (bool, error) {
	if n := s.w.nodes[s.node]; n.locked > 0 {
		n.locked--
		return false, nil
	}
	return true, s.Update(f)
}

func (s *watched) Sync() error {
	s.race()
	if err := s.Store.Sync(); err != nil {
		return err
	}
	s.w.synced(s.node)
	return nil
}

type watchedTx struct {
	replica.Tx
	node *node
	lost []replica.LostRecord
}

func (t *watchedTx) State() (replica.State, error) {
	st, err := t.Tx.State()
	if err != nil {
		return st, err
	}
	return t.node.back.state(st)
}

func (t *watchedTx) AddLost(l replica.LostRecord) error {
	t.lost = append(t.lost, l)
	return t.Tx.AddLost(l)
}

// find ends the time in which the agent counts on a row that its disk lost.
func (n *node) find(k, step int) {
	if n.lost[k] != 0 {
		if n.found == nil {
			n.found = map[int]int{}
		}
		n.found[n.lost[k]], n.lost[k] = step, 0
	}
}

func (n *node) foundSince(step int, is func(id int) bool) bool {
	for id, at := range n.found {
		if at >= step && is(id) {
			return true
		}
	}
	return false
}
