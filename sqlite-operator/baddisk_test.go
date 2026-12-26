package main

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// diskUse is one kind of access to the disk in one step of a repair.
type diskUse struct{ step, op, file string }

func (u diskUse) String() string { return u.step + "/" + u.op + "/" + u.file }

type diskFault struct {
	kind string
	use  diskUse
	n    int // which of the uses
}

const (
	onError   = "an error"
	longError = "a long error"
	agentEnd  = "the end of the agent"
	powerCut  = "a power cut"
)

// lostBlock is where a long error was.
type lostBlock struct {
	use diskUse
	at  int64
}

const diskBlock = 4096

// from is where the block begins. A page of the log can begin anywhere in one.
func (l lostBlock) from() int64 {
	if strings.HasSuffix(l.use.file, store.FileName) {
		return l.at / diskBlock * diskBlock
	}
	return l.at
}

// sharesABlock is whether two small pages of a database go bad together.
func sharesABlock(name string, a, b int64) bool {
	return pageBytes < diskBlock && strings.HasSuffix(name, store.FileName) && a/diskBlock == b/diskBlock
}

// ofTheCopy is whether the disk did not give a block of the damaged file.
func (l lostBlock) ofTheCopy() bool {
	return l.use.op == "read" && strings.HasPrefix(l.use.file, "state/copies/")
}

// badDisk is the disk under one agent. It counts what the agent does, and fails or
// ends the agent at the places that a test chose.
//
// A case proves something only when its fault hit the agent. Two things make sure of
// that. When a fault hits, the stack of the call shows whether the test itself used the
// disk, and then the case fails. And when a fault did not hit, the case is skipped only
// if the disk counted fewer uses than the fault waits for. Otherwise it fails too.
type badDisk struct {
	root  string
	image string // what the disk had at first

	mu     sync.Mutex
	step   string
	counts map[diskUse]int
	order  []diskUse
	faults []diskFault // the first one is the next
	hits   int         // of the first one
	block  int64       // where a long error of reads is
	lost   []lostBlock // of the errors that were long
	dead   bool
	cuts   int    // of the power
	wrong  string // why this case proves nothing
	// aside is whether a repair has kept the damaged file, and tornFirst whether the
	// power was cut before that.
	aside, tornFirst bool
	// happens does what a fault says that is no error of the disk. See
	// repairmeanwhile_test.go. It returns a function that waits a moment for its end.
	happens func(kind string) (wait func())
	// What a power cut takes: the blocks that no sync followed, with what they had
	// before, and the names in kept/.
	unsynced map[string]map[int64][]byte
	// refuses is what every write gives from a step on, on a disk that takes nothing.
	refuses   error
	refusesAt string
	refusing  bool
	last      time.Time // when somebody used it last
	renamed   [][2]string
}

// diskHooks are the faults of the tests that run now. Each has its own directory.
var diskHooks sync.Map

type diskHook func(op, path, from string, at int64) error

// hookDisk gives fails each use of the files below root by the agent and the store.
func hookDisk(t *testing.T, root string, fails diskHook) {
	diskHooks.Store(root, fails)
	t.Cleanup(func() { diskHooks.Delete(root) })
}

// watchDisks is for TestMain.
func watchDisks() {
	use := func(op, path, from string, at int64) (failed error) {
		diskHooks.Range(func(root, hook any) bool {
			if strings.HasPrefix(path, root.(string)+"/") {
				failed = hook.(diskHook)(op, path, from, at)
				return false
			}
			return true
		})
		return failed
	}
	store.FailIO(func(op, path string, at int64) bool { return use(op, path, "", at) != nil })
	store.FailReadahead(func(path string, at int64) bool { return use("read ahead", path, "", at) != nil })
	file := func(op, path, from string) error { return use(op, path, from, 0) }
	failFile.Store(&file)
}

func newBadDisk(t *testing.T, root string, faults ...diskFault) *badDisk {
	b := &badDisk{root: root, step: "open", counts: map[diskUse]int{}, faults: faults, unsynced: map[string]map[int64][]byte{}}
	hookDisk(t, root, b.use)
	return b
}

func (b *badDisk) reaches(step string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.step = step
	if step == "aside" && !b.aside {
		b.aside, b.tornFirst = true, b.cuts > 0
	}
}

