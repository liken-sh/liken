package main

// likenledger.go is the .liken/ directory beside a title: what each fact
// writes there, and how an entry is keyed. One file per writer is what lets
// several containers write beside one title on a network mount with no locks.
// No two of them ever open the same file for write.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The directory beside a title that holds liken's own files. It is a dot
// name, so the walk and every ecosystem player skip it.
const likenDirectory = ".liken"

// The entry path that names the folder's own title, as against a file under a
// season folder.
const likenSelfPath = "."

// The ids are a map of provider to id and never one column, because a title
// carries ids under several schemes and a later fact adds more.
type providerIDs map[string]string

// A numeric id is written as a number, which is the shape the plan's example
// and every provider's own documentation use.
func (p providerIDs) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
	for _, provider := range sortedKeys(p) {
		value := &yaml.Node{Kind: yaml.ScalarNode, Value: p[provider]}
		if allDigits(p[provider]) {
			value.Tag = "!!int"
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: provider}, value)
	}
	return node, nil
}

// A number and a string both read back as one id, so a person who quotes an
// id by hand is read the same as the writer.
func (p *providerIDs) UnmarshalYAML(node *yaml.Node) error {
	var raw map[string]any
	if err := node.Decode(&raw); err != nil {
		return err
	}
	ids := providerIDs{}
	for provider, value := range raw {
		ids[provider] = fmt.Sprint(value)
	}
	*p = ids
	return nil
}

