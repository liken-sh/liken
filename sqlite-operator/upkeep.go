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
	"time"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// upkeep is what the agent knows about the file of a copy and its disk. It is
// saved before anything depends on it, so an agent that starts again goes on with
// a repair, and does not say that all is well.
type upkeep struct {
	// Checked has the last check of the indexes of each table, and CheckAt the
	// time of the next one. They only order the checks. See indexcheck.go.
	Checked map[string]time.Time `json:"checked,omitempty"`
	CheckAt time.Time            `json:"checkAt,omitzero"`
	// DiskError is the last error of the disk. See diskerror.go.
	DiskError diskError `json:"diskError,omitzero"`
	// Finding is damage that no second read has denied, and that no repair has
	// ended. See secondread.go.
	Finding finding `json:"finding,omitzero"`
	// Rereads has the damaged files that could not be read to their end, by the
	// time in their name. See unreadfiles.go.
	Rereads map[string]nextRead `json:"rereads,omitempty"`
	// Held is what the durable copies have of the file, and of the damaged files. See
	// heldcontents.go.
	Held map[string]held `json:"held,omitempty"`
	// Reached is the count of edits that the file has at least, and the one that each
	// damaged file had to have, by the time in its name. See lostlog.go.
	Reached map[string]int64 `json:"reached,omitempty"`
}

func (u upkeep) clone() upkeep {
	u.Checked, u.Rereads, u.Held, u.Reached = maps.Clone(u.Checked), maps.Clone(u.Rereads), maps.Clone(u.Held), maps.Clone(u.Reached)
	if u.Reached == nil {
		u.Reached = map[string]int64{}
	}
	if u.Held == nil {
		u.Held = map[string]held{}
	}
	if u.Checked == nil {
		u.Checked = map[string]time.Time{}
	}
	if u.Rereads == nil {
		u.Rereads = map[string]nextRead{}
	}
	return u
}

// finding is damage that somebody noticed in the file.
type finding struct {
	Text string `json:"text"`
	// Table is the one whose check found it, and empty when that is not known.
	Table string `json:"table,omitempty"`
	// Emptying is true from the moment at which the repair can have emptied the
	// file.
	Emptying bool `json:"emptying,omitempty"`
}

func (f finding) err() error {
	if f == (finding{}) {
		return nil
	}
	return fmt.Errorf("%w: %s", store.ErrDamaged, f.Text)
}

// saveUpkeep saves it in the memory of the node first, because the disk can be
// the thing that fails. The memory outlives the agent. An error does not end the
// work of the copy.
func (d *database) saveUpkeep() {
	if err := d.agent.saveUpkeep(d.uid, d.upkeep); err != nil {
		d.log.Warn("Could not save the upkeep of a copy in memory", "error", err)
	}
	f := d.saved
	if f.UID == (uid{}) {
		f = d.current()
	}
	f.upkeep = d.upkeep
	if err := d.agent.state.save(f); err != nil {
		d.log.Warn("Could not save the upkeep of a copy", "error", err)
	}
}

func (a *nodeAgent) upkeepFile(u uid) string {
	return filepath.Join(a.cfg.RunDir, u.String()+".upkeep.json")
}

func (a *nodeAgent) saveUpkeep(u uid, k upkeep) error {
	data, err := json.Marshal(k)
	if err == nil {
		err = replaceFile(a.upkeepFile(u), data)
	}
	if err != nil {
		// The file on the disk is newer than an old one here.
		err = errors.Join(err, os.Remove(a.upkeepFile(u)))
	}
	return err
}

// loadUpkeep takes the one in memory, which is never older than the one on the
// disk. After a boot there is none.
func (a *nodeAgent) loadUpkeep(f facts) upkeep {
	data, err := os.ReadFile(a.upkeepFile(f.UID))
	k := upkeep{}
	if err == nil {
		err = json.Unmarshal(data, &k)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("Reading the upkeep of a copy in memory", "databaseUID", f.UID, "error", err)
		}
		k = f.upkeep
	}
	return k.clone()
}
