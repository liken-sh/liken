package main

// taglinefact.go is the tagline fact: the one line that a film's card leads
// with. Radarr writes an empty <tagline /> into every movie.nfo, beside a
// plot, so the overview fact never asks about such a title. The tagline is a
// fact of its own, which fills the one element and leaves the group of the
// overview as another program wrote it.
//
// This fact writes only where the file has no tagline, or has the one that
// this fact wrote. An element with no text in it is no tagline.
//
// Radarr writes the file again when its own data changes, and empties the
// element. So the ledger keeps the tagline, as a rating's ledger keeps the
// score (keptratings.go). The walk takes it from there, and the fact puts it
// back in the file when its attempt is 30 days old, so the two programs
// change the file for each other once a month at most.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// nfoTagline is the first tagline with text in it, or empty where the
// document has none. A document that does not parse has none.
func nfoTagline(document []byte) string {
	var read struct {
		Taglines []string `xml:"tagline"`
	}
	if err := lenientXML(document).Decode(&read); err != nil {
		return ""
	}
	for _, tagline := range read.Taglines {
		if tagline = strings.TrimSpace(tagline); tagline != "" {
			return tagline
		}
	}
	return ""
}

// takesTagline tries the edit on a document, so no provider is asked for a
// tagline that has nowhere to go.
func takesTagline(document []byte) error {
	if !hasRootElement(document) {
		return errNFOWithoutRoot
	}
	_, err := editElementGroup(document, nfoGroup(factTagline), [][]byte{textElement("tagline", "liken")})
	return err
}

// Whether the file has a tagline that this fact did not write.
func taglineOfAnother(document []byte, ledger likenLedger) bool {
	held := nfoTagline(document)
	wrote, _ := ledger.itemAt(likenSelfPath)
	return held != "" && held != wrote.Tagline
}

// One title: the .nfo file is read, the provider is asked, the element is
// written, and the ledger keeps the answer. It returns the result of the
// attempt, and whether the .nfo file changed.
func (e *enricher) fillTagline(ctx context.Context, line *answerLine, item identityItem) (string, bool) {
	folder := filepath.Join(e.root, item.path)
	nfoPath, rootElement := identityNFO(e.kind, folder)
	document, err := os.ReadFile(nfoPath)
	if errors.Is(err, fs.ErrNotExist) {
		document, err = minimalNFO(rootElement, item.title), nil
	}
	if err == nil {
		err = takesTagline(document)
	}
	if err != nil {
		e.logf("could not read or edit the .nfo file of %s: %v", opaqueID(item.id), err)
		e.recordNFO(folder, factTagline, nil, attemptError, nil)
		return attemptError, false
	}
	ledger, err := readLikenLedger(folder, factTagline)
	if err != nil {
		e.logf("could not read the ledger of %s: %v", opaqueID(item.id), err)
		return attemptError, false
	}
	if taglineOfAnother(document, ledger) {
		return e.leaveTagline(folder, item, ledger), false
	}
	// A volume that takes no write costs no request.
	if err := e.writer.checkLikenLedger(folder, factTagline); err != nil {
		e.noteUnwrittenTagline(ctx, item, err)
		return attemptError, false
	}

	answers, spent, err := line.ask(ctx, factTagline, titleRef{kind: e.kind, ids: nfoIDs(document)})
	if err != nil {
		e.logf("could not ask for the %s of %s: %v", factTagline, opaqueID(item.id), err)
		e.recordNFO(folder, factTagline, nil, attemptError, nil)
		return attemptError, false
	}
	if len(answers) == 0 && spent {
		return "", false
	}
	answer, names := mergeAnswers(factTagline, answers)
	if !answersFact(factTagline, answer) {
		e.logf("no provider holds the %s of %s", factTagline, opaqueID(item.id))
		e.recordNFO(folder, factTagline, nil, attemptNothing, nil)
		return attemptNothing, false
	}
	return e.writeTagline(folder, nfoPath, item, document, ledger, answer, names)
}

// leaveTagline is the end for a title whose tagline another writer wrote. It
// is a fight only where this fact had written one before. A title that the
// fact never asked about gets no record, only its rows: the catalog says it
// lacks a tagline because it was read before this fact existed, or before the
// other writer wrote.
func (e *enricher) leaveTagline(folder string, item identityItem, ledger likenLedger) string {
	if wrote, _ := ledger.itemAt(likenSelfPath); wrote.Tagline != "" {
		e.logf("another writer holds the %s of %s, so this run left it", factTagline, opaqueID(item.id))
		e.recordNFO(folder, factTagline, nil, attemptFight, nil)
		return attemptFight
	}
	if ledger.attemptAt(likenSelfPath).At.IsZero() {
		e.writeRows(factTagline, folder, true)
		return attemptFound
	}
	e.recordNFO(folder, factTagline, nil, attemptFound, nil)
	return attemptFound
}

