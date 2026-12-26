package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

const mountedMessage = "A pod has the copy mounted and can write to it"

func (a *nodeAgent) reportAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.databases {
		nudge(d.publish)
	}
}

func (d *database) reference(f facts) events.ObjectReference {
	r := events.ObjectReference{APIVersion: sqlite.APIVersion, Kind: "DatabaseCopy", Namespace: f.Namespace, Name: sqlite.CopyName(f.Name, d.agent.cfg.Node)}
	if held := d.object(f); held != nil {
		r.Name, r.UID = held.Name, string(held.UID)
	}
	return r
}

// object is the DatabaseCopy of this copy in the watch, or nil.
func (d *database) object(f facts) *sqlite.DatabaseCopy {
	return copyIn(d.agent.cluster.copies.View, f, d.agent.cfg.Node)
}

// copyOf finds the DatabaseCopy of a node in a watch of its copies. It needs
// the lock.
func (a *nodeAgent) copyOf(d *database, v informer.View, node string) *sqlite.DatabaseCopy {
	return copyIn(v, d.facts, node)
}

func copyIn(v informer.View, f facts, node string) *sqlite.DatabaseCopy {
	for _, name := range []string{sqlite.CopyName(f.Name, node), sqlite.LongCopyName(f.Name, node)} {
		if held, ok := informer.Cached[sqlite.DatabaseCopy](v, f.Namespace+"/"+name); ok && held.IsFor(types.UID(f.UID.String()), node) {
			return held
		}
	}
	return nil
}

// warn posts an Event about something that is no condition.
func (d *database) warn(reason, message string) {
	d.log.Warn("Reporting a problem of the copy", "reason", reason, "message", message)
	if f := d.current(); f.Name != "" {
		d.agent.recorder.Warning(d.reference(f), reason, message)
	}
}

// note posts an Event about something that needs nobody.
func (d *database) note(reason, message string) {
	if f := d.current(); f.Name != "" {
		d.agent.recorder.Normal(d.reference(f), reason, message)
	}
}

// report writes the DatabaseCopy when something that a person acts on has
// changed. The metrics have the exact numbers. See reportpace.go for the pauses.
func (d *database) report(ctx context.Context) {
	var last, refused time.Time // when the last write was, and until when none follows one that failed
	var said lastWrite
	retry, pause := firstRetry, firstRetry
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case done := <-d.safety.takeBack:
			said.class = "" // The rest of the status can be old.
			err := d.writeNotSafe()
			if err == nil {
				said.took(sqlite.SafeToRemove)
			}
			done <- err
		case <-d.publish:
		case <-again:
		}
		again = nil
		d.convertWithoutPods()
		exists, err := d.create()
		if !exists {
			said.forget()
			if err != nil {
				d.log.Error("Creating the DatabaseCopy", "after", retry, "error", err)
				again = time.After(retry)
				retry = min(2*retry, lastRetry)
			}
			continue // The watch brings the new object, and that signals again.
		}
		retry = firstRetry
		if why := d.takeKept(); why.reason != "" {
			d.warn(why.reason, why.message)
		}
		if left := time.Until(refused); left > 0 {
			again = time.After(left)
			continue
		}
		early := !last.IsZero() && time.Until(last.Add(d.agent.cfg.Pace.Status)) > 0
		wrote, err := d.write(&said, early)
		if err != nil {
			d.log.Error("Writing the DatabaseCopy", "after", pause, "error", err)
			// A refused write can leave no watch event that starts another.
			again, refused = time.After(pause), time.Now().Add(pause)
			pause = min(2*pause, refusedLongest)
		} else {
			pause = firstRetry
		}
		if wrote || err != nil {
			last = time.Now()
		}
		if err == nil && early {
			again = time.After(time.Until(last.Add(d.agent.cfg.Pace.Status)))
		}
	}
}

