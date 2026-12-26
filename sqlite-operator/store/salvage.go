package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const (
	// salvageLimit bounds a file whose pages point at each other in circles.
	salvageLimit = 10 * time.Minute
	// maxSalvageKeys bounds the memory, at about 40 bytes for each key.
	maxSalvageKeys = 2 << 20
	// farFuture is the time after which a time is more likely to be damage
	// than the clock of the machine. Such a version would win every merge.
	farFuture = 24 * time.Hour
	// Each merge ends with a sync, so a batch is large.
	salvageRows  = 8192
	salvageBytes = 8 << 20
	// maxReported bounds Problems and Alerts.
	maxReported = 100
	// salvagePeer is the name under which the merge sees the file.
	salvagePeer = "the damaged file"
)

// Salvaged says what Salvage found.
type Salvaged struct {
	// Rows is how many rows were whole, deleted ones included, and Seen is
	// how many different keys any part of the file had. A key that is only
	// on a damaged page is in neither. Both stop at 2,097,152 keys, but the
	// rows after that are taken too.
	Rows, Seen int
	// Unknown is how many of Rows the copy left out, because it does not
	// have their table or a column.
	Unknown int
	// Lost is how many lost records were whole. LostUnreadable is how many were
	// not, or were a marker already. The new copy has a marker for each.
	Lost, LostUnreadable int
	// Sites is how many sites of the old copy were found.
	Sites int
	// GuessedSchema is whether the file's own schema could not be read. The
	// tables were then looked for where a new copy has them. An unsealed row
	// is taken only when a sealed one showed that the table is the right
	// one. When this release did not make every table at once, the tables
	// can be on other pages, and few rows or none come back.
	GuessedSchema bool
	// Contents names what the file had, as replica.Copy.Contents does. It can be
	// compared with an earlier one only when ContentsKnown is true.
	Contents replica.Contents
	// ContentsKnown is whether nothing speaks against Contents: two places have
	// its site, two counts have its Seq, no edit has a later number, and every
	// row and every lost record that the file knows of is whole.
	ContentsKnown bool
	// Doubtful is how many rows came back as doubtful because the log breaks off
	// early, and no checksum shows that their contents and their version are of one
	// edit. When a version of the same row was whole, that one is in the table, and
	// liken_lost has the doubtful contents.
	Doubtful int
	// LeftOut is how many more edits without a checksum did not come back: of a
	// broken log, the deletions and what is after the first 32 MiB, and in every file
	// the edits on the leaves below a damaged page. What only the lost part of the log
	// had is not counted, because nobody knows of it. With GuessedSchema, LeftOut can
	// be too low. It stops at 2,097,152.
	LeftOut int
	// Unreadable is what SetAside could not copy.
	Unreadable Unreadable
	// Stopped is whether the time ended first.
	Stopped bool
	// Problems has each error of a read of the file. It is empty only when
	// Salvage could read everything in the tables of the copy.
	Problems []string
	// Alerts are those of the merge.
	Alerts []replica.Alert

	// gained is how many whole rows the copy did not have, and partly is whether a read
	// failed. Only Open asks.
	gained int
	partly bool
	// laterCommits is how many commits end after the damaged place, and wholeCommits is
	// how many of those lack no frame.
	laterCommits, wholeCommits int
	// notShown is whether they look like what a killed process left.
	notShown bool
	// powerCut is whether nothing speaks for damage. lacksSynced is whether a number says
	// that synced edits are missing. ownSealed is whether an edit of this copy that SQLite
	// did not show has a checksum.
	powerCut, lacksSynced, ownSealed bool
	// path is the log, whose name changes when rows of it come back. isBack is whether some
	// came back at an earlier Open.
	path   string
	isBack bool
}