// The write reads the file again under its lock, because the providers took
// time to answer. A tagline that a person or a program wrote in between
// stays.
func (e *enricher) writeTagline(folder, nfoPath string, item identityItem, document []byte, ledger likenLedger,
	answer factAnswer, names providerNames) (string, bool) {
	refused := func(err error) (string, bool) {
		e.logf("could not write the %s of %s: %v", factTagline, opaqueID(item.id), err)
		e.recordNFO(folder, factTagline, nil, attemptError, names)
		return attemptError, false
	}
	release, err := lockNFO(e.writer.locks, nfoPath)
	if err != nil {
		return refused(err)
	}
	defer release()
	left, written := false, false
	held, err := e.writer.update(nfoPath, func(fresh []byte) ([]byte, error) {
		left, written = false, false
		if fresh == nil {
			fresh = document
		}
		if !hasRootElement(fresh) {
			return nil, errNFOWithoutRoot
		}
		if left = taglineOfAnother(fresh, ledger); left || nfoTagline(fresh) == answer.Tagline {
			return nil, nil
		}
		written = true
		return editElementGroup(fresh, nfoGroup(factTagline), nfoElements(factTagline, answer))
	})
	if err != nil {
		return refused(err)
	}
	if left {
		return e.leaveTagline(folder, item, ledger), false
	}
	hash, err := groupHash(held, nfoGroup(factTagline))
	if err != nil {
		return refused(err)
	}
	if written {
		e.logf("wrote the %s of %s from %s", factTagline, opaqueID(item.id), strings.Join(names, ", "))
	}
	// The ids say which title the tagline is of, as they do for a score.
	e.recordNFO(folder, factTagline, &likenItem{Path: likenSelfPath, Provider: names, ID: nfoIDs(held),
		Wrote: hash, Written: time.Now().UTC(), Tagline: answer.Tagline}, attemptFound, names)
	return attemptFound, written
}

// The attempt of a title whose folder refuses the ledger, straight into the
// catalog, so no later pass of the Job tries the folder again. The next walk
// takes the row out, because the volume holds no such attempt.
func (e *enricher) noteUnwrittenTagline(ctx context.Context, item identityItem, refused error) {
	e.logf("could not write the %s ledger of %s: %v", factTagline, opaqueID(item.id), refused)
	if err := e.writeAttemptRows(ctx, []attemptRow{{Library: e.library, Item: item.id, Fact: factTagline,
		At: time.Now().Unix(), Result: attemptError}}); err != nil {
		e.logf("could not write the %s attempt row of %s: %v", factTagline, opaqueID(item.id), err)
	}
}

// The tagline that one title's ledger keeps.
type keptTagline struct {
	item  string
	entry likenItem
}

func (s likenDir) keptTaglines(fact string, ledger likenLedger) []keptTagline {
	entry, _ := ledger.itemAt(likenSelfPath)
	if fact != factTagline || entry.Tagline == "" {
		return nil
	}
	return []keptTagline{{item: s.item, entry: entry}}
}

// fillTaglines adds each kept tagline to the title whose .nfo file has none,
// and to what the theme score reads. Then it drops the kept entries. It
// returns the attempts to leave out: the file lost the tagline, and the kept
// one is of another title, because a person corrected the ids. The fact then
// asks again, and records the new title's answer.
func (r *walkResult) fillTaglines() map[attemptKey]bool {
	type titleRow struct {
		tagline *string
		ids     providerIDs
	}
	rows := map[string]titleRow{}
	for at := range r.movies {
		row := &r.movies[at]
		rows[row.Id] = titleRow{&row.Body.Tagline, row.Body.ProviderIDs}
	}
	for at := range r.series {
		row := &r.series[at]
		rows[row.Id] = titleRow{&row.Body.Tagline, row.Body.ProviderIDs}
	}
	gone := map[attemptKey]bool{}
	for _, kept := range r.keptTaglines {
		row, held := rows[kept.item]
		if !held || *row.tagline != "" {
			continue
		}
		if idsDisagree(row.ids, kept.entry.ID) {
			gone[attemptKey{Item: kept.item, Fact: factTagline}] = true
			continue
		}
		*row.tagline = kept.entry.Tagline
		for at := range r.themeSubjects {
			if subject := &r.themeSubjects[at]; subject.item == kept.item {
				subject.tagline = kept.entry.Tagline
			}
		}
	}
	r.keptTaglines = nil
	return gone
}