// create makes the DatabaseCopy when there is none. The peers wait for it, so
// it does not wait for the pause between two reports.
func (d *database) create() (exists bool, err error) {
	c, f := d.agent.cluster, d.current()
	if f.Name == "" || !c.copies.View.Ready() || !c.databases.Ready() || !c.nodes.Ready() {
		return false, nil // The first view that is ready signals again.
	}
	if d.object(f) != nil {
		return true, nil
	}
	if f.Registered {
		return false, nil // It was deleted, and the copy decides whether it goes.
	}
	owner, ok := informer.Cached[sqlite.Database](c.databases, f.Namespace+"/"+f.Name)
	if !ok || string(owner.UID) != d.uid.String() {
		return false, nil
	}
	// The operator deletes the DatabaseCopy of a node that is gone, and would
	// delete this one again.
	if _, ok := informer.Cached[core.Node](c.nodes, d.agent.cfg.Node); !ok {
		return false, nil
	}
	next := sqlite.DatabaseCopy{
		TypeMeta: meta.TypeMeta{APIVersion: sqlite.APIVersion, Kind: "DatabaseCopy"},
		ObjectMeta: meta.ObjectMeta{Name: sqlite.CopyName(f.Name, d.agent.cfg.Node), Namespace: f.Namespace, OwnerReferences: []meta.OwnerReference{{
			APIVersion: sqlite.APIVersion, Kind: "Database", Name: f.Name, UID: owner.UID, Controller: new(true)}}},
		Spec: sqlite.DatabaseCopySpec{Node: d.agent.cfg.Node, DatabaseUID: owner.UID},
	}
	err = d.post(next)
	if errors.Is(err, apiclient.ErrConflict) {
		err = d.conflict(next)
	}
	if errors.Is(err, apiclient.ErrNamespaceTerminating) {
		return false, nil // The Database goes too.
	}
	return false, err
}

func (d *database) post(next sqlite.DatabaseCopy) error {
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return d.agent.cfg.Client.RequestJSON("POST", copiesPath(next.Namespace), body, nil)
}

// conflict looks at the object that has the name already.
func (d *database) conflict(next sqlite.DatabaseCopy) error {
	node := d.agent.cfg.Node
	other, err := apiclient.Get[sqlite.DatabaseCopy](d.agent.cfg.Client, copiesPath(next.Namespace)+"/"+next.Name)
	if err != nil {
		return fmt.Errorf("reading the DatabaseCopy with the name %s: %w", next.Name, err)
	}
	if other.IsFor(types.UID(d.uid.String()), node) {
		return nil // The watch brings it.
	}
	if owner := meta.GetControllerOf(other); owner != nil && owner.Name == next.OwnerReferences[0].Name && other.Spec.Node == node {
		return fmt.Errorf("the DatabaseCopy %s of a deleted Database is still there", next.Name)
	}
	next.Name = sqlite.LongCopyName(next.OwnerReferences[0].Name, node)
	if err := d.post(next); !errors.Is(err, apiclient.ErrConflict) {
		return err
	}
	return nil // The watch brings it.
}

func copiesPath(namespace string) string {
	return "/apis/" + sqlite.APIVersion + "/namespaces/" + namespace + "/databasecopies"
}

// write brings the object up to date. An early one comes in the pause after another, and
// only takes back what is not true any more.
func (d *database) write(said *lastWrite, early bool) (wrote bool, err error) {
	c := d.agent.cluster
	f := d.current()
	held := d.object(f)
	if held == nil || early && !said.anything(held) {
		return false, nil
	}
	d.recallDiskError(held)
	s := d.board.read()
	uid := held.UID
	d.forgetMounts()
	s.unwanted, s.asksAgain = f.Unwanted && !f.Durable, d.asksAgainAt()
	d.checkSafe(&s)
	list, bad := d.conditions(s)
	if early {
		if !said.takesBack(held, list) {
			return false, nil
		}
		list = said.without(held, list)
	}
	now := class(s, list)
	if now == said.class {
		return false, nil
	}
	if slices.ContainsFunc(list, func(c sqlite.Condition) bool {
		return c.Type == sqlite.SafeToRemove && c.Status == conditions.True
	}) && !d.maySaySafe(&s) {
		if list, bad = d.conditions(s); early {
			list = said.without(held, list)
		}
		now = class(s, list)
	}
	var transitions []sqlite.Condition
	wrote, err = informer.SettleStatus[sqlite.DatabaseCopy](d.agent.cfg.Client, c.copies.Versions, copiesPath(f.Namespace)+"/"+held.Name, held, func(o *sqlite.DatabaseCopy) bool {
		if o.UID != uid {
			return false // Another one has the name by now.
		}
		transitions = nil
		o.APIVersion, o.Kind = sqlite.APIVersion, "DatabaseCopy"
		next := slices.Clone(o.Status.Conditions)
		for _, condition := range list {
			condition.ObservedGeneration = o.Generation
			if conditions.Set(&next, condition) {
				transitions = append(transitions, condition)
			}
		}
		o.Status.Conditions = next
		if s.measured {
			o.Status.UnsentEdits, o.Status.LostEdits, o.Status.OldestUnsentEdit = int64(s.unsent.Count), int64(s.lost), nil
			if s.unsent.Oldest != 0 {
				o.Status.OldestUnsentEdit = &meta.Time{Time: millis(s.unsent.Oldest)}
			}
		}
		if s.pageSize != 0 {
			o.Status.PageSize = int32(s.pageSize)
		}
		o.Status.Comparisons = comparisons(o.Status.Comparisons, s, f)
		return true
	})
	if err != nil {
		said.forget() // The API server can have taken it.
		return false, err
	}
	said.wrote(held, now, list)
	for _, t := range transitions {
		if t.Type == sqlite.SafeToRemove && t.Status == conditions.False {
			// The object changed, so a True that is still on its way is too old.
			if err := d.changeSaidSafe(func(n *saidSafe) { n.Said = false }); err != nil {
				d.log.Warn("The next mount writes the DatabaseCopy once more", "error", err)
			}
		}
		d.agent.recorder.Transition(d.reference(f), t, bad[t.Type])
	}
	return wrote, nil
}

