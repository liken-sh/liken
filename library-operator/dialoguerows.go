package main

// dialoguerows.go holds the dialogue table: one row per video and language
// that has the words spoken in it as text on the volume (plan 111). The row
// names the text file and holds none of its text, the way an item's art
// column names an image. The walk writes every row from what the volume
// holds: the subtitle files beside a video, and the files that the dialogue
// fact extracted from inside one.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Where the text of a row came from.
const (
	dialogueFromSidecar = "sidecar"
	dialogueFromTrack   = "track"
)

// One text of one video. Text is the file's path relative to the library
// root, and Modified is that file's own modified time, so a reader that keeps
// an index of the text reads the file again when the value changes.
type dialogueRow struct {
	Library  string
	Path     string
	Language string
	Text     string
	Source   string
	Modified int64
}

type dialogueKey struct {
	Path     string
	Language string
}

// One text the dialogue fact's ledger names, as the walk found it. The
// modified time is the one the ledger holds, and found is the file's own, for
// a text the fact extracted. It is zero where that file is gone.
type notedText struct {
	path     string
	language string
	text     string
	source   string
	modified int64
	found    int64
	at       time.Time
	evidence dialogueEvidence
}

// The texts one folder's ledger names. One listing of the directory that
// holds the extracted ones gives the modified time of each.
func (s likenDir) notedTexts(entries []dialogueEntry) []notedText {
	texts := make([]notedText, 0, len(entries))
	var extracted map[string]int64
	for _, entry := range entries {
		absolute := filepath.Join(s.dir, entry.Text)
		text := notedText{path: s.itemOf(factDialogue, entry.Path), language: entry.Language,
			text: relativePath(s.root, absolute), source: entry.Source, modified: entry.Modified,
			at: entry.At, evidence: entry.Evidence}
		if entry.Source == dialogueFromTrack && isExtractedDialogue(entry.Text) {
			if extracted == nil {
				extracted = s.extractedTimes()
			}
			text.found = extracted[filepath.Base(absolute)]
		}
		texts = append(texts, text)
	}
	return texts
}

// Whether an answer says nothing of a language that this cluster looks for. A
// failed read waits its own window.
func (s likenDir) unansweredLanguage(attempt likenAttempt) bool {
	return (attempt.Result == attemptFound || attempt.Result == attemptNothing) &&
		slices.ContainsFunc(s.dialogueLanguages, func(tag string) bool { return !slices.Contains(attempt.Languages, tag) })
}

// The modified time of each extracted text, and nothing for a directory that
// does not list or that a symbolic link leads to. The caller then reads the
// texts as gone.
func (s likenDir) extractedTimes() map[string]int64 {
	times := map[string]int64{}
	directory := filepath.Join(likenDirectory, dialogueDirectory)
	if refuseLinkBelow(s.dir, directory) != nil {
		return times
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, directory))
	if err != nil {
		return times
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			times[entry.Name()] = info.ModTime().Unix()
		}
	}
	return times
}

// fillDialogue makes the rows of a folder's videos: a subtitle file beside a
// video, and for a language with none, the text the fact extracted. A person
// chose the file beside the video, or a tool that knows this release did, so
// it comes first. A text extracted from an earlier file at the path makes no
// row.
//
// It hands the evidence in the words of each text to the theme score of the
// items that the video holds.
//
// It returns the videos whose ledger does not match the rows: a subtitle file
// that arrived, changed, or left since the fact read it, an extracted text
// that is gone, and a count made with an earlier vocabulary. A count that a
// newer operator made stands, or two clusters on one volume would count the
// words in turn. The settle then drops the video's attempt, so the fact reads
// the video again.
func (r *walkResult) fillDialogue(identities fileIdentities) map[string]bool {
	texts := r.dialogueTexts
	r.dialogueTexts = nil
	r.dialogue = sidecarTexts(r.files)
	noted := map[dialogueKey]notedText{}
	for _, text := range texts {
		noted[dialogueKey{Path: text.path, Language: text.language}] = text
	}
	unread := map[string]bool{}
	held := map[dialogueKey]bool{}
	evidence := map[string][]dialogueEvidence{}
	count := func(text notedText) {
		evidence[text.path] = append(evidence[text.path], text.evidence)
		if text.evidence.Vocabulary < themeVocabularyVersion {
			unread[text.path] = true
		}
	}
	for _, row := range r.dialogue {
		key := dialogueKey{Path: row.Path, Language: row.Language}
		held[key] = true
		text := noted[key]
		if text.text != row.Text || text.modified != row.Modified {
			unread[row.Path] = true
		}
		if text.text == row.Text {
			count(text)
		}
	}
	libraries := map[string]string{}
	for _, file := range filesOfType(r.files, fileTypeVideo) {
		libraries[file.Path] = file.Library
	}
	for _, text := range texts {
		library, present := libraries[text.path]
		if !present || held[dialogueKey{Path: text.path, Language: text.language}] ||
			text.at.Unix() < identities[text.path].earlier {
			continue
		}
		if text.found == 0 || text.modified != text.found {
			unread[text.path] = true
		}
		if text.found > 0 {
			count(text)
			r.dialogue = append(r.dialogue, dialogueRow{Library: library, Path: text.path, Language: text.language,
				Text: text.text, Source: dialogueFromTrack, Modified: text.found})
		}
	}
	r.fillThemeDialogue(evidence)
	return unread
}

