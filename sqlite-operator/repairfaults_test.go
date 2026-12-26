package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

var (
	everyRepair = flag.Bool("repair.every", false, "play each fault with each damaged file, and not only a part of them")
	repairPairs = flag.Int("repair.pairs", 0, "how many repairs have a second fault, for each damaged file")
	repairSeed  = flag.Uint64("repair.seed", 1, "where the choice of these pairs begins")
)

// A push plays one of 89 faults for each damaged file, because all of them take minutes
// with the race detector. That is a prime number, so a push plays each kind of fault. The
// files begin at different places, so together they play about one of 11.
const (
	pushEach = 89
	pushNext = 11
)

func playsNow(fault, damage int) bool {
	return *everyRepair || fault%pushEach == damage*pushNext%pushEach
}

// damages are the files that a repair begins with. Each belongs to a node that has
// edits that nobody else has.
var damages = []struct {
	name  string
	edits func(m *machine) // the last ones before the damage
	harm  func(m *machine)
	short bool // the disk has little room
	lacks bool // the file has fewer edits than the copy had, and the agent has the number
}{
	// Only the daily check sees this, so an agent that starts again has to know what
	// the check found.
	{"an index", nil, func(m *machine) { m.breakIndex("shared-050") }, false, false},
	{"a page of a table", nil, func(m *machine) { m.breakPage("shared-050") }, false, false},
	{"the header", nil, (*machine).breakHeader, false, false},
	{"the log and a page", (*machine).fillLog, func(m *machine) {
		m.breakLog("in-the-log-30")
		m.breakPage("shared-050")
	}, false, false},
	// Some edits do not come back, so the agent must not delete the file for its room.
	{"a page of a table, with a disk that is short", nil, func(m *machine) { m.breakPage("shared-050") }, true, false},
	// Every row in the file comes back, and only the number shows that others are gone.
	{"an index, without the log", nil, func(m *machine) {
		m.breakIndex("shared-050")
		m.fillLog()
		m.loseLog(os.Remove)
	}, false, true},
	{"an index, with an empty log", nil, func(m *machine) {
		m.breakIndex("shared-050")
		m.fillLog()
		m.loseLog(func(log string) error {
			return errors.Join(os.Truncate(log, 0), os.Remove(strings.TrimSuffix(log, "-wal")+"-shm"))
		})
	}, false, true},
	// It says which pages have the rows.
	{"the root page of a table", nil, func(m *machine) { m.breakRoot("plays") }, false, false},
	{"the header, beside an earlier damaged file", nil, func(m *machine) {
		m.leaveEarlierFile()
		m.breakHeader()
	}, false, false},
}

// loseLog has an agent that told somebody about the edits in the log before they went.
func (m *machine) loseLog(lose func(log string) error) {
	seq := int64(m.number("SELECT seq FROM liken_state"))
	m.program.kill()
	m.changeSaved(func(f *facts) { f.Reached = map[string]int64{presentFile: seq} })
	check(m.w.t, store.Recorded{Dir: m.path("run"), Name: databaseUID, BootID: m.boot}.Write(seq))
	check(m.w.t, lose(filepath.Join(m.copyDir(), store.FileName+"-wal")))
}

// leaveEarlierFile has a repair that ended before it read the damaged file. That one has
// an edit that no other file has.
func (m *machine) leaveEarlierFile() {
	t := m.w.t
	m.program.kill()
	present := m.copyDir() + ".present"
	check(t, os.Rename(m.copyDir(), present))
	check(t, os.CopyFS(m.copyDir(), os.DirFS(present)))
	p := m.open()
	_, err := p.trySet(earlierEdit, 1)
	check(t, err)
	p.kill()
	check(t, os.Rename(m.copyDir(), filepath.Join(state(m.path("state")).kept(), "1700000000."+databaseUID+"."+unreadFile)))
	check(t, os.Rename(present, m.copyDir()))
	m.program = m.open()
}

const earlierEdit = "of-an-earlier-repair"

// fillLog makes edits that are only in the log.
func (m *machine) fillLog() {
	for i := range 40 {
		m.set(fmt.Sprintf("in-the-log-%02d-%s", i, strings.Repeat("y", 200)), i)
	}
}