// Salvage reads what is still whole in a damaged database, and merges it
// into a healthy copy by the rules of replica. It never writes to dir.
//
// A sealed row is whole when its checksum matches. An unsealed row has no
// checksum, so it is whole when the table and the shadow table agree about
// it, and its version is one that a trigger of this copy writes. A bit that
// flipped inside a value of an unsealed row is not found.
//
// When a page above the leaves of a table is damaged, the sealed rows of the leaves
// below it come back too.
//
// When the log breaks off early, only sealed rows are whole. Salvage then reads the
// database two more times: with the whole frames after the damaged ones, and without
// the log. The greatest version of a row wins. The other rows come back as doubtful,
// so every real edit replaces them.
//
// The order for a file that Open refused is:
//
//  1. SetAside, which copies the damaged files to another directory. A
//     rename would leave a program that has them open writing to the old
//     file.
//  2. Refill the directory in place from a new, empty copy.
//  3. Open the directory.
//  4. Salvage from the directory of step 1.
//  5. replica.Open and the peers. Salvage writes below the logic, so no
//     replica.Copy may be open on the store before it returns.
//
// Keep the directory of step 1 until Salvage returns no error, Stopped is
// false, and Doubtful and LeftOut are 0. With ErrPartlyRead, found says what is back
// already. Salvage can run again, and finds the same rows. Step 2 also adds to that
// directory what programs committed since step 1.
//
// Every row of the old copy counts as unsent again, because its sites are
// this copy's own. So the peers get an edit that none of them had.
func Salvage(ctx context.Context, dir string, into *Store) (found Salvaged, err error) {
	return salvageInto(ctx, dir, into)
}

// salvageInto only counts when into is nil.
func salvageInto(ctx context.Context, dir string, into *Store) (Salvaged, error) {
	return runSalvage(ctx, dir, into, func(s *salvage) error { return s.readAll(dir) })
}

func runSalvage(ctx context.Context, dir string, into *Store, read func(*salvage) error) (found Salvaged, err error) {
	ctx, cancel := context.WithTimeout(ctx, salvageLimit)
	defer cancel()
	s := &salvage{ctx: ctx, into: into, known: map[[16]byte]keyState{}, records: map[replica.Sum]bool{}, markers: salvagedMarkers{}, unproven: map[string][]replica.Change{}, sites: map[int64]bool{}, proven: map[string]bool{}, unsureVersions: map[replica.Stamp]replica.Key{}, behind: map[behindID]behind{}}
	defer func() {
		if err == nil && into != nil {
			err = errors.Join(s.markers.write(into), s.takeUnproven())
		} else if err == nil {
			s.countUnproven()
		}
		if failed := s.failed.error(); failed != nil {
			s.problem("reading the file", failed)
			if s.found.partly = true; !s.regains {
				err = errors.Join(err, failed)
			}
		}
		found = s.found
		found.LostUnreadable = len(s.markers)
		found.Seen = len(s.known)
		found.Sites = len(s.sites)
		s.nameContents(&found)
		found.Stopped = ctx.Err() != nil
		if err != nil {
			err = fmt.Errorf("salvaging the database in %s: %w", dir, err)
		}
	}()
	return found, read(s)
}

// readAll makes each pass over the files.
func (s *salvage) readAll(dir string) error {
	s.found.Unreadable = findUnreadable(dir, &s.failed, s.into == nil)
	for file, size := range map[string]int64{"database": s.found.Unreadable.Database, "log": s.found.Unreadable.Log} {
		if size > 0 {
			s.problem("reading the "+file, fmt.Errorf("the disk did not give %d bytes of it", size))
		}
	}
	log, err := readLog(dir, &s.failed)
	if err != nil {
		return err
	}
	// An Open that ended early has left them.
	copies, err := laterLogs(dir)
	if err != nil {
		return err
	}
	if log.unread || len(copies) > 0 {
		s.failed.log = true
		s.problem("reading the log", errBrokenLog)
	}
	if err := s.readFiles(dir, true); err != nil || s.ctx.Err() != nil {
		return err
	}
	if s.failed.log {
		// The part of the log that SQLite reads can hide newer rows, which a
		// checkpoint moved into the database, or which are after the damage.
		s.nextPass()
		if err := s.readFiles(dir, false); err != nil || s.ctx.Err() != nil {
			return err
		}
		s.nextPass()
		s.first = firstOpen{known: true, found: s.shown.Seq, sealed: s.shown.SealedThrough}
		if err := s.readLaterLog(dir, log); err != nil || s.ctx.Err() != nil {
			return err
		}
	}
	for _, path := range copies {
		s.nextPass()
		if err := s.readCopy(dir, path); err != nil || s.ctx.Err() != nil {
			return err
		}
	}
	if s.failed.log {
		return nil // readLaterLog has read them.
	}
	return s.looseLeaves(dir, log)
}