// comparisons keeps what an earlier life of the agent reported about a peer
// that it did not compare with yet.
func comparisons(old []sqlite.Comparison, s shown, f facts) (next []sqlite.Comparison) {
	for _, c := range old {
		if _, listed := f.Peers[c.Peer]; listed && s.compared[c.Peer].at.IsZero() {
			next = append(next, c)
		}
	}
	for peer, c := range s.compared {
		next = append(next, sqlite.Comparison{Peer: peer, FinishedAt: meta.Time{Time: c.at}, DifferingRows: int64(c.rows), Complete: c.complete})
	}
	slices.SortFunc(next, func(a, b sqlite.Comparison) int { return strings.Compare(a.Peer, b.Peer) })
	return next
}

// class is what has to change before the status is written again. A count
// changes its class with its number of digits. The comparisons count once an
// hour, so their times in the status are never much older than that.
func class(s shown, list []sqlite.Condition) string {
	var b strings.Builder
	for _, c := range list {
		fmt.Fprintln(&b, c.Type, c.Status, c.Reason)
		if c.Reason == damagedFileNotRead || c.Reason == waitingForAnswers || c.Type == sqlite.Damaged && s.waits != "" || c.Type == sqlite.DiskFull {
			fmt.Fprintln(&b, c.Message) // It names what a person looks for.
		}
	}
	digits := func(n int) int { return int(math.Ceil(math.Log10(float64(n) + 1))) }
	for _, table := range slices.Sorted(maps.Keys(s.doubtful)) {
		fmt.Fprintf(&b, "%q %d\n", table, digits(int(s.doubtful[table])))
	}
	fmt.Fprintln(&b, s.pageSize, s.measured, digits(s.unsent.Count), digits(s.lost), s.catching, s.away, s.needSchema)
	for _, peer := range slices.Sorted(maps.Keys(s.compared)) {
		c := s.compared[peer]
		fmt.Fprintln(&b, peer, c.complete, c.at.Truncate(time.Hour).Unix(), digits(c.rows))
	}
	return b.String()
}