func allDigits(value string) bool {
	return value != "" && strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func sortedKeys(ids providerIDs) []string {
	keys := make([]string, 0, len(ids))
	for key := range ids {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// One .liken/<fact>.yaml file: the ledger the identity fact keeps, and
// the attempts every fact appends to.
type likenLedger struct {
	Items []likenItem `yaml:"items,omitempty"`
	// The credits fact's own list, in the file that is its ledger: one entry per
	// credited person, with the directory in .contributors/ that holds that
	// person. Only the credits fact writes it, so the list, the answer, and the
	// attempts are one write of one file.
	Credits []creditEntry `yaml:"credits,omitempty"`
	// The alternate-titles fact's own list: the other titles of the folder's
	// title, which the walk puts in the title's body for search.
	AlternateTitles []alternateTitle `yaml:"titles,omitempty"`
	// The keywords fact's own list: the keywords of the folder's title and
	// where each one came from. The walk reads it for the theme score.
	Keywords []keywordEntry `yaml:"keywords,omitempty"`
	// The arrival fact's own list, in the file that is its ledger: one entry
	// per video file with the time it arrived. Only the arrival fact writes it,
	// and the walk reads it for the added and arrived columns.
	Files []arrivalEntry `yaml:"files,omitempty"`
	// The probe fact's own list, in the file that is its ledger: one record
	// per file it opened, with every stream ffprobe found. Only the probe
	// fact writes it. The walk reads it for the technical columns and the
	// stream rows, so a rebuilt catalog never opens the files again.
	Probes []probedFile `yaml:"probes,omitempty"`
	// The trailer fact's own list, in the file that is its ledger: one entry
	// per trailer a provider named for the title, with the score the fact gave
	// it. Only the trailer fact writes it. The walk reads it for the trailers
	// table, so a rebuilt catalog never asks a provider again.
	Trailers []trailerEntry `yaml:"trailers,omitempty"`
	// The trailerfile fact's own record: the one file it pulled beside the
	// title, and nothing where it has pulled none.
	TrailerFile *trailerFileEntry `yaml:"trailerfile,omitempty"`
	// The marks fact's own list, in the file that is its ledger: one entry per
	// span a provider answered for a file in this folder, keyed by the file's
	// entry path, in the order the providers answered. Only the marks fact
	// writes it. The walk reads it for the marks table, so a rebuilt catalog
	// never asks a provider again.
	Marks []markEntry `yaml:"marks,omitempty"`
	// The appearances fact's own list, in the file that is its ledger: one
	// entry per video file the match answered for, keyed by the file's entry
	// path. Only the appearances worker writes it (appearancesledger.go).
	Appearances []appearancesEntry `yaml:"appearances,omitempty"`
	// The color fact's own list, in the file that is its ledger: one entry per
	// video of the film that has tiles, keyed by the file's entry path. Only
	// the color fact writes it (colorfact.go).
	Colors []colorEntry `yaml:"colors,omitempty"`
	// The dialogue fact's own list, in the file that is its ledger: one entry
	// per text of a video, keyed by the video's entry path. Only the dialogue
	// fact writes it. The walk reads it for the dialogue table
	// (dialoguerows.go).
	Dialogue []dialogueEntry `yaml:"dialogue,omitempty"`
	// The contributor.deaths fact's own list, in the one ledger that
	// .contributors/ itself holds: the people who may have died lately
	// (contributordeaths.go).
	Deaths   []deathEntry   `yaml:"deaths,omitempty"`
	Attempts []likenAttempt `yaml:"attempts,omitempty"`
}

// The provider blocks that answered one fact: one name for a single value,
// and a list for a set the fact took the union of. A person reads either form
// back the same way.
type providerNames []string

func (p providerNames) MarshalYAML() (any, error) {
	if len(p) == 1 {
		return p[0], nil
	}
	return []string(p), nil
}

func (p *providerNames) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var name string
		if err := node.Decode(&name); err != nil {
			return err
		}
		*p = providerNames{name}
		return nil
	}
	var names []string
	if err := node.Decode(&names); err != nil {
		return err
	}
	*p = names
	return nil
}

// One item as a ledger records it. Provider is which provider answered, and
// Wrote is the hash of the element group the fact left in the .nfo. The next
// run compares the group on disk with that hash, so a group another writer
// changed is a fight and not an overwrite.
type likenItem struct {
	Path string `yaml:"path"`
	// Which provider answered for this item, so a person reads why the file
	// looks the way it does. An art fact writes existing here for a file another
	// tool had already written.
	Provider providerNames `yaml:"provider,omitempty"`
	ID       providerIDs   `yaml:"id,omitempty"`
	Reason   string        `yaml:"reason,omitempty"`
	// Source is where the bytes came from, for a fact that writes a file from
	// a link. The franchise art fetch keys on it: the same link is never read
	// again, and a changed link is.
	Source     string           `yaml:"source,omitempty"`
	Wrote      string           `yaml:"wrote,omitempty"`
	Written    time.Time        `yaml:"written,omitempty"`
	Candidates []likenCandidate `yaml:"candidates,omitempty"`
	// The season mapping a fact asked under when it wrote the file, as
	// seasonShows.signature writes it, and empty for a season it asked as
	// the series. A file written under another mapping is replaced.
	Show string `yaml:"show,omitempty"`
	// The score a rating fact got, which stays when another program takes the
	// rating out of the .nfo file (keptratings.go).
	Rating *titleRating `yaml:"rating,omitempty"`
	// The tagline the tagline fact got, which stays when another program
	// empties the element in the .nfo file (taglinefact.go).
	Tagline string `yaml:"tagline,omitempty"`
}

// One name reads back as the one provider that answered, so a fact that takes
// a single value asks whether that block wrote the item.
func (p providerNames) is(name string) bool {
	return len(p) == 1 && p[0] == name
}

// One candidate and its receipt, which says what matched and what did not, so
// a person chooses without repeating the search.
type likenCandidate struct {
	ID      providerIDs       `yaml:"id"`
	Title   string            `yaml:"title"`
	Year    int               `yaml:"year,omitempty"`
	Receipt map[string]string `yaml:"receipt,omitempty"`
}

// One attempt as a ledger records it. Provider names the provider blocks the
// attempt asked, empty for a fact that asks none, and the scanner lifts it
// into the attempts table.
type likenAttempt struct {
	Path     string        `yaml:"path"`
	At       time.Time     `yaml:"at"`
	Result   string        `yaml:"result"`
	Provider providerNames `yaml:"provider,omitempty"`
	// The Last-Modified time of the dataset file that answered, for a fact that
	// reads a bulk file. The rating.imdb gap reads it to decide whether a newer
	// file is worth a read.
	DatasetModified time.Time `yaml:"datasetModified,omitempty"`
	// Why an attempt failed, in the words of the tool that refused it, for a
	// fact that runs a tool. A person reads the cause beside the title, and
	// the next attempt replaces it.
	Reason string `yaml:"reason,omitempty"`
	// The season mapping the attempt asked under, for a fact that asks about
	// one season or one episode. The walk lifts the attempt only while the
	// season's mapping is the same.
	Show string `yaml:"show,omitempty"`
	// The languages that the attempt has an answer for, found or not, for the
	// dialogue fact. A walk that wants another one opens the gap again.
	Languages []string `yaml:"languages,omitempty"`
	// The version of the tone mapping when a trickplay attempt found its
	// tiles, toneMapping in trickplaytones.go. It is absent on an attempt from
	// before the tone mapping, and on every other fact. The walk opens the gap
	// again for a found attempt of an earlier version on an HDR video.
	ToneMapping int `yaml:"toneMapping,omitempty"`
}

// A fact's file is named for the fact itself, so the one-file-per-
// writer rule is the file name.
func likenLedgerName(fact string) string {
	return fact + ".yaml"
}

// One item's entry out of a fact's ledger, or false where the ledger holds
// none for that path.
func (l *likenLedger) itemAt(path string) (likenItem, bool) {
	for _, item := range l.Items {
		if item.Path == path {
			return item, true
		}
	}
	return likenItem{}, false
}

// Whether the ledger says the fact itself wrote the file of one entry, as
// opposed to finding a file another tool put there.
func (l *likenLedger) wroteItem(path string) bool {
	item, held := l.itemAt(path)
	return held && !item.Written.IsZero() && !item.Provider.is(artProviderExisting)
}

// A folder with no .liken directory reads as an empty ledger and not as an
// error, because the first write to a folder starts from nothing.
func readLikenLedger(folder, fact string) (likenLedger, error) {
	data, err := os.ReadFile(filepath.Join(folder, likenDirectory, likenLedgerName(fact)))
	if errors.Is(err, fs.ErrNotExist) {
		return likenLedger{}, nil
	}
	if err != nil {
		return likenLedger{}, err
	}
	return parseLikenLedger(data, fact)
}

func parseLikenLedger(data []byte, fact string) (likenLedger, error) {
	var ledger likenLedger
	if err := yaml.Unmarshal(data, &ledger); err != nil {
		return likenLedger{}, fmt.Errorf("reading %s: %w", likenLedgerName(fact), err)
	}
	return ledger, nil
}

// The whole file is read, changed, and written again through the update
// door, so a change another cluster made to the same ledger in the meantime
// stays: the door applies this change again to what that writer left. The
// change may run more than once, so it sets what it records rather than
// adding to it, which every note on a ledger does.
//
// A ledger of a fact that names media files also drops what it holds for a
// file that is no longer in the folder. A file that is deleted, or replaced
// by a release with another name, would otherwise leave its entries in the
// ledger for good. The fact is the ledger's one writer and it is writing the
// file now, so this is where the entries can go, for one listing of the
// folder.
func (w *volumeWriter) updateLikenLedger(folder, fact string, change func(*likenLedger)) error {
	held := mediaFilesBeside(folder, fact)
	_, err := w.updateInto(filepath.Join(folder, likenDirectory), likenLedgerName(fact),
		func(current []byte) ([]byte, error) {
			ledger, err := parseLikenLedger(current, fact)
			if err != nil {
				return nil, err
			}
			change(&ledger)
			ledger.dropGone(held)
			return yaml.Marshal(ledger)
		})
	return err
}

// checkLikenLedger answers whether a folder takes a fact's ledger, for a fact
// whose work costs more than a small write. It reads the ledger that is there
// and stages an empty temporary beside it, which are the two steps of an
// update that a folder can refuse.
func (w *volumeWriter) checkLikenLedger(folder, fact string) error {
	if _, err := readLikenLedger(folder, fact); err != nil {
		return err
	}
	directory := filepath.Join(folder, likenDirectory)
	if err := w.makeDirectory(directory); err != nil {
		return err
	}
	temporary := w.temporary(filepath.Join(directory, likenLedgerName(fact)))
	if err := w.stage(temporary, nil); err != nil {
		return err
	}
	return w.removeTemporary(temporary)
}

// The names in a folder, for a fact whose ledger names media files, and nil
// for every other fact. A folder that cannot be listed reads as nil too, so
// a listing that fails drops nothing.
func mediaFilesBeside(folder, fact string) map[string]bool {
	if !namesAMediaFile(fact) {
		return nil
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	held := make(map[string]bool, len(entries))
	for _, entry := range entries {
		held[entry.Name()] = true
	}
	return held
}

// Drops every entry whose path names a file that the folder's listing does
// not hold. An entry for the folder itself, or for a path below the folder,
// stays, because the listing cannot say.
func (l *likenLedger) dropGone(held map[string]bool) {
	if held == nil {
		return
	}
	gone := func(path string) bool {
		return path != "" && path != likenSelfPath && !strings.ContainsRune(path, filepath.Separator) && !held[path]
	}
	l.Attempts = slices.DeleteFunc(l.Attempts, func(entry likenAttempt) bool { return gone(entry.Path) })
	l.Items = slices.DeleteFunc(l.Items, func(entry likenItem) bool { return gone(entry.Path) })
	l.Probes = slices.DeleteFunc(l.Probes, func(entry probedFile) bool { return gone(entry.Path) })
	l.Marks = slices.DeleteFunc(l.Marks, func(entry markEntry) bool { return gone(entry.Path) })
	l.Appearances = slices.DeleteFunc(l.Appearances, func(entry appearancesEntry) bool { return gone(entry.Path) })
	l.Dialogue = slices.DeleteFunc(l.Dialogue, func(entry dialogueEntry) bool { return gone(entry.Path) })
	l.Files = slices.DeleteFunc(l.Files, func(entry arrivalEntry) bool { return gone(entry.Path) })
}

// One path holds one attempt, the latest, so a file grows with the titles
// under a folder and never with the runs over them.
func (l *likenLedger) noteAttempt(attempt likenAttempt) {
	for at, held := range l.Attempts {
		if held.Path == attempt.Path {
			l.Attempts[at] = attempt
			return
		}
	}
	l.Attempts = append(l.Attempts, attempt)
}

// One path holds one answer. A later answer replaces the one before it,
// because the ledger says what the fact last found and not how it got
// there.
func (l *likenLedger) noteItem(item likenItem) {
	for at, held := range l.Items {
		if held.Path == item.Path {
			l.Items[at] = item
			return
		}
	}
	l.Items = append(l.Items, item)
}

// One path holds one record, the latest, so a file that is probed again
// replaces what the ledger held for it.
func (l *likenLedger) noteProbe(file probedFile) {
	for at, held := range l.Probes {
		if held.Path == file.Path {
			l.Probes[at] = file
			return
		}
	}
	l.Probes = append(l.Probes, file)
}
