package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The first connection to a file reads the log up to the first damaged frame, and says
// nothing about the commits after it. The next commits then go over them. So Open looks
// for them before its first connection. It keeps a copy of such a log beside the
// database, cuts the log where SQLite ends, and takes the rows from the copy. When Open
// ends before that, the next one goes on, because the copy is still there. Settled removes it.

// laterName is the start of the name of such a copy.
const laterName = FileName + "-later-"

// ErrLogNotKept means that the log has commits after a damaged place, and that Open
// could not copy it. Open changed nothing, because its first commit would go over them.
var ErrLogNotKept = errors.New("the log has commits after a damaged place, and it cannot be copied")

// Regained is what Open found after a damaged place of the log.
type Regained struct {
	// Rows is how many edits with a checksum are back, deletions included.
	Rows int
	// Doubtful is how many edits without a checksum are back as doubtful, or are in
	// liken_lost because the table has another version. They come back only when a number
	// proves that synced edits are missing: the one that the agent recorded, or the one that
	// another node confirmed. Without a checksum, nothing else shows that a commit was
	// finished, and a part of a transaction must not appear.
	Doubtful int
	// LeftOut is at least how many more edits were there. It counts each row once.
	LeftOut int
	// NotShown is how many of LeftOut look like what a process left that was killed during a
	// commit. The programs went on without them. Damage of more than one word in the first
	// frame of a single commit looks the same. So when no number says that synced edits are
	// missing, they can also be edits that are lost, and that no other node has.
	NotShown int
	// Lost is how many records liken_lost has more than before.
	Lost int
	// PowerCut is whether nothing speaks for damage: the machine started again and the gaps
	// in the log look like those of a power cut, or see NotShown. Then no edit of LeftOut is
	// known to be synced, and the file is as SQLite alone would leave it. There is one
	// exception. A disk that gives zeros, or an older block, in the place of a synced one
	// looks the same. The numbers find that when they are high enough, which is not sure for
	// the last edits before the cut. Otherwise something damaged the
	// log, or can have damaged it.
	PowerCut bool
	// Kept has the path of each copy of a damaged log that has some of LeftOut. That can
	// be the only place where they are, so Settled does not remove it. When nobody moves it
	// away, the next Open reads and reports it again.
	Kept []string
	// Unfinished is whether the time ended first, or the disk did not give everything.
	// The copy of the log stays, and the next Open reads it again.
	Unfinished bool
	// Problems has each error of a read.
	Problems []string
	// Alerts are those of the merge.
	Alerts []replica.Alert
}

// Regained returns nil when Open found nothing that the copy did not have.
func (s *Store) Regained() *Regained { return s.regained }

func laterLogs(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(dir, laterName+"[0-9]*"))
}

// firstOpen is what the first Open knew about a copy of the log: how many edits the file had,
// how many were synced, or 0, and whether the machine had started again since the last Open.
// The rows that come back raise the counter of the file. So the next Open would no longer
// see that synced edits are missing, and take damage for a power cut. This is in the name of
// the copy before Open changes the file. It is not known when an Open ended before that, and
// then nothing speaks against damage.
//
// Every edit up to sealed had a checksum. Only the agent gives one, so these edits are older
// than anything that a program wrote after the damage.
type firstOpen struct {
	known                   bool
	found, sealed, recorded int64
	restarted               bool
	// back is whether an Open merged rows of the log, or had something to say about it. own is
	// whether edits of this copy with a checksum are among them. See markBack.
	back, own bool
}

func firstOpenOf(path string) (first firstOpen) {
	n, _ := fmt.Sscanf(strings.TrimPrefix(filepath.Base(path), laterName), "%d-%d-%d-%d-%t", new(int64), &first.found, &first.sealed, &first.recorded, &first.restarted)
	first.known = n == 5
	first.own = strings.HasSuffix(path, ownBack)
	first.back = first.own || strings.HasSuffix(path, isBack)
	return first
}

// lacks is whether the file had fewer edits than somebody synced. The agent syncs an edit
// before it sends it, so the number that another node confirmed counts too.
func (f firstOpen) lacks(confirmed int64) bool {
	return f.known && f.found < max(f.recorded, confirmed)
}

const notKnown = "-unknown"

func nameLater(dir string, logs []string, first firstOpen) error {
	renamed := false
	for i, path := range logs {
		if strings.Contains(filepath.Base(path)[len(laterName):], "-") {
			continue
		}
		if logs[i] = path + notKnown; first.known {
			logs[i] = fmt.Sprintf("%s-%d-%d-%d-%t", path, first.found, first.sealed, first.recorded, first.restarted)
		}
		if err := os.Rename(path, logs[i]); err != nil {
			return err
		}
		renamed = true
	}
	if !renamed {
		return nil
	}
	return syncDirectory(dir)
}