var numbers = regexp.MustCompile(`[0-9]{6,}|` + databaseUID)

func (b *badDisk) use(op, path, from string, at int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.last = time.Now()
	if b.dead {
		return unix.EIO
	}
	if b.refuses != nil && b.step == b.refusesAt {
		b.refusing = true
	}
	if b.refusing && strings.HasPrefix(path, b.root+"/state/") && (op == "write" || !strings.HasPrefix(op, "read") && b.refuses == unix.EROFS) {
		return b.refuses
	}
	name := strings.TrimPrefix(numbers.ReplaceAllString(strings.TrimPrefix(path, b.root), "*"), "/")
	if op == "read ahead" {
		return b.readsAhead(name, at)
	}
	u := diskUse{b.step, op, name}
	if b.counts[u]++; b.counts[u] == 1 {
		b.order = append(b.order, u)
	}
	if len(b.faults) > 0 {
		f := b.faults[0]
		here := f.use == u && b.counts[u] == f.n
		if f.kind == longError {
			// The step can be another one in the next try. A disk that cannot read has
			// one bad block, and one that cannot write or sync has more.
			here = here && b.hits == 0 || b.hits > 0 && f.use.op == op && f.use.file == name && (op != "read" || at == b.block || sharesABlock(name, at, b.block))
		}
		if here && calledByTheTest() {
			b.wrong = fmt.Sprintf("%s hit the test and not the agent", f)
		}
		if here && meanwhile[f.kind] != nil {
			b.faults = b.faults[1:]
			wait := b.happens(f.kind) // with the lock, so that the test waits for it
			b.mu.Unlock()
			wait()
			b.mu.Lock()
		} else if here {
			b.block = at
			b.hits++
			switch f.kind {
			case onError:
				b.next()
			case agentEnd, powerCut:
				b.dead = true
			}
			return unix.EIO
		}
	}
	b.remember(op, path, from, at)
	return nil
}

// readsAhead fails with the bad block, because the kernel reads 2 MiB at once.
func (b *badDisk) readsAhead(name string, at int64) error {
	if len(b.faults) == 0 || b.hits == 0 || b.faults[0].kind != longError || b.faults[0].use.op != "read" ||
		b.faults[0].use.file != name || b.block < at || b.block >= at+2<<20 {
		return nil
	}
	return unix.EIO
}

// next makes the counts start again for the next fault.
func (b *badDisk) next() {
	b.faults, b.hits, b.counts, b.step = b.faults[1:], 0, map[diskUse]int{}, "open"
}

func (b *badDisk) remember(op, path, from string, at int64) {
	switch op {
	case "write":
		if b.unsynced[path] == nil {
			b.unsynced[path] = map[int64][]byte{}
		}
		if _, known := b.unsynced[path][at]; !known {
			b.unsynced[path][at] = blockOf(path, at)
		}
	case "sync":
		delete(b.unsynced, path)
		b.renamed = slices.DeleteFunc(b.renamed, func(r [2]string) bool { return filepath.Dir(r[0]) == path || filepath.Dir(r[1]) == path })
	case "rename":
		if !strings.HasSuffix(from, ".new") {
			b.renamed = append(b.renamed, [2]string{from, path})
		}
		for name, blocks := range b.unsynced {
			if rest, inside := strings.CutPrefix(name, from+"/"); inside {
				b.unsynced[path+"/"+rest] = blocks
				delete(b.unsynced, name)
			}
		}
	}
}

// heals ends a long error.
func (b *badDisk) heals() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.faults) > 0 && b.faults[0].kind == longError {
		if b.hits > 0 {
			b.lost = append(b.lost, lostBlock{b.faults[0].use, b.block})
		}
		b.next()
	}
}

// restsBefore reports whether nothing used the disk for a moment, and whether the next
// fault is one of the disk.
func (b *badDisk) restsBefore() (rests, ofDisk bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Since(b.last) > 60*time.Millisecond, len(b.faults) > 0 && meanwhile[b.faults[0].kind] == nil
}

// disarms gives up the faults that did not happen, unless one just did.
func (b *badDisk) disarms() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hits > 0 || b.dead || len(b.faults) == 0 {
		return false
	}
	if f := b.faults[0]; b.counts[f.use] >= f.n {
		b.wrong = fmt.Sprintf("%s did not hit, and the disk had %d of these uses", f, b.counts[f.use])
	}
	b.faults = nil
	return true
}

