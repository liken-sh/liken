package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

// Examine reads a damaged database in place, for a disk that has no room for the copy
// of SetAside. It counts what Salvage would find, and changes neither the database nor
// its log. When ContentsKnown is true, the caller can look whether other nodes have
// everything, and give the result to Refill. Otherwise close it.
//
// The numbers are those of a Salvage of the same files, with these differences.
// Unknown and Alerts are empty, and Doubtful and LeftOut can be too high. When the
// schema of the file is damaged, Examine does not guess one, so Rows stops there.
//
// The error is ErrChangedSince when a program committed meanwhile, and ErrPartlyRead
// when the disk does not give a block. Unreadable then has how many there are.
func Examine(ctx context.Context, dir string) (a *Aside, found Salvaged, err error) {
	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("examining the damaged database in %s: %w", dir, err), a.Close())
			a = nil
		}
	}()
	if _, err := regular(filepath.Join(dir, FileName)); err != nil {
		return nil, found, err
	}
	if a, err = hold(ctx, dir); err != nil {
		return a, found, err
	}
	a.examined = true
	if found, err = salvageInto(ctx, dir, nil); err != nil {
		return a, found, err
	}
	a.Unreadable = found.Unreadable
	return a, found, a.follow()
}