// fillThemeDialogue gives each item the evidence of every text of its videos.
func (r *walkResult) fillThemeDialogue(evidence map[string][]dialogueEvidence) {
	ofItem := map[string][]dialogueEvidence{}
	for _, file := range filesOfType(r.files, fileTypeVideo) {
		if file.Role != fileRolePrimary {
			continue
		}
		for _, link := range file.Items {
			ofItem[link.Item] = append(ofItem[link.Item], evidence[file.Path]...)
		}
	}
	for at := range r.themeSubjects {
		r.themeSubjects[at].dialogue = ofItem[r.themeSubjects[at].item]
	}
}

// The one subtitle file beside each main video for each language that has
// one: the full track before the one for the hearing impaired, which adds
// sounds to the words. A forced track holds only the lines in another
// language, and a commentary is not the film's dialogue, so neither one is
// the text of a video.
//
// Only a SubRip file is one, because its reader is a screen, which reads that
// one format.
func sidecarTexts(files []fileRow) []dialogueRow {
	videos := map[string][]string{}
	for _, file := range files {
		if file.Type == fileTypeVideo && file.Role == fileRolePrimary {
			dir := filepath.Dir(file.Path)
			videos[dir] = append(videos[dir], file.Path)
		}
	}
	chosen := map[dialogueKey]fileRow{}
	for _, file := range files {
		if !isSidecarText(file) {
			continue
		}
		video, held := videoOfSidecar(videos[filepath.Dir(file.Path)], file.Path)
		if !held {
			continue
		}
		key := dialogueKey{Path: video, Language: canonicalLanguage(file.Language)}
		other, taken := chosen[key]
		if !taken || betterSidecar(file, other) {
			chosen[key] = file
		}
	}
	rows := make([]dialogueRow, 0, len(chosen))
	for key, file := range chosen {
		rows = append(rows, dialogueRow{Library: file.Library, Path: key.Path, Language: key.Language,
			Text: file.Path, Source: dialogueFromSidecar, Modified: file.Modified})
	}
	slices.SortFunc(rows, func(a, b dialogueRow) int {
		return strings.Compare(a.Path+linkKeySeparator+a.Language, b.Path+linkKeySeparator+b.Language)
	})
	return rows
}

func isSidecarText(file fileRow) bool {
	name := strings.ToLower(filepath.Base(file.Path))
	return file.Type == fileTypeSubtitle && file.Role != fileRoleForced &&
		filepath.Ext(name) == ".srt" && !strings.Contains(name, commentaryWord)
}

// The least path breaks a tie, so two walks choose the same file.
func betterSidecar(file, other fileRow) bool {
	if (file.Role == fileRoleFull) != (other.Role == fileRoleFull) {
		return file.Role == fileRoleFull
	}
	return file.Path < other.Path
}

// The video a subtitle file is named for: the one whose name without its
// extension the file's name starts with. Two videos can both match, as
// Quiet Harbor.mkv and Quiet Harbor.Extended.mkv do for
// Quiet Harbor.Extended.en.srt, and the longer name is then the one it means.
func videoOfSidecar(videos []string, sidecar string) (string, bool) {
	name := stripAnyExtension(sidecar)
	best := ""
	for _, video := range videos {
		base := stripAnyExtension(video)
		if (name == base || strings.HasPrefix(name, base+".")) && len(base) >= len(stripAnyExtension(best)) {
			best = video
		}
	}
	return best, best != ""
}

// UpsertDialogue writes the texts that a walk read. It removes none, because
// the dialogue fact can write a text beside the walk, after the walk read the
// folder. The sweep removes the texts that left the volume.
func (c *Catalog) UpsertDialogue(ctx context.Context, rows []dialogueRow) (int, error) {
	return c.apply(ctx, dialogueUpserts(rows))
}