// readCopy reads the database with a log that Open kept.
func (s *salvage) readCopy(dir, path string) error {
	log, err := readLogFile(path, pageSizeIn(dir), -1, &s.failed)
	if err != nil {
		return err
	}
	s.failed.log = true
	s.first = firstOpenOf(path)
	return s.readLaterLog(dir, log)
}

func (s *salvage) nextPass() {
	for id := range s.known {
		s.known[id] &^= inThisPass
	}
}

// readLater reads the database with the whole frames after the damaged ones. The
// other passes find a schema when this one does not.
func (s *salvage) readLater(dir string, log brokenLog) error {
	if len(log.later) == 0 || maps.Equal(log.later, log.pages) {
		return nil
	}
	view, file, err := flatView(dir, log, nil, &s.failed)
	if err != nil {
		return err
	}
	defer file.Close()
	d, err := openDamaged(s.ctx, view)
	if err != nil {
		return err
	}
	_, err = s.read(d)
	return errors.Join(err, d.close())
}

// readFiles reads the database, with its log or without.
func (s *salvage) readFiles(dir string, withLog bool) error {
	page := pageSizeIn(dir)
	d, err := openDamaged(s.ctx, readOnlyVFS{dir: dir, page: page, withLog: withLog, failed: &s.failed})
	if err != nil {
		return err
	}
	complete, err := s.read(d)
	if err := errors.Join(err, d.close()); err != nil || complete || s.ctx.Err() != nil {
		return err
	}
	if s.into == nil {
		s.found.GuessedSchema = true // Nothing that comes of a guess proves the contents.
		return nil
	}
	// Without its schema, SQLite does not know where a table begins.
	pages, err := newSchemaPages(s.ctx, s.schema, page)
	if err != nil {
		return err
	}
	if d, err = openDamaged(s.ctx, readOnlyVFS{dir: dir, page: page, withLog: withLog, pages: pages, failed: &s.failed}); err != nil {
		return err
	}
	s.found.GuessedSchema = true
	_, err = s.read(d)
	return errors.Join(err, d.close())
}

// keyState is what the passes found of a key.
type keyState uint8

const (
	cameBack keyState = 1 << iota
	inThisPass
)

// salvage is one run. Its maps stay when the file is read a second time.
type salvage struct {
	ctx    context.Context
	into   *Store
	from   *damaged
	schema *Schema
	merge  *replica.Copy
	found  Salvaged

	state      replica.State
	stateKnown bool
	sites      map[int64]bool
	// siteListed is whether liken_sites has the site of the state, too.
	siteListed bool
	// highest is the greatest number of an edit that any row has, whole or not.
	highest int64
	// lostWhole is whether every record in liken_lost was read, and was whole.
	lostWhole bool
	// rowSum is the sum of Rows.
	rowSum replica.Sum
	// known has a checksum of each key that was seen, and whether its row
	// was taken.
	known map[[16]byte]keyState
	// records are the lost records that were taken.
	records map[replica.Sum]bool
	failed  unread
	// proven has the tables with a sealed row that matched its checksum,
	// which contains the name of the table.
	proven map[string]bool

	// loose is during the pass over the pages that no tree reaches.
	loose bool
	// ofTable is whether the contents of the row that this pass reads are surely of its
	// table, although a page of the row or of its version is loose.
	ofTable bool
	// ofVersions is the same for the version. unsureVersions are those of any table whose
	// row is not there.
	ofVersions     bool
	unsureVersions map[replica.Stamp]replica.Key
	// shown is the state up to the first damaged frame, of the first pass. first is for a copy
	// of the log that Open kept.
	shown replica.State
	first firstOpen
	// onlySealed is during a read of commits that no number proves. onlyCounts is when not
	// even a row with a checksum comes back.
	onlySealed, onlyCounts bool
	behind                 map[behindID]behind
	// regains is whether Open looks for what the copy does not have.
	regains bool

	rows         []replica.Row
	lost         []replica.LostRecord
	bytes        int
	unproven     map[string][]replica.Change
	unprovenSize int
	doubtfulSite int64
	// markers has the losses that no whole record describes.
	markers salvagedMarkers
}