// breakIndex changes the end of one key in an index. The pages are still well formed,
// so a check that does not compare the index with its table finds nothing.
func (m *machine) breakIndex(id string) {
	name := filepath.Join(m.copyDir(), store.FileName)
	data, err := os.ReadFile(name)
	check(m.w.t, err)
	for page := range slices.Chunk(data, pageBytes) {
		if page[0] == 0x0a || pageBytes < store.DefaultPageSize && page[0] == 0x02 {
			// Pages can have old keys too, in the part that is not in use.
			copy(page, bytes.ReplaceAll(page, []byte(id+"-x"), []byte(id+"-y")))
		}
	}
	check(m.w.t, os.WriteFile(name, data, 0o600))
	check(m.w.t, checkFile(m.w.t.Context(), m.copyDir(), "PRAGMA quick_check"))
	if checkFile(m.w.t.Context(), m.copyDir(), "PRAGMA integrity_check") == nil {
		m.w.t.Fatal("the index is not damaged")
	}
}

// breakPage damages the page of the table with a row. No other page of the file is
// a leaf of a table with that text.
func (m *machine) breakPage(id string) {
	m.breakBlock(store.FileName, 0, pageBytes, func(page []byte) bool { return page[0] == 0x0d && bytes.Contains(page, []byte(id)) })
}

// breakRoot damages the first page of a table. A table with many rows has its leaves below it.
func (m *machine) breakRoot(table string) {
	at, root := 0, pageBytes*(m.number("SELECT rootpage FROM sqlite_schema WHERE name = ?", table)-1)
	m.breakBlock(store.FileName, 0, pageBytes, func([]byte) bool { at += pageBytes; return at-pageBytes == root })
}

// breakLog damages the first frame of the log with a row.
func (m *machine) breakLog(id string) {
	m.breakBlock(store.FileName+"-wal", 32, 24+pageBytes, func(frame []byte) bool { return bytes.Contains(frame, []byte(id)) })
}

func (m *machine) breakBlock(file string, first, size int, is func([]byte) bool) {
	name := filepath.Join(m.copyDir(), file)
	data, err := os.ReadFile(name)
	check(m.w.t, err)
	for at := first; at+size <= len(data); at += size {
		if is(data[at : at+size]) {
			copy(data[at:], bytes.Repeat([]byte{0xff}, 60))
			check(m.w.t, os.WriteFile(name, data, 0o600))
			return
		}
	}
	m.w.t.Fatalf("%s has no such block", file)
}

// brokenCopy is the directory of a node, and the rows that it had before the damage.
type brokenCopy struct {
	dir   string
	rows  []string
	older []byte // a healthy database that lacks edits that the copy had
	seq   int64  // the number of the last edit
}

// noChecksum is an edit that came after the agent ended.
const noChecksum = "unsealed"