func (d *database) conditions(s shown) (list []sqlite.Condition, bad map[string]conditions.Status) {
	bad = map[string]conditions.Status{sqlite.Damaged: conditions.True, sqlite.DiskFull: conditions.True, sqlite.DiskFailed: conditions.True, sqlite.CaughtUp: conditions.False}
	set := func(kind string, holds bool, reason, message string) {
		status := conditions.False
		if holds {
			status = conditions.True
		}
		list = append(list, sqlite.Condition{Type: kind, Status: status, Reason: reason, Message: message})
	}
	if s.reason != "" {
		set(sqlite.Ready, s.ready, s.reason, s.message)
		if s.reason == "NotOpen" || s.reason == sqlite.Repairing || s.reason == "OutOfMemory" || s.reason == "TooManyOpenFiles" || s.reason == "SchemaRefused" {
			bad[sqlite.Ready] = conditions.False
		}
	}
	unread := d.notReadBack(s)
	switch {
	case s.waits == sqlite.DamagedFileNotKept || s.waits == sqlite.FileDamaged:
		set(sqlite.Damaged, true, s.waits, s.damaged)
	case len(unread) > 0:
		set(sqlite.Damaged, true, sqlite.FileDamaged, "The file was damaged, and the agent emptied it. The disk does not let the agent read the rows back, so they are only in the damaged file, which can have edits that no other node has. "+
			"The condition "+s.waits+" says what to do. Do not delete the damaged file before the agent has read it: "+short(unread))
	case s.damaged != "":
		set(sqlite.Damaged, true, sqlite.FileDamaged, "SQLite cannot read the file, and it could not be made again: "+s.damaged)
	case len(s.doubtful) > 0:
		set(sqlite.Damaged, true, "RowsDamaged", "The contents of some rows can be wrong, because a disk damaged them or no trigger saw them, and no node in reach has others. "+
			"Every node has these contents, and its copy says the same. The copy with the Event DamagedRowsFound or WrittenWithoutTriggers is where this began. "+
			"Write the rows again, or bring back a node that has them. Rows in each table: "+short(perTable(s.doubtful)))
	case s.measured:
		set(sqlite.Damaged, false, "NoDamageFound", "No damage is known")
	}
	switch {
	case s.waits == sqlite.DiskFull || s.waits == sqlite.DiskFailed:
		message := "The copy cannot open because of the disk, and can have edits that no other copy has. The condition " + s.waits + " says what to do"
		set(sqlite.SafeToRemove, false, s.waits, message)
		set(sqlite.SafeToEvict, false, s.waits, message)
	case s.waits != "":
		const message = "The file is damaged and can have edits that no other copy has. The agent cannot repair it until a person acts. The condition Damaged says what to do"
		set(sqlite.SafeToRemove, false, s.waits, message)
		set(sqlite.SafeToEvict, false, s.waits, message)
	case s.reason == sqlite.Repairing || s.damaged != "":
		// It also replaces what an earlier agent said about the healthy file.
		const message = "The agent repairs the damaged file, which can have edits that no other copy has"
		set(sqlite.SafeToRemove, false, sqlite.Repairing, message)
		set(sqlite.SafeToEvict, false, sqlite.Repairing, message)
	case s.measured || s.failure != "":
		needed, err := d.agent.state.needed(d.uid)
		switch {
		case err != nil:
			// Nothing announces that the disk reads again.
			time.AfterFunc(d.agent.cfg.Pace.Again, func() { nudge(d.publish) })
			set(sqlite.SafeToRemove, false, damagedFileNotRead, "The agent cannot look whether the node has a damaged file with edits that no other node has: "+err.Error())
		case len(needed) > 0:
			set(sqlite.SafeToRemove, false, damagedFileNotRead, "These damaged files can have edits that did not come back. The agent reads a file whose name ends in unread again, after an hour or later and after a reboot. "+
				"When nobody needs the edits, delete these: "+short(needed))
		case s.safe && s.unwanted && s.answers.held && s.asksAgain.IsZero():
			set(sqlite.SafeToRemove, true, sqlite.DeletedBefore, "This DatabaseCopy was deleted before, when the copy could have the only edits. Now enough durable copies on other nodes have everything, so the operator deletes it, and the agent removes the copy")
		case s.safe && !s.unwanted:
			set(sqlite.SafeToRemove, true, "HeldElsewhere", "Enough durable copies on other nodes have everything that this copy has")
		case s.hidden:
			set(sqlite.SafeToRemove, false, sqlite.Mounted, hiddenMessage)
		case s.mounted:
			set(sqlite.SafeToRemove, false, sqlite.Mounted, mountedMessage)
		case s.unwanted && !s.answers.enough && len(s.answers.waits) > 0:
			set(sqlite.SafeToRemove, false, waitingForAnswers, fmt.Sprintf("This DatabaseCopy was deleted before. The copy goes when %d other durable nodes have compared with it since then and have everything. These have not: %s", s.answers.copies, short(s.answers.waits)))
		case s.unwanted && s.answers.held && !s.asksAgain.IsZero():
			set(sqlite.SafeToRemove, false, waitingForAnswers, "This DatabaseCopy was deleted before, and too few durable nodes answered in time. The operator deletes it again when a link to a durable node changes, or after "+s.asksAgain.UTC().Format(time.RFC3339))
		default:
			set(sqlite.SafeToRemove, false, "NotHeldElsewhere", "Too few connected durable copies are known to have every row that this copy has")
		}
		if s.evictable {
			set(sqlite.SafeToEvict, true, "HeldElsewhere", "Enough durable copies on other nodes have every edit that this copy has, or the node that wrote it is connected and sends it")
		} else {
			set(sqlite.SafeToEvict, false, "NotHeldElsewhere", "This copy can have edits that too few other durable copies have, and that no connected node sends")
		}
	}
	if len(s.needSchema) > 0 {
		set(sqlite.CaughtUp, false, "WaitingForSchema", "The copy waits for a schema that has the tables and the columns of rows on these nodes: "+short(s.needSchema))
	} else if len(s.away) > 0 {
		set(sqlite.CaughtUp, false, "WaitingForDurableCopies", "The copy waits for the durable copies on these nodes: "+
			short(s.away)+". If a node is gone for good, make sure that its machine is off, and then delete its Node or its DatabaseCopy")
	} else if len(s.catching) > 0 {
		set(sqlite.CaughtUp, false, "Comparing", "The copy still compares its rows with the durable copies on these nodes, which are connected: "+short(s.catching))
		bad[sqlite.CaughtUp] = "" // Nobody has to do anything.
	} else if s.open {
		set(sqlite.CaughtUp, true, "NothingWaits", "No request waits for another durable copy")
	}
	if now := time.Now(); s.disk.lasts(d.agent.cfg.Pace, now) {
		set(sqlite.DiskFailed, true, "ReadOrWriteFailed", diskFailedMessage+s.disk.Text)
	} else {
		set(sqlite.DiskFailed, false, "NoDiskError", "SQLite had no error of the disk in the last day")
	}
	var needed []string
	if d.agent.space.short() {
		var err error
		if needed, err = d.agent.state.needed(d.uid); err != nil {
			d.log.Error("Looking for damaged files", "error", err)
		}
	}
	files := ""
	if s.waits == sqlite.FileDamaged || s.waits == sqlite.DiskFull || s.waits == sqlite.DiskFailed {
		// The closed copy still brings back what it can of the files that it did not read.
		var later []string
		for _, dir := range needed {
			if !strings.HasSuffix(dir, "."+incompleteFile) {
				later = append(later, dir)
			}
		}
		needed = slices.DeleteFunc(needed, func(dir string) bool { return slices.Contains(later, dir) })
		if len(later) > 0 {
			files = ". The agent has not read these damaged files to their end, and tries again. Keep them, unless nobody needs their edits: " + short(later)
		}
	}
	if len(needed) > 0 {
		files += ". These damaged files can have edits that did not come back, so the agent does not delete them. Delete them when nobody needs them: " + short(needed)
	}
	if d.agent.space.full() {
		set(sqlite.DiskFull, true, "ReserveReleased", "The disk of the copies is full, and the agent gave up its reserve. Free some space"+files)
	} else if files != "" && d.agent.space.short() {
		set(sqlite.DiskFull, true, "DamagedFilesKept", "The disk of the copies has little room"+files)
	} else {
		set(sqlite.DiskFull, false, "ReserveKept", "The disk has space")
	}
	return list, bad
}

// notReadBack are the damaged files that wait for the disk, as the closed copy does. The
// file in their place is healthy, but it lacks what they have, so a person has to know.
func (d *database) notReadBack(s shown) (dirs []string) {
	if s.waits != sqlite.DiskFull && s.waits != sqlite.DiskFailed {
		return nil
	}
	files, err := d.agent.state.damagedFiles(d.uid, unreadFile)
	if err != nil {
		d.log.Error("Looking for damaged files", "error", err)
	}
	for _, f := range files {
		dirs = append(dirs, f.dir)
	}
	return dirs
}

func perTable(rows map[string]int64) (list []string) {
	for _, table := range slices.Sorted(maps.Keys(rows)) {
		list = append(list, fmt.Sprintf("%s %d", table, rows[table]))
	}
	return list
}

// short keeps a message readable in a cluster with many nodes.
func short(names []string) string {
	if len(names) > 10 {
		return fmt.Sprintf("%s, and %d more", strings.Join(names[:10], ", "), len(names)-10)
	}
	return strings.Join(names, ", ")
}