// start reads the state, and makes the logic for the merge. Without a schema it does not.
func (s *salvage) start(d *damaged) (err error) {
	s.from = d
	if err := s.readState(); err != nil {
		return err
	}
	if s.doubtfulSite == 0 {
		s.doubtfulSite = s.siteForDoubtful()
	}
	if s.schema == nil {
		return nil
	}
	if err := s.addSites(); err != nil {
		return err
	}
	if s.merge == nil && s.into != nil {
		// The edits of the old sites are this copy's own only when the logic
		// starts after addSites.
		var into replica.Store = s.into
		if s.regains {
			into = withoutReplaced{s.into, s}
		}
		if s.merge, err = replica.Open(into, uint64(NewSite()), replica.Config{NewSite: NewSite}); err != nil {
			return err
		}
		if _, err := s.merge.SetPeers(time.Now().UnixMilli(), []replica.Peer{{Name: salvagePeer}}); err != nil {
			return err
		}
	}
	return nil
}

// read takes everything that it can. It reports whether SQLite knew every
// table. An error is one of the healthy copy, never of the damaged one.
func (s *salvage) read(d *damaged) (complete bool, err error) {
	if err := s.start(d); err != nil || s.schema == nil {
		return false, err
	}
	if s.shown.Seq == 0 && s.stateKnown {
		s.shown = s.state
	}
	complete = true
	var tables []*salvageTable
	for _, t := range prepareTables(s.schema) {
		st := newSalvageTable(t)
		problem, err := d.attempt(s.ctx, func() (error, error) { _, err := d.reads.prepare(st.others[0].read); return err, nil })
		if err != nil {
			return false, err
		}
		if problem != nil {
			s.problem("reading table "+quote(t.Name), problem)
			complete = false
			continue
		}
		tables = append(tables, st)
	}
	// The newest edits come first. Those are the ones that no peer has.
	for _, t := range tables {
		if err := s.scan(t, t.bySeq); err != nil {
			return false, err
		}
	}
	if err := s.readLost(); err != nil {
		return false, err
	}
	for _, t := range tables {
		for _, way := range t.others {
			if err := s.scan(t, way); err != nil {
				return false, err
			}
		}
		if s.failed.log { // An index can be of another commit than its table.
			if err := s.halves(t, nil, nil, func(int64, int64) {}); err != nil {
				return false, err
			}
		}
	}
	return complete, s.flush()
}

func (s *salvage) problem(what string, err error) {
	if err == nil || len(s.found.Problems) == maxReported {
		return
	}
	// Each row on a damaged page has the same one.
	if text := fmt.Sprintf("%s: %v", what, err); !slices.Contains(s.found.Problems, text) {
		s.found.Problems = append(s.found.Problems, text)
	}
}

// nameContents needs one pass over the present file. A broken log can have a later
// counter in the part that is lost, and a guessed schema shows nothing.
func (s *salvage) nameContents(found *Salvaged) {
	found.Contents = replica.Contents{Site: s.state.Site, Seq: s.state.Seq, Rows: s.rowSum, Lost: replica.SumOf(maps.Keys(s.records))}
	found.ContentsKnown = s.stateKnown && s.siteListed && s.highest <= s.state.Seq && s.lostWhole &&
		found.Rows == found.Seen && found.Seen < maxSalvageKeys &&
		!s.failed.log && s.failed.why == nil && !found.GuessedSchema && s.ctx.Err() == nil
}

// readState finds the schema, the counters, and the sites.
func (s *salvage) readState() error {
	var schema *Schema
	problem, err := s.from.attempt(s.ctx, func() (problem, _ error) {
		schema, problem = storedSchema(s.ctx, s.from.conn)
		return problem, nil
	})
	if err != nil {
		return err
	}
	s.problem("reading liken_copy", problem)
	if schema != nil {
		s.schema = schema
	}
	if s.schema == nil && s.into != nil {
		s.schema = s.into.Schema()
	}
	var state replica.State
	problem, err = s.from.attempt(s.ctx, func() (problem, _ error) {
		state, problem = (&tx{conn: s.from.conn}).State()
		return problem, nil
	})
	if err != nil {
		return err
	}
	s.problem("reading liken_state", problem)
	if problem == nil {
		s.state, s.stateKnown = state, true
		s.sites[state.Site] = true
	}
	for _, order := range []string{"ASC", "DESC"} {
		problem, err := s.from.attempt(s.ctx, func() (problem, _ error) {
			return each(s.from.c, func(row *sqlite3.Stmt) error {
				s.sites[row.ColumnInt64(0)] = true
				s.siteListed = s.siteListed || s.stateKnown && row.ColumnInt64(0) == s.state.Site
				return nil
			}, `SELECT site FROM liken_sites ORDER BY site `+order), nil
		})
		if err != nil {
			return err
		}
		s.problem("reading liken_sites", problem)
		if problem == nil {
			break
		}
	}
	return nil
}

