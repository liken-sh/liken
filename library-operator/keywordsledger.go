package main

// keywordsledger.go is the keywords fact's own list. The .nfo file holds the
// tags, which any program and any person can also write, so the ledger says
// which of them this fact answers for and which provider gave each one.

import (
	"slices"
	"strings"
)

// One keyword the providers gave for the folder's title.
type keywordEntry struct {
	Name     string        `yaml:"name"`
	Provider providerNames `yaml:"provider"`
	// The .nfo file already had the tag when the fact first saw it. The fact
	// did not write it, so it never takes it out.
	Existing bool `yaml:"existing,omitempty"`
	// A person took the tag out of the .nfo file after the fact wrote it, so
	// the fact does not write it again.
	Removed bool `yaml:"removed,omitempty"`
	// The fact is about to write the tag, or to take it out. An entry that
	// keeps this mark is from a run that ended before it knew that the .nfo
	// file was written. So a missing tag is no person's doing, and the next run
	// writes it where a source gives it.
	Pending bool `yaml:"pending,omitempty"`
}

func hasTag(tags []string, name string) bool {
	return slices.ContainsFunc(tags, func(held string) bool { return strings.EqualFold(held, name) })
}

// keywordsRewritten says whether a tag is missing because another program
// wrote the .nfo file again, and not because a person took that one tag out.
// It is so where the file holds none of the tags this fact wrote from the same
// source. A media server can write TMDb's keywords itself, so a tag of TMDb's
// that is still there says nothing about the ones that Wikidata alone gave.
// Where one source gave a title one tag, a person who removes it looks the
// same as such a program, and the tag comes back.
func keywordsRewritten(tags []string, entries []keywordEntry, missing keywordEntry) bool {
	written := false
	for _, entry := range entries {
		if entry.Removed || entry.Existing || entry.fromTMDb() != missing.fromTMDb() {
			continue
		}
		if hasTag(tags, entry.Name) {
			return false
		}
		written = written || !entry.Pending
	}
	return written
}

func (k keywordEntry) fromTMDb() bool {
	return slices.Contains(k.Provider, providerBlockTMDb)
}

func (k keywordEntry) isClass() bool {
	return slices.Contains(k.Provider, providerBlockWikidata)
}