// These are the ends of the name of a log that Settled did not remove yet.
const (
	isBack  = "-back"
	ownBack = "-own"
)

// markBack notes in the name of a log that something of it is back, before the merge has it on
// the disk. It is in the copy then, so the next Open could not say any more that it was
// missing.
func markBack(path string, own bool) (string, error) {
	first := firstOpenOf(path)
	if first.own || first.back && !own {
		return path, nil
	}
	name := strings.TrimSuffix(path, isBack)
	if own {
		name += ownBack
	} else {
		name += isBack
	}
	if err := os.Rename(path, name); err != nil {
		return path, err
	}
	return name, syncDirectory(filepath.Dir(name))
}

// Settled says that the caller has saved what Regained and FoundCounter say. Until then, each
// Open says it again, with the same PowerCut and Kept. Rows and Doubtful can be lower then,
// because the rows are already back. Settled removes the logs that Kept does not name. After
// an Unfinished one it removes nothing, because the next Open has to read the rest.
func (s *Store) Settled() error {
	if s.regained == nil || s.regained.Unfinished {
		return nil
	}
	return removeLater(filepath.Dir(s.files.path()), s.regained.Kept...)
}

func removeLater(dir string, except ...string) error {
	logs, err := laterLogs(dir)
	if err != nil || len(logs) == len(except) {
		return err
	}
	for _, log := range logs {
		if !slices.Contains(except, log) {
			err = errors.Join(err, os.Remove(log))
		}
	}
	return errors.Join(err, syncDirectory(dir))
}

func syncDirectory(name string) error {
	dir, err := os.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// later copies the log when SQLite would lose commits of it, and returns the copies.
func (d *dirFiles) later(ctx context.Context) ([]string, error) {
	logs, err := laterLogs(d.dir)
	if err != nil {
		return nil, err
	}
	same, err := d.keepLater(ctx, logs)
	if err != nil {
		return nil, err
	}
	// When an earlier Open ended before it knew the numbers, programs can have raised the
	// counter since then.
	logs = slices.DeleteFunc(logs, func(path string) bool { return path == same })
	if err := nameLater(d.dir, logs, firstOpen{}); err != nil {
		return nil, err
	}
	return laterLogs(d.dir)
}

// keepLater returns the copy that an earlier Open made of the present log, if there is one.
// Nobody wrote since then.
func (d *dirFiles) keepLater(ctx context.Context, copies []string) (same string, err error) {
	path := d.path() + "-wal"
	if info, err := regular(path); errors.Is(err, os.ErrNotExist) || err == nil && info.Size() == 0 {
		return "", nil
	} else if err != nil {
		return "", err
	}
	memory, err := openRegular(d.path()+"-shm", os.O_RDWR|os.O_CREATE)
	if err != nil {
		return "", err
	}
	defer memory.Close()
	known, err := framesKnown(ctx, memory)
	if err != nil {
		return "", err
	}
	log, err := readLogFile(path, pageSizeIn(d.dir), known, &unread{})
	if err != nil || log.hidden == 0 || log.stoppedByDisk {
		// When the disk does not give the frame where SQLite ends, SQLite has an error.
		return "", err
	}
	for _, name := range copies {
		if equal, err := sameContents(path, name); err != nil {
			return "", err
		} else if equal {
			same = name
		}
	}
	if same == "" {
		if err := d.copyLater(ctx, path); err != nil {
			return "", fmt.Errorf("%w: %w", ErrLogNotKept, err)
		}
	}
	// Otherwise the frames would still be after the next commits, and look like later
	// ones at the next start.
	f, err := openRegular(path, os.O_RDWR)
	if err != nil {
		return "", err
	}
	return same, errors.Join(keptFile{f}.cut(log.end), f.Close())
}

// sameContents compares a log with a copy of it. A copy has the text of SetAside for each
// block that the disk does not give.
func sameContents(log, copied string) (same bool, err error) {
	a, err := openRegular(log, os.O_RDONLY)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := openRegular(copied, os.O_RDONLY)
	if err != nil {
		return false, err
	}
	defer b.Close()
	info, err := a.Stat()
	if err != nil {
		return false, err
	}
	other, err := b.Stat()
	if err != nil || info.Size() != other.Size() {
		return false, err
	}
	x, y := make([]byte, 64*blockSize), make([]byte, 64*blockSize)
	for at := int64(0); at < info.Size(); at += int64(len(x)) {
		n, _ := blocksOf{keptFile{a}, info.Size(), &unread{}}.ReadAt(x, at)
		m, _ := blocksOf{keptFile{b}, info.Size(), &unread{}}.ReadAt(y, at)
		if !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
	}
	return true, nil
}

func (f keptFile) cut(size int64) error {
	if _, failed := firstFault("write", f.Name(), size, 1); failed {
		return &os.PathError{Op: "truncate", Path: f.Name(), Err: unix.EIO}
	}
	return errors.Join(f.Truncate(size), f.Sync())
}

// everybody is the byte of the shared memory on which each connection has a shared
// lock. The first connection has the exclusive one for a moment, and starts the memory
// again.
const everybody = 128

// framesKnown takes a lock until memory closes. It returns -1 when nobody has the file
// open, and nobody can open it now. Otherwise the shared memory says how many frames
// everybody knows, damaged ones too, and nobody can write.
func framesKnown(ctx context.Context, memory *os.File) (int64, error) {
	first := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: everybody, Len: 1}
	err := unix.FcntlFlock(memory.Fd(), unix.F_OFD_SETLK, &first)
	if err == nil {
		return -1, nil
	}
	if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EACCES) {
		return 0, err
	}
	a := &Aside{memory: memory}
	if err := a.lock(ctx, writeLock); err != nil {
		return 0, err
	}
	header := make([]byte, 2*memoryHeader)
	if _, err := memory.ReadAt(header, 0); err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	if header[12] != 1 || !bytes.Equal(header[:memoryHeader], header[memoryHeader:]) {
		return -1, nil // They did not read yet, and reading the log needs the same lock.
	}
	return int64(binary.NativeEndian.Uint32(header[memoryLastAt:])), nil
}

