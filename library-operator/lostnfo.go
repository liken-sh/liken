package main

// Another program can delete a title's .nfo file or write it again with
// nothing that the facts put there. Radarr deletes movie.nfo when it upgrades
// a movie's video, and the probe then writes a file that holds the title and
// the streams alone. The attempts live in .liken/, so they stay, and they say
// the title is answered. If they still counted, the title would go without
// its ids, its year, and its plot until their windows passed, which takes up
// to thirty days.
//
// Only a file that lost every group counts. A program that rewrites the file
// on its own schedule can drop one group each time, as Radarr does with the
// Metacritic rating, which it has no element for. If one missing group
// reopened its fact, the fact and that program would undo each other's write
// on every walk, and each round would spend a provider's daily quota. A
// rating that is lost alone comes from its ledger (keptratings.go).

import (
	"errors"
	"io/fs"
	"os"
)

// nfoHoldsNoFact reports whether an .nfo file holds no element of any nfo
// fact's group. A file that is not there holds none. A file that cannot be
// read or parsed might hold some, so it answers false.
//
// It reads the groups and not the nfo_facts column, because the column goes
// by one element of each group. A title whose overview has a tagline and no
// plot answers nothing there, and it would reopen on every walk.
func nfoHoldsNoFact(path string) bool {
	document, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	for _, fact := range nfoFacts {
		if hash, err := groupHash(document, nfoGroup(fact)); err != nil || hash != "" {
			return false
		}
	}
	return true
}

// lostAttempt reports whether an attempt describes something the title's .nfo
// file held before it lost every fact. A fight counts beside a found attempt:
// it says another writer holds the group, and no writer holds a group that is
// gone.
//
// The identity attempt stands while the title holds any id, from the .nfo
// file or from the folder's name. The credits attempt always stands, because
// the credits gap reads credits.yaml, which stays when the .nfo file goes.
func (s likenDir) lostAttempt(fact string, ledger likenLedger, attempt likenAttempt) bool {
	if !s.emptyNFO || attempt.Path != likenSelfPath ||
		(attempt.Result != attemptFound && attempt.Result != attemptFight) {
		return false
	}
	entry, held := ledger.itemAt(likenSelfPath)
	if !held {
		return false
	}
	if fact == factIdentity {
		return s.unnamed && len(entry.ID) > 0
	}
	return nfoFactSet[fact] && fact != factCredits && entry.Wrote != ""
}