// addSites makes Own answer for the sites of the old copy.
func (s *salvage) addSites() error {
	if s.into == nil {
		return nil
	}
	return s.into.Update(func(t replica.Tx) error {
		for _, site := range slices.AppendSeq([]int64{s.doubtfulSite}, maps.Keys(s.sites)) {
			if site <= 0 {
				continue
			}
			if err := t.(*tx).conn.exec(`INSERT OR IGNORE INTO liken_sites VALUES (?)`, site); err != nil {
				return err
			}
		}
		return nil
	})
}

// scan takes the rows of a table along one of its indexes. When it finds a
// damaged page, it comes from the other end too.
func (s *salvage) scan(t *salvageTable, way salvageWay) error {
	orders := []string{"ASC", "DESC"}
	if way.newestFirst {
		orders = []string{"DESC", "ASC"}
	}
	for _, order := range orders {
		problem, err := s.scanFrom(t, way, order)
		if problem == nil || err != nil {
			return err
		}
		if !s.loose { // Most of those pages are not of this table.
			s.problem("reading table "+quote(t.Name)+" "+way.name, problem)
		}
	}
	return nil
}

// scanFrom reads an index from one end. SQLite ends a scan at a damaged
// page. In an index of numbers, the scan starts again after a gap, which
// doubles until it is past the page. Before the first number, it starts again
// at half of the last start, because a table can have its numbers anywhere.
// The scan from the other end finds what a gap jumped over. All the passes
// together find no more entries than the file has.
func (s *salvage) scanFrom(t *salvageTable, way salvageWay, order string) (problem, err error) {
	at, sign := int64(math.MinInt64), int64(1)
	if order == "DESC" {
		at, sign = math.MaxInt64, -1
	}
	outer := begin(s.from.c)
	defer func() {
		if s.from.conn != nil {
			problem = end(s.from.c, outer, problem)
		}
	}()
	found, gap := false, int64(1)
	for s.ctx.Err() == nil {
		from := at
		damage, err := s.from.attempt(s.ctx, func() (error, error) { return s.pass(t, way, order, &at) })
		if err != nil {
			return problem, err
		}
		problem = cmp.Or(problem, damage)
		if damage == nil || !way.numbered {
			break
		}
		if at != from {
			found, gap = true, 1
		}
		if !found && at/sign < 0 {
			at /= 2
			continue
		}
		next := at + sign*gap
		if gap > math.MaxInt64/2 || (next > at) != (sign > 0) {
			break
		}
		at, gap = next, gap*2
	}
	return problem, nil
}

// pass reads the index until damage ends it, and moves at to the last number.
func (s *salvage) pass(t *salvageTable, way salvageWay, order string, at *int64) (problem, err error) {
	stmt, problem := s.from.prepare(way.list(order))
	if problem != nil {
		return problem, nil
	}
	if way.numbered {
		if err := stmt.BindInt64(1, *at); err != nil {
			return nil, err
		}
	}
	for stmt.Step() {
		// A damaged number must not send the scan back, or it never ends.
		n := stmt.ColumnInt64(0)
		if way.newestFirst && !s.loose {
			s.highest = max(s.highest, n)
		}
		if n > *at == (order == "ASC") && n != *at {
			*at = n
		}
		visit := way.visit
		if visit == nil {
			visit = func(at *sqlite3.Stmt) error { return s.take(t, way, at) }
		}
		if err := visit(stmt); err != nil {
			return nil, errors.Join(err, stmt.Reset())
		}
	}
	return cmp.Or(stmt.Err(), stmt.Reset()), nil
}