func (b *badDisk) provesNothing() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wrong
}

// TestACaseThatProvesNothing uses the disk itself, as a helper of a test would.
func TestACaseThatProvesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		use  func(use func())
		want string
	}{
		{"the fault hits the test", func(use func()) { use() }, "hit the test"},
		{"the fault hits the agent", func(use func()) {
			done := make(chan struct{})
			go func() { defer close(done); use() }()
			<-done
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := shortDir(t)
			b := newBadDisk(t, dir, diskFault{onError, diskUse{"open", "read", "state/kept"}, 1})
			tc.use(func() { b.use("read", filepath.Join(dir, "state/kept"), "", 0) })
			equal(t, strings.Contains(b.provesNothing(), tc.want), true)
			equal(t, b.provesNothing() == "", tc.want == "")
		})
	}
	b := newBadDisk(t, shortDir(t), diskFault{onError, diskUse{"open", "read", "state/kept"}, 2})
	b.counts[b.faults[0].use] = 2
	equal(t, b.disarms(), true)
	equal(t, strings.Contains(b.provesNothing(), "did not hit"), true)
}

// calledByTheTest looks for the function that runs a test. The agent has goroutines of
// its own, so it is not on their stacks.
func calledByTheTest() bool {
	stack := make([]byte, 64<<10)
	return bytes.Contains(stack[:runtime.Stack(stack, false)], []byte("testing.tRunner("))
}

// state says how often the fault happened, and whether the agent ended.
func (b *badDisk) state() (hits int, left int, dead bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hits, len(b.faults), b.dead
}

// blockOf is what the disk has there before a write.
func blockOf(path string, at int64) []byte {
	block := make([]byte, 4096)
	if file, err := os.Open(path); err == nil {
		defer file.Close()
		file.ReadAt(block, at) // A new block has zeros.
	}
	return block
}

// starts is for the next agent. After a power cut, a block that no sync followed has
// its old contents, or zeros, which is less common. A new name that no sync followed
// is the old one.
func (b *badDisk) starts(t *testing.T) (cut bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cut = b.faults[0].kind == powerCut; cut {
		b.cuts++
	}
	for path, blocks := range b.unsynced {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if !cut || err != nil {
			continue // It is gone.
		}
		for at, old := range blocks {
			if at/4096%3 == 2 {
				clear(old)
			}
			if info, err := file.Stat(); err == nil && at < info.Size() {
				_, err := file.WriteAt(old[:min(4096, info.Size()-at)], at)
				check(t, err)
			}
		}
		check(t, file.Close())
	}
	for _, r := range slices.Backward(b.renamed) {
		if cut {
			os.Rename(r[1], r[0]) // The new name can be gone already.
		}
	}
	b.renamed, b.unsynced = nil, map[string]map[int64][]byte{}
	b.dead = false
	b.next()
	return cut
}

func (f diskFault) String() string { return fmt.Sprintf("%s at %s #%d", f.kind, f.use, f.n) }

var faultKinds = []string{onError, longError, agentEnd, powerCut}

// everyFault has the first and the last use of each kind. A block of the copy that the
// disk never gives can be any one, because each has other rows or other pages below it.
func (b *badDisk) everyFault() (all []diskFault) {
	b.mu.Lock() // The last report of an agent can outlive its copies.
	defer b.mu.Unlock()
	for _, u := range b.order {
		for _, n := range slices.Compact([]int{1, b.counts[u]}) {
			for _, kind := range faultKinds {
				all = append(all, diskFault{kind, u, n})
			}
		}
		for n := 2; (lostBlock{use: u}).ofTheCopy() && n < b.counts[u]; n++ {
			all = append(all, diskFault{longError, u, n})
		}
	}
	return all
}

// pairs have a second fault in what the agent does after the first one.
func (b *badDisk) pairs(random *rand.Rand, count int) (all [][]diskFault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	one := func() diskFault {
		u := b.order[random.IntN(len(b.order))]
		return diskFault{faultKinds[random.IntN(len(faultKinds))], u, 1 + random.IntN(b.counts[u])}
	}
	for range count {
		all = append(all, []diskFault{one(), one()})
	}
	return all
}