// copyLater needs the new name on the disk before the log changes.
func (d *dirFiles) copyLater(ctx context.Context, log string) (err error) {
	partial := d.path() + "-copying"
	defer func() {
		if err != nil {
			if gone := os.Remove(partial); !errors.Is(gone, os.ErrNotExist) {
				err = errors.Join(err, gone)
			}
		}
	}()
	if _, err := copyFile(ctx, log, partial); err != nil {
		return err
	}
	if err := os.Rename(partial, fmt.Sprintf("%s%020d", d.path()[:len(d.path())-len(FileName)]+laterName, time.Now().UnixNano())); err != nil {
		return err
	}
	return syncDirectory(d.dir)
}

// regain merges the rows of the later commits into the copy. Before it, nothing of the
// store and no program made a checkpoint, so the database still has the pages that
// those commits did not write.
//
// recorded is a number of edits that were synced, or 0. When the file has fewer, no power
// cut explains that. See firstOpen.
func (s *Store) regain(ctx context.Context, logs []string, recorded int64) error {
	if len(logs) == 0 {
		return nil
	}
	dir := filepath.Dir(s.files.path())
	before, err := s.lostCount()
	if err != nil {
		return err
	}
	all := Regained{PowerCut: true}
	leftOut, back := map[string]bool{}, false
	for _, path := range logs {
		found, err := salvageLater(ctx, dir, path, s)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return fmt.Errorf("reading the commits after a damaged place of the log: %w", err)
		}
		after, err := s.lostCount()
		if err != nil {
			return err
		}
		// Perhaps only records came back, or an own edit with a checksum is still missing.
		if after > before || found.isBack && found.ownSealed {
			if found.path, err = markBack(found.path, found.ownSealed); err != nil {
				return err
			}
		}
		all.Lost, before = all.Lost+after-before, after
		// A power cut can damage the last commit, which nobody has synced. That alone is
		// nothing to report.
		if found.LeftOut > 0 && (found.lacksSynced || found.wholeCommits > 0 || !found.powerCut && (found.ownSealed || found.laterCommits > 1)) {
			leftOut[found.path] = true
		}
		all.Rows += found.gained
		back = back || found.isBack
		// The agent adds a checksum after it has seen the commit, so such an edit of this
		// copy was no part of one that was killed, also when only its version is there.
		if found.notShown = found.notShown && !found.ownSealed; found.notShown {
			found.powerCut = true
			all.NotShown += found.LeftOut
		}
		all.PowerCut = all.PowerCut && found.powerCut
		all.Doubtful += found.Doubtful
		all.LeftOut += found.LeftOut
		all.Unfinished = all.Unfinished || found.Stopped || found.partly
		all.Problems = append(all.Problems, found.Problems...)
		all.Alerts = append(all.Alerts, found.Alerts...)
	}
	if !all.PowerCut {
		all.Kept = slices.Sorted(maps.Keys(leftOut))
	}
	if back || all.Rows+all.Doubtful+all.Lost+all.NotShown+len(leftOut) > 0 {
		s.regained = &all
	}
	if err := s.Sync(); err != nil || all.Unfinished || s.regained != nil {
		return err // Settled removes the logs.
	}
	return removeLater(dir)
}

