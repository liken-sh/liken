package store

import (
	"bytes"
	"flag"
	"maps"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

var simulateSeeds = flag.Int("simulate.seeds", 3, "how many histories of the simulator run on SQLite")

var simulateFrom = flag.Uint64("simulate.from", 0, "the first seed of the histories that run on SQLite")

// TestTheSimulatorRunsOnSQLite runs whole histories of faults with a file
// of this package in every node. The simulator usually has its own store in
// memory, which is faster, and this shows that the two agree.
func TestTheSimulatorRunsOnSQLite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	var stats sync.Map
	t.Cleanup(func() {
		stats.Range(func(name, total any) bool {
			t.Logf("%s: %d", name, total.(*atomic.Int64).Load())
			return true
		})
	})
	for i := range *simulateSeeds {
		seed := *simulateFrom + uint64(i)
		t.Run("", func(t *testing.T) {
			t.Parallel()
			world := simulate.Run(simulate.Generate(seed, 150), func() (simulate.Disk, error) {
				d := &node{t: t}
				d.replace(map[string][]byte{})
				t.Cleanup(d.stop)
				return d, nil
			})
			for name, n := range world.Stats {
				total, _ := stats.LoadOrStore(name, new(atomic.Int64))
				total.(*atomic.Int64).Add(int64(n))
			}
			if world.Failure != "" {
				t.Errorf("seed %d: %s", seed, world.Failure)
			}
		})
	}
}

// node is a simulate.Disk: a copy on the disk in memory, and a program with
// a clock that the simulator sets.
type node struct {
	t       *testing.T
	disk    *disk
	store   *Store
	program *sqlite3.Conn
	now     int64
	schema  int // of a disk with no copy yet

	// synced is the disk at the last sync, and commits are the lengths of
	// its log after each commit since then.
	synced  map[string][]byte
	commits []int
}

// nodeFiles tells the node about a sync.
type nodeFiles struct {
	diskFiles
	node *node
}

func (f nodeFiles) sync() error {
	if !f.disk.lies {
		f.node.synced = f.disk.clone()
		f.disk.log, f.node.commits = nil, nil
	}
	return nil
}

func (d *disk) clone() map[string][]byte {
	files := maps.Clone(d.files)
	for name, data := range files {
		files[name] = bytes.Clone(data)
	}
	return files
}

func (n *node) stop() {
	if n.store != nil {
		n.program.Close()
		n.store.Close()
	}
	n.store = nil
	vfs.Unregister(n.disk.name)
}

// replace ends every process and gives the node a disk with these files.
func (n *node) replace(files map[string][]byte) {
	lies := false
	if n.disk != nil {
		lies = n.disk.lies
		n.stop()
	}
	n.disk = newDisk(n.t)
	n.disk.files, n.disk.lies = files, lies
	n.synced, n.commits = n.disk.clone(), nil
}

// start opens the copy when no process has it open. The simulator decides
// when a copy gets a new site, so the boot ID never changes here.
func (n *node) start() error {
	if n.store != nil {
		return nil
	}
	files := nodeFiles{diskFiles{n.disk}, n}
	schema := readSchema(n.t, simulate.Schemas[n.schema])
	if len(n.disk.files[diskDatabase]) > 0 {
		schema = nil
	}
	var err error
	if n.store, err = open(n.t.Context(), Options{Schema: schema, BootID: testBoot}, files); err != nil {
		return err
	}
	if n.program, err = openProgram(files.name()); err != nil {
		return err
	}
	// The triggers read the clock with julianday('now').
	return n.program.CreateFunction("julianday", 1, sqlite3.INNOCUOUS, func(ctx sqlite3.Context, _ ...sqlite3.Value) {
		ctx.ResultFloat(2440587.5 + float64(n.now)/86400000)
	})
}

func (n *node) committed() {
	if size := len(n.disk.log); size > 0 && (len(n.commits) == 0 || n.commits[len(n.commits)-1] < size) {
		n.commits = append(n.commits, size)
	}
}

// nodeStore tells the node about a commit of the agent.
type nodeStore struct {
	*Store
	node *node
}

func (s nodeStore) Update(f func(replica.Tx) error) error {
	defer s.node.committed()
	return s.Store.Update(f)
}

func (n *node) Open(site int64) (replica.Store, error) {
	empty := len(n.disk.files[diskDatabase]) == 0
	if err := n.start(); err != nil {
		return nil, err
	}
	s := nodeStore{n.store, n}
	if !empty {
		return s, nil
	}
	if err := s.Update(func(t replica.Tx) error {
		state, err := t.State()
		if err != nil {
			return err
		}
		state.Site = site
		if err := t.SetState(state); err != nil {
			return err
		}
		return do(t.(*tx).conn.c, `DELETE FROM liken_sites WHERE site <> ?`, site)
	}); err != nil {
		return nil, err
	}
	return s, s.Sync()
}

func (n *node) Edit(now int64, key replica.Key, dead bool, columns []replica.Column) (bool, error) {
	if err := n.start(); err != nil {
		return false, err
	}
	counter := func(tx replica.Tx) (int64, error) {
		state, err := tx.State()
		return state.Seq, err
	}
	var before, after int64
	known := false
	if err := n.store.View(func(tx replica.Tx) (err error) {
		known = tx.Knows(replica.Row{Key: key, Version: replica.Version{Columns: columns}})
		before, err = counter(tx)
		return err
	}); err != nil || !known {
		return false, err
	}
	n.now = now
	writeRow(n.t, n.program, n.store.tables[key.Table], key, dead, columns)
	n.committed()
	err := n.store.View(func(tx replica.Tx) (err error) {
		after, err = counter(tx)
		return err
	})
	return after != before, err
}

