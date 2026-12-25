package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// While a program keeps the write lock, an edit can leave this node before the store has
// its checksum. The agent keeps those checksums here, on the disk before the message goes.
// Otherwise damage to such a row after a power cut would look like its contents.

// errUnsealedLost is for a list that was there and is damaged. The rows on it cannot be
// checked any more.
var errUnsealedLost = errors.New("the list of the checksums is damaged")

type unsealedList struct {
	Rows []replica.Unsealed `json:"rows"`
	// Sum is of Rows. The next life of the agent believes these checksums more than the
	// file of the database.
	Sum string `json:"sum"`
}

func (s state) unsealedFile(u uid) string { return filepath.Join(s.saved(), u.String()+".unsealed") }

func sumOfUnsealed(rows []replica.Unsealed) (string, error) {
	data, err := json.Marshal(rows)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), err
}

// saveUnsealed replaces the whole list, also when no edit is left on it. The old one would
// name edits that have a checksum now.
func (s state) saveUnsealed(u uid, rows []replica.Unsealed) error {
	sum, err := sumOfUnsealed(rows)
	if err != nil {
		return err
	}
	data, err := json.Marshal(unsealedList{rows, sum})
	if err == nil {
		err = replaceFile(s.unsealedFile(u), data)
	}
	if err != nil {
		return fmt.Errorf("saving the checksums of the last edits: %w", err)
	}
	return nil
}

// loadUnsealed gives errUnsealedLost for a list that has other contents than the agent
// wrote. Another error says nothing about the list.
func (s state) loadUnsealed(u uid) ([]replica.Unsealed, error) {
	data, err := os.ReadFile(s.unsealedFile(u))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // No edit of this copy ever left without its checksum.
	}
	if err != nil {
		return nil, fmt.Errorf("reading the checksums of the last edits: %w", err)
	}
	var list unsealedList
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%w: %w", errUnsealedLost, err)
	}
	if sum, err := sumOfUnsealed(list.Rows); err != nil || sum != list.Sum {
		return nil, errUnsealedLost
	}
	return list.Rows, nil
}

// unsealed gives the core the list of its last life. A disk that does not give the list can
// do it a moment later, so the copy waits as long as for a damaged file.
func (d *database) unsealed() (rows []replica.Unsealed, lost bool, err error) {
	rows, err = d.agent.state.loadUnsealed(d.uid)
	if err == nil {
		d.listing = patience{}
		return rows, false, nil
	}
	if !errors.Is(err, errUnsealedLost) {
		d.noteDiskError(err)
		if d.listing.begin(); !d.listing.over(d.agent.cfg.Pace.KeepDamaged) {
			return nil, false, err
		}
	}
	// Before the core opens. It seals the rows as they are, and then nothing shows that
	// nobody could check them.
	d.warn("ChecksumsLost", "The agent cannot read its list of the checksums of the last edits. When a power cut or the disk damaged one of these rows, nobody can notice it. The Event UncheckedRows says how many rows there are. Compare them with another node, and check the disk: "+err.Error())
	return nil, true, nil
}