// take reads the row that a scan is at, and keeps it when it is whole.
func (s *salvage) take(t *salvageTable, way salvageWay, at *sqlite3.Stmt) error {
	key := replica.Key{Table: t.Name, Values: make([]replica.Value, len(t.Key))}
	values := []replica.Value{{Type: replica.Integer, Integer: at.ColumnInt64(1)}}
	if way.hasKey {
		for i := range t.Key {
			key.Values[i] = canonicalKeyValue(columnValue(at, 2+i))
		}
		if s.isTaken(key) {
			return nil
		}
		if !way.byRowID {
			values = key.Values
		}
	}
	var change replica.Change
	whole := false
	// The scan goes on after a damaged page here.
	problem := (&tx{conn: s.from.reads}).eachValues(func(row *sqlite3.Stmt) error {
		change = t.change(row)
		if !s.loose {
			s.highest = max(s.highest, change.Seq)
		}
		whole = !s.isTaken(change.Key) && s.wholeOrUnproven(t, change, row)
		return nil
	}, way.read, values)
	if !s.loose {
		s.problem("reading a row of table "+quote(t.Name), problem)
	}
	if !whole {
		return nil
	}
	return s.keep(change)
}

// keep takes a whole row.
func (s *salvage) keep(change replica.Change) error {
	if s.onlyCounts {
		s.leaveBehind(change)
		return nil
	}
	if id := keyID(change.Key); len(s.known) < maxSalvageKeys || s.isSeen(id) {
		if s.known[id]&cameBack == 0 {
			s.found.Rows++
			s.rowSum = replica.SumOf(slices.Values([]replica.Sum{s.rowSum, change.Row.Sum()}))
		}
		s.known[id] |= cameBack | inThisPass
	}
	return s.add(change.Row, rowSize(change))
}

func keyID(key replica.Key) [16]byte {
	hash := sha256.Sum256(key.Append(nil))
	return [16]byte(hash[:16])
}

func (s *salvage) isSeen(id [16]byte) bool { _, seen := s.known[id]; return seen }

// isTaken also notes that the file has the key.
func (s *salvage) isTaken(key replica.Key) bool {
	id := keyID(key)
	if !s.isSeen(id) && len(s.known) < maxSalvageKeys {
		s.known[id] = 0
	}
	return s.known[id]&inThisPass != 0
}

// whole decides whether a row and its version are as somebody wrote them.
func (s *salvage) whole(t *salvageTable, c replica.Change, row *sqlite3.Stmt) bool {
	// Without a part of the log, the tables can have pages of several commits.
	// Only a checksum shows then that a version and its contents are of one.
	return s.fits(t, c, row) && (c.Sealed || !s.failed.log && !s.loose)
}

// fits is whether nothing contradicts a row and its version.
func (s *salvage) fits(t *salvageTable, c replica.Change, row *sqlite3.Stmt) bool {
	if !c.Version.Possible() {
		return false // An older release could seal a damaged version.
	}
	if c.Sealed {
		if c.Sum != c.Row.Sum() {
			return false
		}
		s.proven[t.Name] = true
		return true
	}
	// Only a trigger leaves a row unsealed, so its version is an edit of
	// this copy at the counter of the row.
	v, last := c.Version, row.ColumnCount()
	dead, past := row.ColumnBool(last-2), row.ColumnText(last-1)
	switch {
	case s.found.GuessedSchema && !s.proven[t.Name]:
		return false // Nothing shows that this is the table.
	case v.Dead != dead, pastText(v.Past) != past:
		return false
	case v.N != c.Seq:
		return false
	case v.At <= 0 || v.At > time.Now().Add(farFuture).UnixMilli():
		return false
	case s.stateKnown && (!s.sites[v.Site] || c.Seq <= s.state.SealedThrough || c.Seq > s.state.Seq):
		return false
	}
	return !v.Dead || s.loose || s.hasWitness(t, c)
}