func (n *node) Migrate(schema int) error {
	if len(n.disk.files[diskDatabase]) == 0 {
		n.schema = max(n.schema, schema)
		return nil
	}
	if err := n.start(); err != nil {
		return err
	}
	defer n.committed()
	next := readSchema(n.t, simulate.Schemas[schema])
	if _, err := Compare(n.t.Context(), n.store.Schema(), next); err != nil {
		return nil // The copy has a later schema already.
	}
	return n.store.Apply(n.t.Context(), next)
}

func (n *node) Kill() error {
	n.replace(n.disk.clone())
	return nil
}

func (n *node) PowerCut(keep int) error {
	files := n.synced
	if keep = min(keep, len(n.commits)); keep > 0 {
		image := &disk{files: files, log: n.disk.log}
		files = image.replay(n.commits[keep-1])
	}
	n.replace(files)
	return nil
}

func (n *node) Image() (any, error) { return n.disk.clone(), nil }

func (n *node) Restore(image any) error {
	n.replace((&disk{files: image.(map[string][]byte)}).clone())
	return nil
}

func (n *node) Lie() { n.disk.lies = true }

// Flip writes with the triggers off, as a fault below SQLite would.
func (n *node) Flip(key replica.Key, what simulate.Flipped, bit int) (bool, error) {
	if err := n.start(); err != nil {
		return false, err
	}
	var row replica.Change
	if err := n.store.View(func(tx replica.Tx) (err error) {
		row, _, err = tx.Row(key)
		return err
	}); err != nil || !row.Sealed {
		return false, err
	}
	columns := row.Version.Columns
	if what == simulate.Contents && len(columns) == 0 {
		return false, nil
	}
	if _, err := n.program.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false); err != nil {
		return false, err
	}
	defer n.program.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, true)
	id := key.Values[0].Integer
	if what == simulate.Checksum {
		row.Sum[bit/8%len(row.Sum)] ^= 1 << (bit % 8)
		return true, do(n.program, `UPDATE `+quote("liken_sync_"+key.Table)+` SET liken_sum = ? WHERE id = ?`, row.Sum[:], id)
	}
	if what != simulate.Contents {
		return n.garble(row, what, bit, id)
	}
	c := columns[bit%len(columns)]
	return true, do(n.program, `UPDATE `+quote(key.Table)+` SET `+quote(c.Name)+` = ? WHERE id = ?`, c.Value.Integer^1<<(3+bit%40), id)
}

func (n *node) FlipLost(record, bit int) (bool, error) {
	if err := n.start(); err != nil {
		return false, err
	}
	var sums, rows [][]byte
	if err := each(n.program, func(r *sqlite3.Stmt) error {
		sums, rows = append(sums, bytes.Clone(r.ColumnRawBlob(0))), append(rows, bytes.Clone(r.ColumnRawBlob(1)))
		return nil
	}, `SELECT sum, row FROM liken_lost`); err != nil || len(rows) == 0 {
		return false, err
	}
	i := record % len(rows)
	rows[i][bit/8%len(rows[i])] ^= 1 << (bit % 8)
	return true, do(n.program, `UPDATE liken_lost SET row = ? WHERE sum = ?`, rows[i], sums[i])
}

func (n *node) FlipSite(bit int) error {
	if err := n.start(); err != nil {
		return err
	}
	return do(n.program, `UPDATE liken_state SET site = (site | ?1) - (site & ?1)`, int64(1)<<bit)
}

func (n *node) Stray(key replica.Key, columns []replica.Column) (bool, error) {
	if err := n.start(); err != nil {
		return false, err
	}
	found := false
	if err := n.store.View(func(tx replica.Tx) (err error) {
		_, found, err = tx.Row(key)
		return err
	}); err != nil || found {
		return false, err
	}
	if _, err := n.program.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false); err != nil {
		return false, err
	}
	defer n.program.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, true)
	return true, do(n.program, `INSERT OR REPLACE INTO `+quote(key.Table)+`(id, position) VALUES (?, ?)`, key.Values[0].Integer, columns[0].Value.Integer)
}

// garble damages the version of a row.
func (n *node) garble(row replica.Change, what simulate.Flipped, bit int, id int64) (bool, error) {
	table, shadow := quote(row.Key.Table), quote("liken_sync_"+row.Key.Table)
	if what == simulate.Tombstone {
		if row.Version.Dead {
			return true, do(n.program, `INSERT INTO `+table+`(id) VALUES (?)`, id)
		}
		return true, do(n.program, `DELETE FROM `+table+` WHERE id = ?`, id)
	}
	v := row.Version
	if !simulate.FlipVersion(&v, what, bit) {
		return false, nil
	}
	return true, do(n.program, `UPDATE `+shadow+` SET liken_at = ?, liken_site = ?, liken_n = ?, liken_lo = ?, liken_past = ? WHERE id = ?`,
		v.At, v.Site, v.N, v.From, pastText(v.Past), id)
}