func (s *Store) lostCount() (n int, err error) {
	return n, s.view(func(t replica.Tx) error {
		return t.(*tx).conn.each(func(row *sqlite3.Stmt) error { n = row.ColumnInt(0); return nil }, `SELECT count(*) FROM liken_lost`)
	})
}

// salvageLater is a Salvage of nothing but the later commits of one log.
func salvageLater(ctx context.Context, dir, path string, into *Store) (Salvaged, error) {
	return runSalvage(ctx, dir, into, func(s *salvage) error {
		s.regains, s.failed.log = true, true
		s.first, s.found.path = firstOpenOf(path), path
		s.found.isBack, s.found.ownSealed = s.first.back, s.first.own
		log, err := readLogFile(path, pageSizeIn(dir), -1, &s.failed)
		if err != nil {
			return err
		}
		s.found.laterCommits, s.found.wholeCommits = log.hidden, log.hiddenWhole
		view, file, err := flatView(dir, log, nil, &s.failed)
		if err != nil {
			return err
		}
		defer file.Close()
		d, err := openDamaged(s.ctx, view)
		if err != nil {
			return err
		}
		if err = s.start(d); err != nil || s.schema == nil {
			return errors.Join(err, s.from.close())
		}
		s.found.lacksSynced = s.first.lacks(s.state.HeldThrough)
		if !s.found.lacksSynced {
			// After a power cut, the file is as SQLite alone would leave it: the last commits
			// are there as a whole or not at all. When it can be damage as well, the rows
			// stay in the kept log for a person.
			cut, unsure := false, false
			if s.first.restarted {
				if cut, unsure, err = isPowerCut(path, log.page, log.hiddenEnd); err != nil {
					return errors.Join(err, s.from.close())
				}
			}
			s.onlyCounts = cut || unsure
			s.onlySealed = true
			s.found.powerCut = cut
			// A process leaves one commit when it is killed.
			s.found.notShown = !cut && s.first.known && log.anotherLine && log.hidden == 1
		}
		if !s.onlyCounts {
			err = s.readLost()
		}
		err = errors.Join(err, s.readLoose(view, file, log), s.flush())
		return errors.Join(err, s.from.close())
	})
}

// dropKnown leaves out the rows that the copy has already, or that it replaced.
func (s *salvage) dropKnown() error {
	var rows []replica.Row
	batch := map[replica.Sum]bool{} // Two passes can find the same row.
	if err := s.into.View(func(tx replica.Tx) error {
		for _, row := range s.rows {
			here, found, err := tx.Row(row.Key)
			if err != nil {
				return err
			}
			sum := row.Sum()
			if batch[sum] {
				continue
			}
			if known, err := hasLost(tx, sum); err != nil {
				return err
			} else if found && known {
				continue // It lost against the row of the table.
			}
			if found && here.Version.Saw(row.Version.Stamp) {
				if !s.saw(here, row.Version.Stamp) {
					// The merge would take it for an edit that was replaced.
					s.leaveBehind(replica.Change{Row: row, Seq: row.Version.N})
				}
				continue
			}
			batch[sum] = true
			if found && replica.Compare(row, here.Row) > 0 && s.isTwice(here.Version.Stamp) && row.Version.Saw(here.Version.Stamp) && contentsSum(here) != contentsSum(replica.Change{Row: row}) {
				// The merge would take the row of the table for one that this edit replaced.
				s.lost = append(s.lost, replica.LostRecord{Row: here.Row, Day: time.Now().UnixMilli() / (24 * time.Hour).Milliseconds(), Reason: replica.LostSameStamp})
			}
			if rows = append(rows, row); row.Version.At > 0 {
				s.found.gained++ // The doubtful ones have their own number.
				if s.sites[row.Version.Site] {
					s.found.ownSealed = true
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.rows = rows
	return nil
}

// withoutReplaced is the store for the merge of the later commits. They have several edits
// of one row, one after the other. The merge takes each of them for the one of another node
// that did not see the last, and would record it as lost.
type withoutReplaced struct {
	*Store
	from *salvage
}

func (w withoutReplaced) Update(f func(replica.Tx) error) error {
	return w.Store.Update(func(tx replica.Tx) error { return f(withoutReplacedTx{tx, w.from}) })
}

type withoutReplacedTx struct {
	replica.Tx
	from *salvage
}

func (w withoutReplacedTx) AddLost(r replica.LostRecord) error {
	id := string(r.Row.Key.Append(nil))
	if r.Reason == replica.LostToLaterEdit && slices.ContainsFunc(w.from.rows, func(in replica.Row) bool {
		return in.Version.Saw(r.Row.Version.Stamp) && string(in.Key.Append(nil)) == id
	}) {
		return nil
	}
	return w.Tx.AddLost(r)
}
