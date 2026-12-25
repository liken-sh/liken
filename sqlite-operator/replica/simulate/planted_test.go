package simulate_test

import "cmp"

// A patch replaces a text that occurs once in a file of the replica package
// or of the simulator.
type patch struct{ file, old, new string }

// planted is a bug that the simulator has to find. The patches go in with go build -overlay, so the real code has
// no branch for a bug, and a patch that no longer fits the code fails the
// test.
type planted struct {
	name    string
	patches []patch
	// replay names a history that is saved for another reason and finds the bug too.
	// Else the history is in testdata/planted, under the name of the bug.
	replay string
	// test names a test of the replica package that finds the bug, when no history can.
	test string
	// without removes another defence that hides the bug. The simulator must
	// find nothing with these patches alone.
	without []patch
}

func (b planted) history() string {
	return cmp.Or(b.replay, "testdata/planted/"+b.name+".json")
}

// Some defences matter so rarely that random histories do not reach them. Tests of
// package replica plant those situations: TestAnAnnouncementOfAnEarlierLifeProvesNothing,
// TestWhatACopyAnnouncesSurvivesAPowerCut, TestALostRecordFromBeforeTheStartIsProvedToo,
// TestAnEditDoesNotClaimWhatARowWithNoVersionWas,
// TestAnEditIsNamedWhenTheOneOnTopOfItLost, TestTheListStaysUntilTheChecksumsAreOnTheDisk,
// TestARowOnTheListIsCheckedBeforeItLeavesAgain, and TestTheFirstOfTwoDamagedVersionsStaysWithASlowClock.
//
// The count of the edits that left no trace hides most bugs about a row that lost its
// version. TestAProgramHearsThatTheDiskLostAPartOfItsRow,
// TestAProgramHearsThatAPeerReplacedARowWithNoVersion, and
// TestEachPageOfStraysEndsWhole find those. When a comparison does not make wrong
// fingerprints again, the next edit in the leaf does, and only
// TestAMisplacedRowThatLosesItsVersionLeavesItsOldLeaf shows the time in between.
var plantedBugs = []planted{
	// The order of versions and what one of them saw.
	{name: "tie-by-arrival", patches: []patch{{"merge.go",
		`incomingWins := Compare(in, mine.Row) > 0`,
		`incomingWins := in.Version.At >= mine.Row.Version.At`}}},
	{name: "plain-clock", patches: []patch{{"version.go",
		`v.At = max(now, old.At+1)`,
		`v.At = now`}}},
	{name: "join-seen", patches: []patch{{"merge.go",
		"\tif incomingWins {\n\t\tm.touchOld(mine) // of an edit that has no checksum yet\n\t\treturn Held, m.put(in)",
		"\tif incomingWins {\n\t\tif unseen {\n\t\t\tin.Version.Past = append(in.Version.Past[:len(in.Version.Past):len(in.Version.Past)], Run{mine.Version.Site, mine.Version.From, mine.Version.N})\n\t\t}\n\t\treturn Held, m.put(in)"}}},
	{name: "row-counter-vector", patches: []patch{{"version.go",
		`return r.Site == site && r.From <= n && n <= r.Through`,
		`return r.Site == site && n <= r.Through`}}},

	// The merge.
	{name: "long-chain-forgets-an-edit", patches: []patch{{"merge.go",
		"if incomingWins && !unseen {",
		"if incomingWins && !unseen && m.c.now < 0 {"}}},
	{name: "lost-only-when-mine-loses", patches: []patch{{"merge.go",
		"if unseen {\n\t\tif err := m.lose(loser, &winner.Version, reason)",
		"if unseen && incomingWins {\n\t\tif err := m.lose(loser, &winner.Version, reason)"}}},
	{name: "merge-skips-feed", patches: []patch{{"copy.go",
		`if st.Seq != c.seen.Seq || st.Site != c.seen.Site {`,
		`if st.Seq != c.seen.Seq && len(c.out.Sends) == 0 || st.Site != c.seen.Site {`}}},
	{name: "unknown-column-dropped", patches: []patch{{"merge.go",
		"\tif !m.tx.Knows(in) {",
		`	if !m.tx.Knows(in) {
		var known []Column
		for _, column := range in.Version.Columns {
			one := in
			one.Version.Columns = []Column{column}
			if m.tx.Knows(one) {
				known = append(known, column)
			}
		}
		in.Version.Columns = known
	}
	if !m.tx.Knows(in) {`}}},
	{name: "delete-of-an-absent-row-ignored", patches: []patch{{"merge.go",
		"if !ok {\n\t\tif err := m.loseStray(in)",
		"if !ok && in.Version.Dead {\n\t\treturn Held, nil\n\t}\n\tif !ok {\n\t\tif err := m.loseStray(in)"}}},

	// The fingerprints.
	{name: "fingerprint-omits-site", patches: []patch{
		{"version.go", `func (r Row) Sum() Sum { return`, `func (r Row) Sum() Sum { r.Version.Site = 0; return`},
		{"push.go", `sumOf(encoded) != row.Sum`, `row.Row.Sum() != row.Sum`}}},
	{name: "fingerprint-omits-contents", patches: []patch{
		{"version.go", `func (r Row) Sum() Sum { return`, `func (r Row) Sum() Sum { r.Version.Columns = nil; return`},
		{"push.go", `sumOf(encoded) != row.Sum`, `row.Row.Sum() != row.Sum`}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: a scrub has to drop the damaged record of a loss, no other node may have
	// that record, and then a program has to ask for that very edit.
	{name: "dropped-record-forgotten", patches: []patch{{"lost.go",
		"c.lost.unreadable[sum] = mark\n",
		"_ = mark\n\t\t\t\tdelete(c.lost.unreadable, sum)\n"}}},
	{name: "drop-of-a-record-leaves-the-comparison-whole", patches: []patch{{"lost.go",
		"if len(gone) > 0 {",
		"if len(gone) > 0 && c.now < 0 {"}}},
	{name: "leaves-not-read-after-a-rest", patches: []patch{{"rest.go",
		"if !c.tree.absent(branch) {",
		"if branch < 255 {"}}},
	{name: "tree-forgets-the-old-checksum", patches: []patch{{"fingerprint.go",
		"\tsum.xor(t.leaf(leaf))\n",
		""}}},

	// What a peer has.
	{name: "trust-sent", patches: []patch{{"compare.go",
		`return ch.compare == cmp })`,
		`return ch.compare == cmp && ch.bytes < 0 })`}}},
	{name: "through-advanced-on-send", patches: []patch{{"push.go",
		"\tp.chunks = append(p.chunks, ch)\n",
		"\tp.chunks = append(p.chunks, ch)\n\tif ch.last && ch.stream == p.stream {\n\t\tp.through = ch.upto\n\t\tc.credit(p)\n\t}\n"}}},
	{name: "through-on-a-push-that-stopped-early", patches: []patch{{"push.go",
		"\t\t\tearly = true\n",
		"\t\t\tearly = false\n"}}},
	{name: "through-skips-the-record-of-a-lost-edit", patches: []patch{{"push.go",
		"push.Lost = append(push.Lost, r)",
		"_ = push.Lost"}}},
	{name: "receipt-before-fsync", patches: []patch{{"copy.go",
		`case Hello, AskRoot,`,
		`case Receipt, Hello, AskRoot,`}}},
	{name: "ship-before-fsync", without: []patch{{"simulate/faults.go",
		`n.newSite = true // the boot ID is another one`,
		`n.newSite = n.newSite || n.lies`}}, patches: []patch{{"copy.go",
		`case Hello, AskRoot,`,
		`case Push, Hello, AskRoot,`}}},
	{name: "receipt-for-any-version", patches: []patch{{"push.go",
		`if ch.id != m.Chunk || ch.acked || len(m.Results) != len(ch.rows) || m.Through != ch.wire {`,
		`if ch.acked || len(m.Results) != len(ch.rows) {`}}},
	{name: "receipt-of-an-earlier-link", patches: []patch{{"peer.go",
		`if !p.connected || m.Token != p.token {`,
		`if !p.connected {`}}},
	{name: "refusal-counts-as-held", patches: []patch{{"push.go",
		"\t\t\t\tch.refused = true\n",
		""}}},
	// The extra push for a program that waits beside an import.
	{name: "waited-row-goes-with-the-stream", patches: []patch{{"waited.go",
		"if !p.connected || !p.durable || p.extra != nil ||",
		"if c.now >= 0 || !p.connected || !p.durable || p.extra != nil ||"}}},
	{name: "run-proves-the-edit-of-another-row", patches: []patch{{"wait.go",
		"w.exact = w.from < w.through && int64(len(w.rows)) == w.through-w.from",
		"w.exact = w.from < w.through"}}},
	{name: "refused-row-proves-its-wait", patches: []patch{{"waited.go",
		"return m.Results[place] == Refused",
		"return m.Results[place] == 0"}}},
	{name: "extra-receipt-proves-every-wait", patches: []patch{{"waited.go",
		"\tfor _, pr := range x.proofs {\n",
		"\tfor _, w := range c.waits {\n\t\tw.proved[p] = true\n\t}\n\tfor _, pr := range x.proofs {\n"}}},
	{name: "later-row-proves-an-edit-that-it-never-saw", patches: []patch{{"waited.go",
		"if !push.Rows[place].Version.Saw(Stamp{Site: w.site, N: n}) {",
		"if n < 0 {"}}},
	{name: "extra-push-that-lost-is-not-told", patches: []patch{{"waited.go",
		"if r == Lost {",
		"if r == Lost && c.now < 0 {"}}},

	{name: "credit-outlives-the-disk", patches: []patch{
		{"peer.go", "\t\t\tc.forget(p)\n", ""},
		{"peer.go", "\tc.forget(p)\n\tif", "\tif"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: a program has to get its answer between the greeting of a peer with a new
	// disk and the first answer of that peer.
	{name: "credit-stays-until-the-first-answer", patches: []patch{{"peer.go",
		"\tc.forget(p)\n\tif",
		"\tif"}}},
	{name: "comparison-proves-its-end", patches: []patch{{"compare.go",
		`p.confirmed = max(p.confirmed, cmp.seq)`,
		`p.confirmed = max(p.confirmed, c.seen.Seq)`}}},
	{name: "edit-on-an-unsent-edit-loses-silently", patches: []patch{{"merge.go",
		"\t\tif send {\n",
		"\t\tif own {\n"}}},
	{name: "comparison-forgets-a-greater-row", patches: []patch{{"compare.go",
		`if ok && (results[i] == Refused || mine.Version.Stamp != r.Version.Stamp) {`,
		`if ok && (results[i] == Refused || mine.Seq < 0) {`}}},
	{name: "refused-row-proves-the-one-here", patches: []patch{{"compare.go",
		`if ok && (results[i] == Refused || mine.Version.Stamp != r.Version.Stamp) {`,
		`if ok && results[i] != Refused && mine.Version.Stamp != r.Version.Stamp {`}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: the disk has to lose a row while a program waits for everything, and the
	// comparison that ends the wait has to be the one that notices it.
	{name: "noticed-loss-changes-nothing", patches: []patch{{"rest.go",
		`c.missing = c.missing || differs != Sum{}`,
		`c.missing = c.missing && differs != Sum{}`}}},
	{name: "edit-hides-a-lost-row", patches: []patch{{"fingerprint.go",
		"if sum == known {",
		"if sum == known || u.c.now >= 0 {"}}},
	{name: "leaf-that-changed-already-is-a-loss", patches: []patch{{"fingerprint.go",
		`changed || known == (Sum{}) && !moved`,
		`changed && known == (Sum{})`}, {"rest.go",
		`if _, ok := touched[leaf]; !ok {`,
		`if _, changed := touched[leaf]; !changed || changed {`}}},
	{name: "wait-is-not-proved-again", patches: []patch{{"copy.go",
		`	c.keepProving()
`, ``}}},

	// The answers to a program and to a person.
	{name: "count-any-node", patches: []patch{{"wait.go",
		`if p.durable && p.proves(w) {`,
		`if p.proves(w) {`}}},
	{name: "ack-by-equality", patches: []patch{{"merge.go",
		`if reason != LostDamaged {`,
		`if reason == "" {`}}},
	{name: "edit-under-a-lost-one-not-told", patches: []patch{{"version.go",
		`if r.Site != site {`,
		`if r.Site != site || r.Through != v.N {`}}},
	{name: "cut-history-not-told", patches: []patch{{"version.go",
		`if len(v.Past) >= MaxPast && last > 0 {`,
		`if last < 0 {`}}},
	{name: "loss-at-a-peer-not-told", patches: []patch{{"push.go",
		"c.lostAtPeer(ch.rows[j].gone...)",
		"_ = j"}}},
	{name: "unsent-forgotten-after-a-new-site", patches: []patch{{"copy.go",
		"\tst.Site = site\n\tu.left",
		"\tst.Site = site\n\tst.HeldThrough, c.held = st.Seq, st.Seq\n\tu.left"}}},
	{name: "removal-ignores-merged-rows", patches: []patch{{"safety.go",
		"return c.heldElsewhere((*foreign).none)",
		"return c.heldElsewhere(func(*foreign) bool { return true })"}}},
	{name: "eviction-ignores-merged-rows", patches: []patch{{"safety.go",
		"if c.author(site) == nil {",
		"if c.now < 0 && c.author(site) == nil {"}}},
	{name: "eviction-trusts-an-author-that-is-away", patches: []patch{{"foreign.go",
		"if p.connected && p.pinned && p.siteOf == p.session && p.site == site {",
		"if p.site == site {"}}},
	{name: "removal-ignores-lost-records", patches: []patch{{"foreign.go",
		"len(f.rows) == 0 && f.record == 0",
		"len(f.rows) == 0"}}},
	{name: "comparison-proves-later-rows", patches: []patch{{"compare.go",
		"p.lacks.proved(cmp.seq, cmp.record)",
		"p.lacks.proved(c.seen.Seq, c.records)"}}},
	{name: "merged-rows-wait-for-the-backstop", patches: []patch{{"foreign.go",
		"if c.quietAt != 0 && c.now >= c.quietAt {",
		"if c.quietAt != 0 && c.now < 0 {"}, {"foreign.go",
		"if c.announceAt == 0 || c.now < c.announceAt {",
		"if c.announceAt == 0 || c.now < c.announceAt || c.now > 0 {"}}},
	{name: "copy-without-an-object-counts-itself", patches: []patch{{"wait.go",
		"if c.config.Durable && c.config.Registered {",
		"if c.config.Durable {"}}},
	{name: "comparison-leaves-out-what-only-the-peer-has", patches: []patch{{"compare.go",
		"default:\n\t\t\tcmp.want = append(cmp.want, t.Key)",
		"case ok:\n\t\t\tcmp.want = append(cmp.want, t.Key)"}}},
	{name: "announcement-of-other-contents-believed", patches: []patch{{"foreign.go",
		"if a.Root == c.tree.root {",
		"if a.Root != c.tree.root {"}}},
	{name: "announcement-ignores-lost-records", patches: []patch{{"foreign.go",
		"if a.Lost == c.lost.all() {",
		"if true {"}}},

	// Damage, time, and the lost records.
	{name: "doubtful-version-has-the-time-of-an-edit", patches: []patch{{"version.go",
		`at := -max(now, 1)`,
		`at := max(now, 1)`}}},
	{name: "whole-version-not-spread", patches: []patch{{"merge.go",
		`m.then(func() { m.c.doubted = true })`,
		``}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: damage has to take a durable edit from one of the only two copies that have
	// it, and a program has to catch up through that copy before a comparison brings the
	// edit back.
	{name: "copy-with-damage-stays-whole", replay: "testdata/a-durable-edit-is-damaged-where-a-program-catches-up.json", patches: []patch{{"copy.go",
		`	st.Whole = false
	u.then(func() { c.out.NotWhole = true; c.losses++ })
	return u.tx.SetState(st)
}

// leaveSite`,
		`	_ = st
	return nil
}

// leaveSite`}}},
	{name: "doubtful-count-ignores-programs", patches: []patch{{"copy.go",
		`c.recount = c.recount || st.Seq != c.seen.Seq && len(c.doubtful) > 0`,
		``}}},
	{name: "damaged-edit-not-told", patches: []patch{{"damage.go",
		"u.touchOld(ch)\n\tif err := c.distrust(u); err != nil {",
		"u.touchOld(ch)\n\tif err := c.notWhole(u); err != nil {"}}},
	{name: "edit-under-a-damaged-one-not-told", patches: []patch{{"damage.go",
		"u.touchOld(ch)\n\tif err := c.distrust(u); err != nil {",
		"u.touchOld(ch)\n\tif err := c.notWhole(u); c.own[ch.Version.Site] && c.distrust(u) != nil {"}}},
	{name: "only-the-first-damage-takes-a-new-site", patches: []patch{{"copy.go",
		"if u.left {",
		"if u.left || len(c.own) > 1 {"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: a row of another node has to be on this copy and on no second one, and its
	// author has to go away in that moment. The author sends a row to every durable copy at
	// once.
	{name: "wait-for-everything-ignores-merged-rows", replay: "testdata/a-program-waits-for-an-equal-edit-of-another-node.json", patches: []patch{{"wait.go",
		"(w.from < w.through || p.lacks.hasRows(w.through))",
		"true"}}},
	{name: "doubtful-row-not-named", patches: []patch{{"wait.go",
		"return c.nameDoubtful(w)",
		"return nil"}}},
	{name: "replaced-doubtful-row-not-told", patches: []patch{{"merge.go",
		"m.then(func() { m.c.replaced = seq })",
		"_ = seq"}}},
	// The search does not reach this one. A row has its checksum before it leaves, so the
	// copy notices the loss at once, except while a program keeps the lock.
	{name: "edit-with-no-trace-is-durable", patches: []patch{{"wait.go",
		"w.more += gone",
		"_ = gone"}}},
	{name: "seal-puts-the-old-site-back", replay: "testdata/the-first-seal-finds-damage-and-keeps-the-new-site.json", patches: []patch{{"fingerprint.go",
		`if st, err = c.state(u.tx); err != nil { // a damaged`,
		`if _, err = c.state(u.tx); err != nil { // a damaged`}}},
	{name: "file-that-went-back-keeps-its-site", patches: []patch{{"merge.go",
		"if err := m.c.distrust(m.update); err != nil {\n\t\treturn err\n\t}\n\treturn m.readSite()",
		"if err := m.c.notWhole(m.update); err != nil {\n\t\treturn err\n\t}\n\treturn m.readSite()"}}},
	{name: "whole-row-in-the-wrong-leaf-given-up", replay: "testdata/the-place-of-an-edit-in-the-tree-is-damaged.json", patches: []patch{{"store.go",
		"return ch.Sealed && ch.Row.Sum() != ch.Sum ||",
		"return ch.Sealed && (ch.Row.Sum() != ch.Sum || ch.misplaced()) ||"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: the peer has to change a row between its list of the leaves and its list of
	// the versions, and nothing may send that row again later.
	// The next three each make a comparison complete that missed a row. Tests of the core find
	// three more that 20,000 histories did not: a last question before the peer has the rows,
	// an edit that moves a row to a leaf already compared, and a row with an impossible time.
	// In the last one, TellRoot.Losses already protects the programs that catch up.
	{name: "peer-lists-a-leaf-without-its-row", patches: []patch{{"answer.go",
		"if sum != c.tree.leaf(leaf) {",
		"if sum != c.tree.leaf(leaf) && c.now < 0 {"}}},
	{name: "moves-of-the-peer-ignored", patches: []patch{{"compare.go",
		"cmp.rooted && cmp.moves != m.Moves {",
		"cmp.rooted && cmp.moves != m.Moves && c.now < 0 {"}}},
	{name: "move-inside-a-branch-at-rest", patches: []patch{{"rest.go",
		"|| digest(leaves) != c.tree.digests[branch] {",
		"{"}, {"rest.go",
		"|| sum != (Sum{}) && digest(fresh.leaves[b]) != c.tree.digests[b] {",
		"{"}}},
	{name: "wait-counts-on-a-lost-push", replay: "testdata/an-extra-push-is-lost-while-an-import-goes-on.json", patches: []patch{{"push.go",
		"if p.extra != nil && p.extra.id < id {",
		"if p.extra != nil && p.extra.id < id && p.token == 0 {"}}},
	{name: "row-changes-without-its-entry", patches: []patch{{"fingerprint.go",
		"return u.repairIndex()\n}\n",
		"return nil\n}\n"}}},
	{name: "index-hides-a-row", patches: []patch{{"rest.go",
		"if listed != c.tree.leaf(leaf) {",
		"if listed != c.tree.leaf(leaf) && c.now < 0 {"}}},
	// No history shows this one. When all is quiet, each copy starts again, and a start
	// reads every row. A scrub finds the damage up to a day earlier, which only a test sees.
	{name: "scrub-without-the-fingerprints", test: "TestAScrubFindsThatARowIsGone", patches: []patch{{"damage.go",
		"return c.store.View(func(tx Tx) error { return c.reload(tx, nil) })\n\t})\n\treturn out, whole, err",
		"return nil\n\t})\n\treturn out, whole, err"}}},
	{name: "leaf-without-one-of-its-rows-believed", patches: []patch{{"compare.go",
		"if sum != c.tree.leaf(theirs.Leaf) {",
		"if sum != c.tree.leaf(theirs.Leaf) && c.now < 0 {"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: a scrub has to put a row back in its place between two messages of one
	// comparison, and the row has to differ at the peer.
	{name: "row-moves-behind-the-comparison", patches: []patch{{"damage.go",
		"if p.compare != nil {\n\t\t\tp.compare.incomplete, p.stale",
		"if p.compare != nil && c.now < 0 {\n\t\t\tp.compare.incomplete, p.stale"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: the damaged place of a row in the tree has to be put right by an edit of
	// that row, between two messages of one comparison.
	{name: "checksum-stays-in-the-wrong-leaf", without: []patch{{"compare.go",
		"return c.reloadFor(tx, theirs.Leaf, sum) }",
		"return nil }"}}, patches: []patch{{"fingerprint.go",
		"\tu.touchOld(ch) // first, because it repairs the index\n",
		""}}},
	{name: "damaged-lost-record-stays", patches: []patch{{"damage.go",
		"if c.mended, whole, err = c.mendLost(c.mended, rows); err != nil || !whole {",
		"if whole = true; err != nil {"}}},
	{name: "wrong-site-stays", replay: "testdata/a-program-writes-while-the-site-is-damaged.json", patches: []patch{{"copy.go",
		"if st.Site == c.site && !c.unknownSite {",
		"if st.Site == c.site && !c.unknownSite || c.now >= 0 {"}, {"push.go",
		"if st.Site != c.site {",
		"if c.now < 0 {"}}},
	{name: "row-without-a-version-stays", patches: []patch{{"damage.go",
		"found = true; return false",
		"found = false; return false"}}},
	{name: "purge-early", patches: []patch{{"lost.go",
		`return c.today() - keepLost }`,
		`return c.today() - 3 }`}}},
	{name: "lost-records-never-expire", patches: []patch{{"lost.go",
		`if !ok || first >= c.keepFrom() {`,
		`if !ok || first >= 0 {`}}},
	{name: "expired-record-comes-back", patches: []patch{
		{"lost.go", `if r.Day < m.c.keepFrom() {`, `if r.Day < 0 {`},
		{"answer.go", `Days: c.lost.list(c.keepFrom())}`, `Days: c.lost.list(0)}`},
		{"compare.go", `from := max(c.keepFrom(), m.LostFrom)`, `from := int64(0)`}}},
	{name: "record-moves-behind-the-comparison", patches: []patch{{"lost.go",
		"\t\tif ok {\n\t\t\tm.c.compareDay(r.Day)",
		"\t\tif ok && r.Day < 0 {\n\t\t\tm.c.compareDay(r.Day)"}}},
	{name: "lower-counter-believed", patches: []patch{{"copy.go",
		"if err == nil && st.Seq < c.counter {",
		"if err == nil && st.Seq < c.counter && c.now < 0 {"}}},
	{name: "lower-counter-believed-at-the-end-of-an-event", patches: []patch{{"copy.go",
		"read := func(tx Tx) (err error) { st, err = c.state(tx)",
		"read := func(tx Tx) (err error) { st, err = tx.State()"}}},
	// The search does not reach this one in 20,000 histories, so only the saved history
	// proves it: the clock has to go back while a peer owes an answer that got lost, and no
	// other event may end that link.
	{name: "timeout-waits-for-the-old-clock", replay: "testdata/a-clock-is-set-back.json", patches: []patch{{"copy.go",
		`if now < c.now {`,
		`if now < 0 {`}}},

	// The checksum of a row that leaves. The first ones hide the property unsealed, so
	// the damage itself has to show.
	{name: "row-leaves-before-its-seal", patches: []patch{unsealedIsNoFailure, {"leaving.go",
		"if len(rows) == 0 {",
		"if len(rows) == 0 || c.now >= 0 {"}}},
	{name: "list-is-not-on-the-disk", patches: []patch{unsealedIsNoFailure, {"simulate/world.go",
		"n.unsealed, n.listLost = *out.Unsealed, false",
		"n.unsealed, n.listLost = nil, false"}}},
	{name: "list-is-not-read", patches: []patch{unsealedIsNoFailure, {"leaving.go",
		"case !own:",
		"case !own || c.now >= 0:"}}},
	{name: "list-is-for-the-present-site-only", patches: []patch{unsealedIsNoFailure, {"leaving.go",
		"own, err := tx.Own(l.Site)",
		"own, err := l.Site == c.site, error(nil)"}}},
	{name: "lost-list-is-not-told", patches: []patch{{"leaving.go",
		"count[ch.Key.Table]++",
		"count[ch.Key.Table] += 0"}}},
	{name: "late-message-brings-the-old-site-back", replay: "testdata/a-late-answer-with-an-old-site.json", patches: []patch{{"foreign.go",
		"p.siteOf == m.Session && m.Number < p.heard {",
		"p.siteOf == m.Session && m.Site == p.site {"}}},
	{name: "loss-during-a-comparison-is-not-told", patches: []patch{{"compare.go",
		"cmp.rooted && cmp.losses != m.Losses",
		"cmp.rooted && c.now < 0"}}},
	{name: "eviction-waits-for-a-quiet-time", patches: []patch{{"foreign.go",
		"if c.dueAt != 0 && c.now >= c.dueAt {",
		"if c.dueAt != 0 && c.now < 0 {"}}},
	{name: "row-in-an-answer-leaves-before-its-seal", patches: []patch{{"answer.go",
		"	answer.Rows = push.Rows\n",
		"	answer.Rows, c.leaving = push.Rows, nil\n"}}},
	{name: "listed-row-gets-another-checksum", patches: []patch{unsealedIsNoFailure, {"leaving.go",
		"sum, _ := c.listed(ch)",
		"sum := ch.Row.Sum()"}}},
	{name: "listed-row-leaves-again-unchecked", patches: []patch{{"push.go",
		"row.Sealed, row.Sum = true, sum",
		"_, row.Sealed, row.Sum = sum, true, sumOf(encoded)"}}},
	{name: "list-goes-before-the-seals", patches: []patch{{"leaving.go",
		"if !c.kept || len(c.unsealed) > 0 {",
		"if !c.kept {"}, {"leaving.go",
		"if st.SealedThrough < min(c.lastListed, st.Seq) {",
		"if c.now < 0 {"}}},
	{name: "end-of-whole-is-not-told", patches: []patch{{"copy.go",
		"u.then(func() { c.out.NotWhole = true; c.losses++ })",
		"u.then(func() { c.losses++ })"}}},
}

var unsealedIsNoFailure = patch{"simulate/settle.go",
	`w.violate("unsealed",`,
	`w.log("      unsealed: "+`}