// hasWitness asks another page whether it also has the key of a deleted
// row. No table row shows that the key is right. A damaged key would be a
// deletion that nobody made.
func (s *salvage) hasWitness(t *salvageTable, c replica.Change) (has bool) {
	values := append([]replica.Value{
		{Type: replica.Integer, Integer: c.Seq},
		{Type: replica.Integer, Integer: int64(c.Key.Leaf())},
	}, c.Key.Values...)
	for _, sql := range t.witnesses {
		problem := (&tx{conn: s.from.reads}).eachValues(func(*sqlite3.Stmt) error { has = true; return nil }, sql, values)
		s.problem("looking for the key of a deleted row of table "+quote(t.Name), problem)
	}
	return has
}

func (s *salvage) readLost() error {
	for _, order := range []string{"ASC", "DESC"} {
		problem, err := s.from.attempt(s.ctx, func() (error, error) { return s.readLostFrom(order) })
		if err != nil {
			return err
		}
		s.problem("reading liken_lost", problem)
		if problem == nil {
			if len(s.markers) > 0 {
				return nil
			}
			// An old page in the place of a later one hides records without an error.
			problem, err = s.from.attempt(s.ctx, func() (error, error) {
				return each(s.from.c, func(row *sqlite3.Stmt) error {
					s.lostWhole = row.ColumnInt(0) == len(s.records)
					return nil
				}, `SELECT count(*) FROM liken_lost INDEXED BY liken_lost_day`), nil
			})
			s.problem("counting the records in liken_lost", problem)
			return err
		}
	}
	return nil
}

func (s *salvage) readLostFrom(order string) (problem, err error) {
	outer := begin(s.from.c)
	defer func() { problem = end(s.from.c, outer, problem) }()
	stmt, problem := s.from.prepare(lostRecords + ` ORDER BY sum ` + order)
	if problem != nil {
		return problem, nil
	}
	today := time.Now().UnixMilli() / (24 * 60 * 60 * 1000)
	for stmt.Step() {
		sum := sumColumn(stmt, 0)
		record, whole := lostRecord(stmt)
		if !whole {
			// The tables of the agent come first in every file, also after a
			// VACUUM. So this one is in its place even when the schema is a guess.
			s.markers.add(stmt, today)
			continue
		}
		if s.records[sum] {
			continue
		}
		s.records[sum] = true
		s.found.Lost++
		s.lost = append(s.lost, record)
		if err := s.add(replica.Row{}, len(stmt.ColumnRawBlob(1))); err != nil {
			return nil, errors.Join(err, stmt.Reset())
		}
	}
	return stmt.Reset(), nil // It repeats the error of the last step.
}

// add collects a row, and merges the batch when it is large enough.
func (s *salvage) add(row replica.Row, size int) error {
	if row.Key.Table != "" {
		s.rows = append(s.rows, row)
	}
	s.bytes += size
	if len(s.rows)+len(s.lost) < salvageRows && s.bytes < salvageBytes {
		return nil
	}
	return s.flush()
}

// flush gives the batch to the logic as a push of a peer. The rules of a
// merge then stay in one place.
func (s *salvage) flush() error {
	if s.regains && len(s.rows) > 0 {
		if err := s.dropKnown(); err != nil {
			return err
		}
	}
	if s.regains && len(s.rows) > 0 {
		var err error
		if s.found.path, err = markBack(s.found.path, s.found.ownSealed); err != nil {
			return err
		}
		s.found.isBack = true
	}
	push := replica.Push{Chunk: 1, Rows: s.rows, Lost: s.lost}
	if s.into == nil {
		s.rows, s.lost, s.bytes = nil, nil, 0
	}
	if s.into == nil || len(push.Rows)+len(push.Lost) == 0 {
		return nil
	}
	out, err := s.merge.Receive(time.Now().UnixMilli(), salvagePeer, replica.Message{Body: push})
	if err != nil {
		return fmt.Errorf("merging what was read: %w", err)
	}
	for _, send := range out.Sends {
		if receipt, ok := send.Message.Body.(replica.Receipt); ok {
			for _, result := range receipt.Results {
				if result == replica.Refused {
					s.found.Unknown++
				}
			}
		}
	}
	room := maxReported - len(s.found.Alerts)
	s.found.Alerts = append(s.found.Alerts, out.Alerts[:min(room, len(out.Alerts))]...)
	if s.rows, s.lost, s.bytes = nil, nil, 0; s.regains {
		return nil // The pages of the database must stay as they are.
	}
	_, err = s.into.Checkpoint(0)
	return err
}
