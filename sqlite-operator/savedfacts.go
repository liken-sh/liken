package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// facts is what the agent has to know about a copy when it starts with no
// API server and no peer. Everything except Filled and Whole comes from the
// Database, the Nodes, and the peers.
type facts struct {
	UID       uid    `json:"uid"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// Schema is the accepted one, which the copy might not have yet.
	Schema string `json:"schema"`
	Copies int    `json:"copies"`
	// PageSize is what the Database asks for, and 0 when nobody knows that yet.
	PageSize int `json:"pageSize,omitempty"`
	// Durable is whether this node matches durable.nodeSelector.
	Durable bool `json:"durable"`
	// Peers has every other node with a copy, and whether it is durable.
	Peers map[string]bool `json:"peers"`
	// Registered is whether the DatabaseCopy of this node exists. Without it
	// the copy has no links. See awaycopies.go.
	Registered bool `json:"registered"`
	// Boot is the one in which the agent last saw the DatabaseCopy. See links.
	Boot string `json:"boot,omitempty"`
	// Inode and Site name the file that the two marks below are about.
	Inode uint64 `json:"inode"`
	Site  int64  `json:"site"`
	// Filled is whether the copy was ready once, so a mount does not wait for
	// its data again.
	Filled bool `json:"filled"`
	// Whole is whether the copy had everything that was durable at some time since
	// its file was new, and lost nothing after that. See catchup.go.
	Whole bool `json:"whole"`
	// Unwanted is whether somebody deleted the DatabaseCopy when the copy could not
	// go yet, and no pod mounted it since. See copyremoval.go.
	Unwanted bool `json:"unwanted,omitempty"`
	upkeep
	// unread is whether the file was there and could not be read.
	unread bool
}

// same leaves out the upkeep, which has a save of its own.
func (f facts) same(o facts) bool {
	return maps.Equal(f.Peers, o.Peers) && f.UID == o.UID && f.Namespace == o.Namespace && f.Name == o.Name &&
		f.Schema == o.Schema && f.Copies == o.Copies && f.PageSize == o.PageSize && f.Durable == o.Durable && f.Registered == o.Registered && f.Boot == o.Boot && f.Inode == o.Inode && f.Site == o.Site && f.Filled == o.Filled && f.Whole == o.Whole && f.Unwanted == o.Unwanted
}

// otherDurable reports whether another node has a durable copy.
func (f facts) otherDurable() bool {
	for _, durable := range f.Peers {
		if durable {
			return true
		}
	}
	return false
}

// fillsFrom reports whether a copy that is not ready needs a comparison with the peer.
func (f facts) fillsFrom(peer string) bool { return f.Peers[peer] || !f.otherDurable() }

func (f facts) clone() facts {
	f.Peers = maps.Clone(f.Peers)
	return f
}

// state is the directory of the agent on the node's disk.
//
//	copies/<uid>/       what a pod mounts
//	saved/<uid>.json    the facts
//	saved/<uid>.said-safe  what the DatabaseCopy can say. See saidsafe.go.
//	saved/<uid>.unsealed  the checksums that the database does not have yet. See unsealedlist.go.
//	saved/<uid>.check   how many checks of a table were cut off. See cutcheck.go.
//	saved/<uid>.finding the damage of a copy that is in kept/. A pod could write to
//	                    it beside the copy.
//	mounts/             the records of the plugin
//	copies.lock         the locks on the copies. See copylocks.go.
//	kept.json           how long the agent saw each directory in kept/
//	scratch/            a copy that is made to repair another one, and what is
//	                    being removed. The next start empties it.
//	kept/<time>.<uid>.<why>/  what is removed 30 days after the time,
//	                    except the damaged files that can have the only copy of
//	                    an edit. See unreadfiles.go.
type state string

func (s state) copies() string         { return filepath.Join(string(s), "copies") }
func (s state) copyDir(u uid) string   { return filepath.Join(s.copies(), u.String()) }
func (s state) saved() string          { return filepath.Join(string(s), "saved") }
func (s state) savedFile(u uid) string { return filepath.Join(s.saved(), u.String()+".json") }
func (s state) mounts() string         { return filepath.Join(string(s), "mounts") }
func (s state) scratch() string        { return filepath.Join(string(s), "scratch") }
func (s state) kept() string           { return filepath.Join(string(s), "kept") }

func (s state) prepare() error {
	if err := removeAll(s.scratch()); err != nil {
		// A read-only disk still has copies to report. Who uses a name in there
		// removes it first.
		slog.Warn("Emptying the scratch directory", "error", err)
	}
	for _, dir := range []string{s.copies(), s.saved(), s.mounts(), s.scratch(), s.kept()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// save is the only way in which the file changes. It waits for the disk, so
// a power cut leaves the old file or the new one.
func (s state) save(f facts) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := replaceFile(s.savedFile(f.UID), data); err != nil {
		return fmt.Errorf("saving the facts of a copy: %w", err)
	}
	return nil
}

// load reads what this node has. A copy whose facts cannot be read still
// opens. Its other facts come from the API server.
func (s state) load() ([]facts, error) {
	found := map[uid]facts{}
	for _, dir := range []string{s.saved(), s.copies()} {
		entries, err := readDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name, isFacts := strings.CutSuffix(entry.Name(), ".json")
			u, err := parseUID(name)
			if err != nil || isFacts != (dir == s.saved()) {
				continue
			}
			if _, ok := found[u]; ok {
				continue
			}
			f := facts{UID: u, Peers: map[string]bool{}}
			if isFacts {
				if f, err = s.read(u); err != nil {
					// The empty facts say that the copy is not whole.
					slog.Error("Reading the facts of a copy", "databaseUID", u, "error", err)
					f.unread = true
				}
			}
			found[u] = f
		}
	}
	var all []facts
	for _, f := range found {
		all = append(all, f)
	}
	return all, nil
}

// finishRemovals removes the facts of a copy whose directory is in kept/ already,
// as after a power cut inside retire. Otherwise the agent would make an empty
// copy from them, and that would be the latest one in kept/ then.
//
// The inode of the database file tells that the directory was moved. A directory
// that is lost can have an older copy in kept/, and then its facts stay. When a
// person moved the state to another disk, the inodes mean nothing, so the facts of
// a directory that is there stay too. left are those whose facts the disk does not
// let go. The agent must not open them, and the next start tries again.
func (s state) finishRemovals() (done, left []uid, err error) {
	entries, err := readDir(s.kept())
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		u, copied := keptCopyOf(entry.Name())
		if !copied {
			continue
		}
		f, err := s.read(u)
		if err != nil || f.Inode == 0 || f.Inode != inodeOf(filepath.Join(s.kept(), entry.Name())) {
			continue
		}
		if _, err := os.Lstat(s.copyDir(u)); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		slog.Info("Finishing the removal of a copy", "databaseUID", u, "directory", entry.Name())
		err = s.keepFinding(u)
		if err == nil {
			err = errors.Join(s.forget(u), syncDir(s.saved()))
		}
		if err != nil {
			slog.Error("Finishing the removal of a copy", "databaseUID", u, "error", err)
			left = append(left, u)
			continue
		}
		done = append(done, u)
	}
	return done, left, nil
}

func (s state) read(u uid) (facts, error) {
	empty := facts{UID: u, Peers: map[string]bool{}}
	data, err := os.ReadFile(s.savedFile(u))
	if err != nil {
		return empty, err
	}
	var f facts
	if err := json.Unmarshal(data, &f); err != nil || f.UID != u {
		return empty, errors.Join(err, fmt.Errorf("%s has the UID %s", s.savedFile(u), f.UID))
	}
	if f.Peers == nil {
		f.Peers = map[string]bool{}
	}
	return f, nil
}

// keepFor is how long the copy of a deleted Database stays, a removed copy,
// and a damaged file.
const keepFor = 30 * 24 * time.Hour

// keep moves a directory to kept/. When the copy has a name there with the
// same second, for any reason, this one gets the next free second. So no two
// names are the same, and they sort by age.
func (s state) keep(from string, u uid, why string, at time.Time) (string, error) {
	entries, err := readDir(s.kept())
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, entry := range entries {
		seconds, rest, _ := strings.Cut(entry.Name(), ".")
		if strings.HasPrefix(rest, u.String()+".") && filepath.Join(s.kept(), entry.Name()) != from {
			taken[seconds] = true
		}
	}
	second := at.Unix()
	for taken[strconv.FormatInt(second, 10)] {
		second++
	}
	to := filepath.Join(s.kept(), fmt.Sprintf("%d.%s.%s", second, u, why))
	return to, rename(from, to)
}

// retire moves a copy away, because its Database was "deleted", or only the
// copy was "removed". The directory stays the same one, so a pod that still
// has it mounted keeps its files.
func (s state) retire(u uid, why string, now time.Time) error {
	_, err := s.keep(s.copyDir(u), u, why, now)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("moving a copy that is %s: %w", why, err)
	}
	if err := s.keepFinding(u); err != nil {
		return err
	}
	if err := s.forget(u); err != nil {
		return err
	}
	return errors.Join(syncDir(s.copies()), syncDir(s.kept()), syncDir(s.saved()))
}

func (s state) findingFile(u uid) string { return filepath.Join(s.saved(), u.String()+".finding") }

// looked is what the checks of a file found, and when they looked.
type looked struct {
	Finding finding              `json:"finding,omitzero"`
	Checked map[string]time.Time `json:"checked,omitempty"`
	CheckAt time.Time            `json:"checkAt,omitzero"`
}

// keepFinding saves that for a copy whose facts go. The copy can come back, and not
// every damage shows when a file is opened. So a check that was due is due then.
func (s state) keepFinding(u uid) error {
	f, err := s.read(u)
	if err != nil || f.Finding == (finding{}) && f.CheckAt.IsZero() {
		// The damage that is saved there is of an earlier copy.
		if err := os.Remove(s.findingFile(u)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(looked{f.Finding, f.Checked, f.CheckAt})
	if err != nil {
		return err
	}
	return replaceFile(s.findingFile(u), data)
}

// restore brings back the copy of a Database that was deleted and is here
// again with the same UID, as after the restore of a cluster's backup. A copy
// that a person removed does not come back: a new one fills from the peers.
//
// When the copy could not be moved away, it is still in its place. The facts have
// the damage that was known.
func (s state) restore(u uid) (facts, error) {
	f := facts{UID: u, Peers: map[string]bool{}}
	if data, err := os.ReadFile(s.findingFile(u)); err == nil {
		var l looked
		err := json.Unmarshal(data, &l)
		if f.Finding, f.Checked, f.CheckAt = l.Finding, l.Checked, l.CheckAt; err != nil {
			slog.Error("Reading the damage of a copy that comes back. The next check of its indexes looks for it", "databaseUID", u, "error", err)
		}
	}
	if _, err := os.Stat(s.copyDir(u)); err == nil {
		if last, err := s.read(u); err == nil {
			f.upkeep = last.upkeep
		}
		return f, nil
	}
	entries, err := readDir(s.kept())
	if err != nil {
		return f, err
	}
	for _, entry := range slices.Backward(entries) { // the latest one
		if strings.HasSuffix(entry.Name(), "."+u.String()+".deleted") {
			return s.bringBack(filepath.Join(s.kept(), entry.Name()), f)
		}
	}
	f.upkeep = upkeep{} // It gets a new copy.
	return f, nil
}

// bringBack fails while the 30 days of the copy end, or while a pod still has it.
// The mount is tried again.
func (s state) bringBack(from string, f facts) (facts, error) {
	dir, err := identityAt(from)
	if err != nil {
		return f, err
	}
	lock, err := lockCopy(string(s), dir, exclusive)
	if err != nil {
		return f, err
	}
	defer lock.Close()
	if f.Finding != (finding{}) {
		// With the inode, an agent that ends here does not take these facts for those
		// of a new copy. See finishRemovals.
		f.Inode = inodeOf(from)
		if err := s.save(f); err != nil {
			return f, err
		}
	}
	if err := rename(from, s.copyDir(f.UID)); err != nil {
		return f, err
	}
	return f, errors.Join(syncDir(s.copies()), syncDir(s.kept()))
}

// ages is how long the agent saw each directory in kept/, in seconds. The clock
// of a machine can be wrong for a while, as after a flat battery, and then a
// directory would look 30 days old at once. So only time that passes while an
// agent runs counts.
func (s state) ages() map[string]int64 {
	ages := map[string]int64{}
	data, err := os.ReadFile(s.agesFile())
	if err == nil {
		err = json.Unmarshal(data, &ages)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("Reading the ages of the old copies. They stay for 30 more days", "error", err)
		return map[string]int64{}
	}
	return ages
}

// keptFor gives the UID and the last part of a name in kept/.
func (s state) keptFor(name string) (u, why string) {
	if parts := strings.Split(name, "."); len(parts) == 3 {
		return parts[1], parts[2]
	}
	return "", ""
}

func (s state) agesFile() string { return filepath.Join(string(s), "kept.json") }

// clean removes what was kept for long enough. passed is the time since the
// last run. It returns how long the next one has at least, or zero when nothing
// is kept.
func (s state) clean(passed time.Duration, mounted func(dir fileID) bool) (left time.Duration, err error) {
	entries, err := readDir(s.kept())
	if err != nil {
		return 0, err
	}
	was, ages := s.ages(), map[string]int64{}
	stays := func(name string, age, rest time.Duration) {
		ages[name] = int64(age / time.Second)
		if left == 0 || rest < left {
			left = rest
		}
	}
	for _, entry := range entries {
		name := entry.Name()
		seconds, _, _ := strings.Cut(name, ".")
		if _, err := strconv.ParseInt(seconds, 10, 64); err != nil {
			continue // A person put it there.
		}
		if u, why := s.keptFor(name); why == unreadFile || why == incompleteFile {
			if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.HasSuffix(e.Name(), "."+u+".deleted") }) {
				continue // It can have the only copy of an edit.
			}
		}
		age := time.Duration(0)
		if had, seen := was[name]; seen {
			age = time.Duration(had)*time.Second + passed
		}
		if age < keepFor {
			stays(name, age, keepFor-age)
			continue
		}
		// Nothing moves a mounted copy here. A restored cluster or a lost
		// record of the plugin could still bring that about.
		removed, e := s.discard(name, mounted)
		if !removed {
			slog.Warn("Keeping an old copy, because a pod still has it or it cannot be removed", "directory", name, "error", e)
			stays(name, age, 24*time.Hour)
		} else {
			err = errors.Join(err, e)
		}
	}
	if !maps.Equal(was, ages) {
		data, e := json.Marshal(ages)
		if e == nil {
			e = replaceFile(s.agesFile(), data)
		}
		err = errors.Join(err, e)
	}
	return left, err
}

// discard removes a directory from kept/, and reports whether it is gone from
// there. The lock keeps the plugin and restore out until the end. The directory
// goes to scratch/ first, so a power cut leaves no half of a copy that restore
// could find.
func (s state) discard(name string, mounted func(dir fileID) bool) (gone bool, err error) {
	from, to := filepath.Join(s.kept(), name), filepath.Join(s.scratch(), name)
	dir, err := identityAt(from)
	if err == nil {
		lock, busy := lockCopy(string(s), dir, exclusive)
		if busy != nil {
			return false, busy
		}
		defer lock.Close()
		if mounted(dir) {
			return false, nil
		}
		err = rename(from, to)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil // It was brought back.
	}
	if err != nil {
		return false, err
	}
	slog.Info("Removing a copy that was kept for 30 days", "directory", name)
	if u, copied := keptCopyOf(name); copied && !s.keepsCopy(u) {
		os.Remove(s.findingFile(u)) // The one of a copy that is gone does no harm.
	}
	return true, errors.Join(syncDir(s.kept()), removeAll(to))
}

// keepsCopy is whether kept/ has a whole copy with the UID, or nobody can tell.
func (s state) keepsCopy(u uid) bool {
	entries, err := readDir(s.kept())
	return err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		of, copied := keptCopyOf(e.Name())
		return copied && of == u
	})
}

// keptCopyOf is the UID of a whole copy in kept/. A damaged file has another
// name, and no pod ever had it.
func keptCopyOf(name string) (u uid, copied bool) {
	parts := strings.Split(name, ".")
	if len(parts) != 3 || parts[2] != "deleted" && parts[2] != "removed" {
		return uid{}, false
	}
	u, err := parseUID(parts[1])
	return u, err == nil
}