// ReplaceDialogue writes the texts of every video among the files as one set
// per video, so a text that the fact withdrew leaves the table with it.
func (c *Catalog) ReplaceDialogue(ctx context.Context, files []fileRow, rows []dialogueRow) (int, error) {
	languages := map[streamFile][]any{}
	for _, row := range rows {
		file := streamFile{library: row.Library, path: row.Path}
		languages[file] = append(languages[file], row.Language)
	}
	statements := []statement{}
	for _, file := range filesOfType(files, fileTypeVideo) {
		kept := languages[streamFile{library: file.Library, path: file.Path}]
		statements = append(statements, statement{
			sql: `DELETE FROM dialogue WHERE library = ? AND path = ? AND language NOT IN (` +
				strings.TrimSuffix(strings.Repeat("?,", len(kept)), ",") + `)`,
			params: append([]any{file.Library, file.Path}, kept...),
		})
	}
	return c.apply(ctx, append(statements, dialogueUpserts(rows)...))
}

// A row that already holds these values takes no write, because a write of the
// same values still goes to every machine that has a copy.
func dialogueUpserts(rows []dialogueRow) []statement {
	statements := make([]statement, 0, len(rows))
	for _, row := range rows {
		statements = append(statements, statement{
			sql: `INSERT INTO dialogue (library, path, language, text, source, modified) VALUES (?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, path, language) DO UPDATE SET ` +
				`text = excluded.text, source = excluded.source, modified = excluded.modified ` +
				`WHERE text != excluded.text OR source != excluded.source OR modified != excluded.modified`,
			params: []any{row.Library, row.Path, row.Language, row.Text, row.Source, row.Modified},
		})
	}
	return statements
}

// DeleteDialogue removes dialogue rows by their whole primary key.
func (c *Catalog) DeleteDialogue(ctx context.Context, library string, keys []dialogueKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM dialogue WHERE library = ? AND path = ? AND language = ?`,
			params: []any{library, key.Path, key.Language},
		}
	}
	return c.apply(ctx, statements)
}

// DeleteDialogueOfFiles removes every text of each file the sweep found, so a
// row never outlives the video it belongs to.
func (c *Catalog) DeleteDialogueOfFiles(ctx context.Context, library string, paths []string) (int, error) {
	statements := make([]statement, len(paths))
	for i, path := range paths {
		statements[i] = statement{
			sql:    `DELETE FROM dialogue WHERE library = ? AND path = ?`,
			params: []any{library, path},
		}
	}
	return c.apply(ctx, statements)
}

// One bounded batch of one library's dialogue keys, with the two key columns
// joined the way every sweep of a composite key joins them.
func librarySweepDialogueSQL() string {
	return `SELECT path || char(31) || language FROM dialogue WHERE library = ? LIMIT ?`
}

func dialogueSeenKey(row dialogueRow) string {
	return row.Path + linkKeySeparator + row.Language
}

// The texts this library holds that the current epoch did not mark, one
// bounded batch.
func dialoguePruneSQL() string {
	return `SELECT path || char(31) || language FROM dialogue` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenDialogue, `path || char(31) || language`) +
		` LIMIT ?`
}

// The same for the videos of one folder, which a rescan sweeps.
func scopedDialoguePruneSQL() string {
	return `SELECT path || char(31) || language FROM dialogue` +
		` WHERE library = ? AND ` + pathScopeClause("path") +
		` AND ` + unmarkedClause(seenDialogue, `path || char(31) || language`) +
		` LIMIT ?`
}

func scopedDialoguePruneParams(library, folder string, epoch int64) []any {
	return append(append([]any{library}, pathScopeParams(folder)...), epoch, pruneBatch)
}

func dialogueKeys(keys []string) []dialogueKey {
	out := make([]dialogueKey, len(keys))
	for i, key := range keys {
		path, language, _ := strings.Cut(key, linkKeySeparator)
		out[i] = dialogueKey{Path: path, Language: language}
	}
	return out
}

// The subtitle files beside one video that are its text, by language, as the
// walk chose them.
func (c *Catalog) sidecarsOf(ctx context.Context, library, path string) ([]dialogueRow, error) {
	var rows []dialogueRow
	err := c.stream(ctx, `SELECT language, text FROM dialogue WHERE library = ? AND path = ? AND source = '`+
		dialogueFromSidecar+`' ORDER BY language`, []any{library, path}, func(cells []any) error {
		if len(cells) < 2 {
			return nil
		}
		row := dialogueRow{Library: library, Path: path, Source: dialogueFromSidecar}
		row.Language, _ = cells[0].(string)
		row.Text, _ = cells[1].(string)
		rows = append(rows, row)
		return nil
	})
	return rows, err
}