// brokenCopies makes one for each damage.
func brokenCopies(t *testing.T) (images []brokenCopy) {
	w := newWorld(t, "a-keeper", "b", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	b := w.nodes["b"]
	long := strings.Repeat("x", 100)
	for i := range 100 {
		b.set(fmt.Sprintf("shared-%03d-%s", i, long), i)
	}
	b.notify().durable(b.set("shared", 1))
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	sealed := func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 }
	eventually(t, "the first rows have their checksums", sealed)
	check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	older, err := os.ReadFile(filepath.Join(b.copyDir(), store.FileName))
	check(t, err)
	w.net.split([]string{"b"}, []string{"a-keeper", "c-keeper"}, true)
	for i := range 20 {
		b.set(fmt.Sprintf("only-here-%02d-%s", i, long), i)
	}
	eventually(t, "the rows have their checksums", sealed)
	b.stop()
	b.set(noChecksum, 5)
	check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	// The next check is due, and it is the one of the table with the damage.
	b.changeSaved(func(f *facts) {
		f.upkeep = f.upkeep.clone()
		f.CheckAt = time.Now()
		check(t, readAlone(t.Context(), b.copyDir(), func(c *sqlite3.Conn) error {
			return texts(c, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name <> 'plays'`, func(name string) bool { f.Checked[name] = time.Now(); return true })
		}))
	})
	os.Remove(b.path("run/mounts.sock")) // CopyFS takes no sockets.
	os.Remove(filepath.Join(b.copyDir(), notifySocket))
	healthy := shortDir(t)
	check(t, os.CopyFS(healthy, os.DirFS(b.dir)))
	for _, damage := range damages {
		b.program.kill()
		image := shortDir(t)
		check(t, os.CopyFS(image, os.DirFS(healthy)))
		b.dir = image
		b.program = b.open()
		if damage.edits != nil {
			damage.edits(b)
		}
		rows, older, seq := b.ids(), older, int64(b.number("SELECT seq FROM liken_state"))
		if damage.lacks {
			// The merge would find the old site in a damaged file with later edits. This
			// one has the same, so only the number says that more were there.
			older, err = os.ReadFile(filepath.Join(b.copyDir(), store.FileName))
			check(t, err)
		}
		damage.harm(b)
		images = append(images, brokenCopy{image, rows, older, seq})
	}
	b.program.kill()
	return images
}

// repairWorld is one node, which nobody can reach.
func repairWorld(t *testing.T, image string, short bool, faults ...diskFault) (*machine, *badDisk) {
	w := newWorld(t, "b")
	// Only one check comes, because the next one a day later must not be what finds
	// the damage again. The scrub would find it at another time in each run.
	w.pace.ScrubEach, w.pace.KeepDamaged, w.pace.Reread = time.Hour, 150*time.Millisecond, 5*time.Millisecond
	b := w.nodes["b"]
	dir := shortDir(t)
	for _, part := range []string{"state", "run"} {
		check(t, os.CopyFS(filepath.Join(dir, part), os.DirFS(filepath.Join(image, part))))
	}
	check(t, os.CopyFS(filepath.Join(dir, "tls"), os.DirFS(b.path("tls"))))
	b.dir = dir
	if short {
		// Too little for a file that nobody needs, and enough for the next commits.
		b.reserve, b.free = noSpace, func(string) (int64, error) { return noSpace + 1, nil }
	}
	b.mayEnd = true
	b.disk = newBadDisk(t, dir, faults...)
	b.disk.image = image
	return b, b.disk
}

// ids are the rows that a program finds, and also those of a copy that is not open.
func (m *machine) ids() (list []string) {
	readAlone(context.Background(), m.copyDir(), func(c *sqlite3.Conn) error {
		return texts(c, `SELECT id FROM plays`, func(id string) bool { list = append(list, id); return true })
	})
	return list
}

func (m *machine) copyIs(open bool) bool {
	a := m.agent.Load()
	if a == nil || m.ended.Load() {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.databases[mustUID(databaseUID)]
	return d != nil && d.board.read().open == open
}

// keptFiles reads the directory itself, because each read of the agent's own functions
// counts as a use of the disk, and can take the fault that was meant for the agent.
func (m *machine) keptFiles(names ...string) (dirs []string) {
	entries, err := os.ReadDir(state(m.path("state")).kept())
	if err != nil {
		return []string{err.Error()}
	}
	for _, e := range entries {
		if _, why, _ := strings.Cut(e.Name(), "."+databaseUID+"."); slices.Contains(names, why) {
			dirs = append(dirs, e.Name())
		}
	}
	return dirs
}

// repaired is when nothing of the repair is left to do.
func (m *machine) repaired() bool {
	if !m.copyIs(true) || m.saved().Finding != (finding{}) || len(m.keptFiles(unreadFile)) > 0 {
		return false
	}
	// An agent can end between the new name of a file and the Event.
	return m.w.api.posted("CopyDamaged")+len(m.keptFiles(incompleteFile, salvagedFile)) > 0
}

// startsAgain does what the kubelet and the machine do after an end.
func (m *machine) startsAgain(t *testing.T) {
	m.stop()
	if m.disk.starts(t) {
		m.boot += "+"
		check(t, os.RemoveAll(m.path("run")))
	}
	m.start()
}

// playsTheFaults returns when each fault happened, or when the repair ended without
// one of them. A long error lasts until the agent had to decide something.
//
// The repair is over before the agent has saved everything about it, and the end of
// the agent uses the disk too. So the fault stays for both. What is left are uses whose
// number differs from run to run, such as how often the agent saves its notes.
func (m *machine) playsTheFaults(t *testing.T) (reached bool) {
	defer func() {
		if why := m.disk.provesNothing(); why != "" {
			t.Errorf("this case proves nothing: %s", why)
		}
	}()
	var since time.Time
	ended := false
	m.start()
	eventually(t, "the faults happened, or the repair ended", func() bool {
		hits, left, dead := m.disk.state()
		if hits == 0 {
			since = time.Now()
		}
		switch {
		case left == 0:
			reached = true
			return true
		case dead:
			m.startsAgain(t)
		case hits >= 3 && time.Since(since) > 3*m.w.pace.KeepDamaged, hits > 0 && m.repaired():
			m.disk.heals()
		case hits == 0 && m.repaired():
			rests, ofDisk := m.disk.restsBefore()
			if !rests {
				return false
			}
			if ended || !ofDisk {
				return m.disk.disarms()
			}
			ended = true
			m.stop()
			if _, _, dead := m.disk.state(); !dead {
				m.start()
			}
		case m.ended.Load():
			m.stop()
			m.start()
		}
		return false
	})
	return reached
}

// lostEdits are those of want that did not come back, although a repair without a
// fault finds them.
func (m *machine) lostEdits(want []string) (lost []string) {
	have := m.ids()
	for _, id := range want {
		if slices.Contains(have, id) || m.neverGiven(id) && (m.ofATable() || !m.keptFilesHave(id)) {
			continue
		}
		if id == noChecksum && (m.disk.tornFirst || m.lacksABlock()) && m.keptFilesHave(id) {
			continue // No kept file has a whole log, and nobody can prove such a row then.
		}
		lost = append(lost, id[:min(len(id), 12)])
	}
	return lost
}

// goneEdits are those that no person can find any more.
func (m *machine) goneEdits(written []string) (gone []string) {
	have := m.ids()
	for _, id := range written {
		if !slices.Contains(have, id) && !m.keptFilesHave(id) && !m.saysLost(id) && !m.neverGiven(id) {
			gone = append(gone, id[:min(len(id), 20)])
		}
	}
	return gone
}

func (m *machine) saysLost(id string) (says bool) {
	check(m.w.t, readAlone(context.Background(), m.copyDir(), func(c *sqlite3.Conn) error {
		return texts(c, `SELECT CAST(key AS TEXT) FROM liken_lost`, func(key string) bool { says = says || strings.Contains(key, id); return !says })
	}))
	return says
}

// neverGiven is whether the row was in the one block that the disk did not give for
// the whole time.
func (m *machine) neverGiven(id string) bool {
	return m.lacksABlock() && slices.ContainsFunc(m.disk.lost, func(l lostBlock) bool {
		if !l.ofTheCopy() {
			return false
		}
		data, err := os.ReadFile(filepath.Join(m.disk.image, "state/copies", databaseUID, filepath.Base(l.use.file)))
		check(m.w.t, err)
		return l.from() < int64(len(data)) && bytes.Contains(data[l.from():min(l.from()+diskBlock, int64(len(data)))], []byte(id))
	})
}

// keptFilesHave looks for the row in the files that the condition names. An index has
// only the key, so its pages do not count.
func (m *machine) keptFilesHave(id string) bool {
	for _, name := range m.keptFiles(unreadFile, incompleteFile) {
		dir := m.path(filepath.Join("state/kept", name))
		if tablesHave(dir, store.FileName, 0, 0, id) || tablesHave(dir, store.FileName+"-wal", 32, 24, id) {
			return true
		}
		// The store cuts a damaged log only after it made a copy of it.
		logs, err := filepath.Glob(filepath.Join(dir, laterLog+"*"))
		check(m.w.t, err)
		for _, log := range logs {
			if tablesHave(dir, filepath.Base(log), 32, 24, id) {
				return true
			}
		}
	}
	return false
}

// tablesHave reads the pages of a database, or those of its log, which have a header.
func tablesHave(dir, file string, first, header int, id string) bool {
	data, _ := os.ReadFile(filepath.Join(dir, file))
	for at := first + header; at < len(data); at += header + pageBytes {
		page := data[at:min(at+pageBytes, len(data))]
		if page[0] != 0x0a && page[0] != 0x02 && bytes.Contains(page, []byte(id)) {
			return true
		}
	}
	return false
}

// lacksABlock is whether a kept file says that the disk did not give all of it.
func (m *machine) lacksABlock() bool {
	return slices.ContainsFunc(m.keptFiles(unreadFile, incompleteFile), func(name string) bool {
		return slices.ContainsFunc([]string{"", "-wal"}, func(suffix string) bool {
			data, _ := os.ReadFile(m.path(filepath.Join("state/kept", name, store.FileName+suffix)))
			return bytes.Contains(data, []byte("the disk did not give this block"))
		})
	})
}

// ofATable is whether the lost block was a leaf of a table, and not one of an index.
func (m *machine) ofATable() bool {
	return slices.ContainsFunc(m.disk.lost, func(l lostBlock) bool {
		data, err := os.ReadFile(filepath.Join(m.disk.image, "state/copies", databaseUID, filepath.Base(l.use.file)))
		check(m.w.t, err)
		if strings.HasSuffix(l.use.file, "-wal") {
			return false
		}
		block := data[min(l.from(), int64(len(data))):min(l.from()+diskBlock, int64(len(data)))]
		return slices.ContainsFunc(slices.Collect(slices.Chunk(block, pageBytes)), func(page []byte) bool { return page[0] == 0x0d })
	})
}

// keepsTheEdits is what has to hold after every run. The rows of want come back
// without a fault, and written has every row from before the damage.
func (m *machine) keepsTheEdits(t *testing.T, want, written []string, lacks bool) {
	t.Helper()
	said, end, turns := "", time.Now().Add(within), 0
	defer func() {
		if t.Failed() {
			t.Logf("SafeToRemove says %q, and the agent ended: %t", said, m.ended.Load())
		}
	}()
	for !m.repaired() || len(m.lostEdits(want)) > 0 {
		if time.Now().After(end) {
			t.Fatalf("lost %q. repaired %t, open %t, finding %+v, kept %q", m.lostEdits(want), m.repaired(), m.copyIs(true), m.saved().Finding, m.keptFiles(unreadFile, incompleteFile, salvagedFile))
		}
		if m.ended.Load() {
			m.stop()
			m.start()
		}
		if f := m.saved(); turns < 3 && !m.repaired() && m.copyIs(true) && f.Finding == (finding{}) && f.CheckAt.After(time.Now().Add(time.Minute)) {
			// The disk gave no check the whole file, so nobody knows of the damage before
			// the next one, in an hour or in a day.
			turns++
			m.stop()
			m.changeSaved(func(f *facts) {
				f.CheckAt = time.Now()
				for table := range f.Checked {
					f.Checked[table] = time.Now()
				}
				f.Checked["plays"] = time.Now().Add(-24 * time.Hour)
			})
			m.start()
		}
		time.Sleep(2 * time.Millisecond)
	}
	// SQLite confirmed them, so a person can find each.
	if m.committed.Load() {
		written = append(slices.Clone(written), writtenMeanwhile)
	}
	if gone := m.goneEdits(written); len(gone) > 0 {
		t.Errorf("not in the copy, not in a file that the condition names, and not in liken_lost: %q", gone)
		for _, name := range m.keptFiles(unreadFile, incompleteFile, salvagedFile) {
			t.Logf("the log of %s has %s", name, framesOf(m.path(filepath.Join("state/kept", name, store.FileName+"-wal"))))
		}
	}
	// A copy with a broken index opens, and programs miss rows.
	if err := checkFile(t.Context(), m.copyDir(), "PRAGMA integrity_check"); err != nil {
		t.Errorf("the agent ended the repair of a file that is still damaged: %v", err)
	}
	// An edit that no program made would go to every node.
	if n := m.w.api.posted("WrittenWithoutTriggers"); n > 0 {
		t.Errorf("the agent took %d rows for new ones, because an index did not have their versions", n)
	}
	// Nobody can bring back those edits, but a person has to hear of them.
	if lacks && len(m.keptFiles(incompleteFile)) == 0 {
		t.Error("the damaged file lacks edits that the copy had, and nothing says so")
	}
	if n := m.w.api.posted("WentBack"); n > 0 && !lacks {
		t.Errorf("the agent said %d times that the file is an older one, and it is not", n)
	}
	if len(m.disk.lost) == 0 && m.lacksABlock() {
		t.Error("the agent gave up a block after a short error")
	}
	eventually(t, "the condition names the files that somebody can need", func() bool {
		for _, c := range m.api.copies(t)[m.name].Status.Conditions {
			if c.Type == sqlite.SafeToRemove {
				said = c.Reason + " " + c.Message
			}
		}
		return !slices.ContainsFunc(m.keptFiles(unreadFile, incompleteFile), func(name string) bool { return !strings.Contains(said, name) })
	})
}

// framesOf describes a log: which frames belong to its present header, by their salts,
// and which of them end a commit.
func framesOf(name string) (text string) {
	data, err := os.ReadFile(name)
	if err != nil || len(data) < 32 {
		return fmt.Sprint(len(data), " bytes, ", err)
	}
	for at := 32; at+24+pageBytes <= len(data); at += 24 + pageBytes {
		frame := data[at:]
		switch {
		case !bytes.Equal(frame[8:16], data[16:24]):
			text += "o" // of an older log
		case bytes.Equal(frame[4:8], make([]byte, 4)):
			text += "-"
		default:
			text += "c"
		}
	}
	return text
}

// besideAnother gives the node a neighbor with an empty copy, whose program writes at
// each step of the repair. The function that it returns checks that both have
// everything in the end.
func (m *machine) besideAnother(t *testing.T) (agree func()) {
	a := m.w.add("a-keeper")
	a.start().use()
	var mu sync.Mutex
	var written []string
	m.beside = func(step string) {
		m.others.Go(func() {
			mu.Lock()
			defer mu.Unlock()
			id := fmt.Sprintf("beside-%s-%d", step, len(written))
			if _, err := a.trySet(id, len(written)); err == nil {
				written = append(written, id)
			}
		})
	}
	return func() {
		t.Helper()
		m.others.Wait()
		mu.Lock()
		defer mu.Unlock()
		equal(t, len(written) > 0, true)
		eventually(t, "both nodes have the same rows", func() bool {
			return slices.Equal(a.rows(), m.rows()) && !slices.ContainsFunc(written, func(id string) bool { return !slices.Contains(m.ids(), id) })
		})
	}
}

func (m *machine) rows() (list []string) {
	readAlone(context.Background(), m.copyDir(), func(c *sqlite3.Conn) error {
		return texts(c, `SELECT id || ' ' || position FROM plays ORDER BY id`, func(row string) bool { list = append(list, row); return true })
	})
	return list
}

// countPlaces fails the test of one start when most of its faults had no place. Such a run
// would pass and prove nothing. A few of them always have none.
func countPlaces(t *testing.T) (reached func(bool)) {
	var all, some atomic.Int32
	t.Cleanup(func() {
		if n := all.Load(); n >= 20 && 2*some.Load() < n {
			t.Errorf("only %d of %d faults had their place", some.Load(), n)
		}
	})
	return func(yes bool) {
		all.Add(1)
		if yes {
			some.Add(1)
		}
	}
}

// TestARepairAtEachFault lets a repair fail or end at every place where it uses the
// disk, and some repairs at a second place too. The places come from a repair
// without a fault, so a new step is in the test at once.
func TestARepairAtEachFault(t *testing.T) {
	images := brokenCopies(t)
	t.Logf("the pairs have the seed %d", *repairSeed)
	for i, damage := range damages {
		t.Run(damage.name, func(t *testing.T) {
			m, disk := repairWorld(t, images[i].dir, damage.short)
			m.playsTheFaults(t)
			m.keepsTheEdits(t, nil, images[i].rows, damage.lacks)
			want := m.ids()
			m.stop()
			t.Logf("rows %d of %d, kept %q", len(want), len(images[i].rows), m.keptFiles(unreadFile, incompleteFile, salvagedFile))
			equal(t, len(want) > 20, true)
			alone := disk.pairs(rand.New(rand.NewPCG(*repairSeed, uint64(i))), *repairPairs)
			var beside [][]diskFault
			for n, f := range disk.everyFault() {
				if playsNow(n, i) {
					alone, beside = append(alone, []diskFault{f}), append(beside, []diskFault{f})
				}
			}
			places := countPlaces(t)
			for n, faults := range slices.Concat(alone, beside) {
				name := fmt.Sprint(faults)
				if n >= len(alone) {
					name += " beside another node"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					m, _ := repairWorld(t, images[i].dir, damage.short, faults...)
					agree := func() {}
					if n >= len(alone) {
						agree = m.besideAnother(t)
					}
					reached := m.playsTheFaults(t)
					m.keepsTheEdits(t, want, images[i].rows, damage.lacks)
					agree()
					places(reached)
					if !reached {
						t.Skip("this repair used the disk less often than the recorded one, so the fault had no place")
					}
				})
			}
		})
	}
}
