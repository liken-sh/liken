package main

// A fact writes the rows for what it wrote. After a fact writes a folder, it
// reads that folder into rows through the reader the scan uses and writes
// only the columns it owns, so the catalog holds the fact minutes after the
// file does and no reader waits for the next walk. The files stay the truth.
// These rows are the projection the scan makes of them, made sooner, and the
// next walk writes the same values again.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// The reader's view of this library: what the scan's per-folder readers
// take beside the folder. A fact's re-read reads the arrival ledger the way
// the walk does, so the added column it writes back is the ledger's.
func (e *enricher) folderScan() folderScan {
	return folderScan{root: e.root, library: e.library, kind: e.kind, ignore: e.ignore,
		dialogueLanguages: e.dialogueLanguages, subgenres: e.subgenres.list}
}

// The rows of one folder, through the reader the walk uses. A contributor
// fact reads a person's directory; every other fact reads the title folder
// that holds the path it wrote. A container with no catalog, which a test
// builds, reads nothing.
func (e *enricher) rowsOf(fact, folder string) *walkResult {
	if _, person := contributorFactSet[fact]; person {
		result := &walkResult{}
		readContributorFolder(e.root, e.library, folder, result)
		return result
	}
	return readFolder(e.folderScan(), e.titleFolder(folder))
}

var contributorFactSet = map[string]bool{
	factContributorIDs: true, factContributorBiography: true, factContributorHeadshot: true,
	factContributorMerge: true,
}

// The rows one fact owns, written after its ledger. Every fact writes its own
// attempt row. A fact that wrote a file also writes the columns it owns, from
// the folder as it stands now. Where the catalog refuses a write, the run
// goes on, because the files hold the truth and the next walk writes the same
// rows.
func (e *enricher) writeRows(fact, folder string, wrote bool) {
	if e.catalog == nil {
		return
	}
	result := e.rowsOf(fact, folder)
	if result == nil {
		return
	}
	ctx := context.Background()
	if wrote {
		if err := e.writeOwnedRows(ctx, fact, result); err != nil {
			e.logf("could not write the %s rows of %s: %v", fact, e.named(folder), err)
		}
	}
	var attempts []attemptRow
	for _, attempt := range result.attempts {
		if attempt.Fact == fact {
			attempts = append(attempts, attempt)
		}
	}
	if err := e.writeAttemptRows(ctx, attempts); err != nil {
		e.logf("could not write the %s attempt row of %s: %v", fact, e.named(folder), err)
	}
}

func (e *enricher) writeAttemptRows(ctx context.Context, attempts []attemptRow) error {
	if err := e.mark(ctx, &walkResult{attempts: attempts}); err != nil {
		return err
	}
	_, err := e.catalog.UpsertAttempts(ctx, attempts)
	return err
}

// mark says that the volume holds what these rows say, so the sweep of a walk
// that read the title before the fact wrote it keeps them (prune.go). It runs
// before the rows are written: a sweep can come between the two, and a mark
// with no row costs nothing.
func (e *enricher) mark(ctx context.Context, rows *walkResult) error {
	if err := e.catalog.ensureSeen(ctx); err != nil {
		return err
	}
	_, err := e.catalog.markSeen(ctx, markKeys(rows), time.Now().UnixNano())
	return err
}

// Which columns each fact owns, plan 34's table, as the statements that write
// them.
func (e *enricher) writeOwnedRows(ctx context.Context, fact string, result *walkResult) error {
	_, art := artTypes[fact]
	switch {
	case fact == factProbe:
		return e.writeProbeRows(ctx, result)
	case fact == factTrickplay:
		_, err := e.catalog.UpdateFileTrickplay(ctx, filesOfType(result.files, fileTypeVideo))
		return err
	case fact == factArrival:
		return e.writeArrivalRows(ctx, result)
	case fact == factCredits:
		if err := e.writeBodyRows(ctx, result); err != nil {
			return err
		}
		return e.writeCreditRows(ctx, result)
	case fact == factCreditsMove:
		return e.writeCreditRows(ctx, result)
	case fact == factTrailer:
		return e.writeTrailerRows(ctx, result)
	case fact == factMarks:
		// The marks of every video in the folder, as one set per file, so a
		// file whose provider dropped a span drops the row.
		_, err := e.catalog.UpsertMarks(ctx, result.files, result.marks)
		return err
	case fact == factDialogue:
		if err := e.mark(ctx, &walkResult{dialogue: result.dialogue}); err != nil {
			return err
		}
		if _, err := e.catalog.ReplaceDialogue(ctx, result.files, result.dialogue); err != nil {
			return err
		}
		return e.writeDialogueThemes(ctx, result)
	case nfoFactSet[fact] || fact == factAlternateTitles:
		if err := e.writeBodyRows(ctx, result); err != nil {
			return err
		}
		return e.writeThemeRows(ctx, result)
	case fact == factKeywords || fact == factColor:
		return e.writeThemeRows(ctx, result)
	case art:
		return e.writeArtRows(ctx, result)
	case contributorFactSet[fact]:
		if err := e.mark(ctx, &walkResult{contributorAliases: result.contributorAliases}); err != nil {
			return err
		}
		if _, err := e.catalog.UpdateContributorFacts(ctx, result.contributors); err != nil {
			return err
		}
		_, err := e.catalog.UpsertContributorIDs(ctx, result.contributorAliases)
		return err
	}
	return nil
}

var nfoFactSet = map[string]bool{
	factOverview: true, factTagline: true, factCertification: true, factRatingTMDb: true, factRatingIMDb: true,
	factRatingRottenTomatoes: true, factRatingMetacritic: true,
}

func filesOfType(files []fileRow, kind string) []fileRow {
	var held []fileRow
	for _, file := range files {
		if file.Type == kind {
			held = append(held, file)
		}
	}
	return held
}

// The probe owns the stream columns of every video and the duration of the
// items whose .nfo file states no runtime of its own.
func (e *enricher) writeProbeRows(ctx context.Context, result *walkResult) error {
	// The probe reads audio files and text subtitle files as well as video
	// files, so all three take the probed column that closes the gap.
	probed := append(filesOfType(result.files, fileTypeVideo), filesOfType(result.files, fileTypeAudio)...)
	for _, file := range filesOfType(result.files, fileTypeSubtitle) {
		if isTextSubtitle(file.Path) {
			probed = append(probed, file)
		}
	}
	if _, err := e.catalog.UpdateFileStreams(ctx, probed); err != nil {
		return err
	}
	// The stream rows are the probe's too. Without this write, a probed
	// file's streams, with their languages, flags, and event counts, reach
	// the catalog only at the next walk, up to the walk's schedule later.
	if _, err := e.catalog.UpsertStreams(ctx, result.streams); err != nil {
		return err
	}
	var movies, episodes []itemUpdate
	for _, row := range result.movies {
		movies = append(movies, itemUpdate{Library: row.Library, Id: row.Id, Values: []any{row.Duration}})
	}
	for _, row := range result.episodes {
		episodes = append(episodes, itemUpdate{Library: row.Library, Id: row.Id, Values: []any{row.Duration}})
	}
	if _, err := e.catalog.UpdateItemDurations(ctx, "movies", movies); err != nil {
		return err
	}
	if _, err := e.catalog.UpdateItemDurations(ctx, "episodes", episodes); err != nil {
		return err
	}
	// The length of a film is in the score of its themes. A series has none.
	if e.kind != libraryKindMovies {
		return nil
	}
	return e.writeThemeRows(ctx, result)
}

// The arrival fact owns the arrived column of every video and the added
// column of every item the folder holds, because added derives from the
// ledger the fact wrote. A set's added derives from its members at the next
// walk, because the fold that makes a set is the walk's.
func (e *enricher) writeArrivalRows(ctx context.Context, result *walkResult) error {
	if _, err := e.catalog.UpdateFileArrived(ctx, filesOfType(result.files, fileTypeVideo)); err != nil {
		return err
	}
	var titles, episodes []itemUpdate
	for _, row := range result.movies {
		titles = append(titles, itemUpdate{Library: row.Library, Id: row.Id, Values: []any{row.Added}})
	}
	for _, row := range result.series {
		titles = append(titles, itemUpdate{Library: row.Library, Id: row.Id, Values: []any{row.Added}})
	}
	for _, row := range result.episodes {
		episodes = append(episodes, itemUpdate{Library: row.Library, Id: row.Id, Values: []any{row.Added}})
	}
	if _, err := e.catalog.UpdateItemAdded(ctx, itemTable(e.kind), titles); err != nil {
		return err
	}
	_, err := e.catalog.UpdateItemAdded(ctx, "episodes", episodes)
	return err
}

// The nfo phase owns the body and the nfo_facts of the title itself. The one
// nfo fact that edits an episode .nfo file, rating.imdb, writes that
// episode's row itself, so a write to the series .nfo file leaves the episode
// rows as they are.
func (e *enricher) writeBodyRows(ctx context.Context, result *walkResult) error {
	var rows []itemUpdate
	for _, row := range result.movies {
		rows = append(rows, titleBodyUpdate(row.Library, row.Id, row.Body, row.Body.Ratings, row.NFOFacts))
	}
	for _, row := range result.series {
		rows = append(rows, titleBodyUpdate(row.Library, row.Id, row.Body, row.Body.Ratings, row.NFOFacts))
	}
	if _, err := e.catalog.UpdateTitleBodies(ctx, itemTable(e.kind), rows); err != nil {
		return err
	}
	return e.writeGenreRows(ctx, result)
}

// The genres are in the title's body and in rows of their own, which the home
// page's genre strips read. The two are written together, so a title is in
// the strip of a genre as soon as its page names the genre.
func (e *enricher) writeGenreRows(ctx context.Context, result *walkResult) error {
	if err := e.mark(ctx, &walkResult{genres: result.genres}); err != nil {
		return err
	}
	byItem := map[string][]genreRow{}
	for _, row := range result.genres {
		byItem[row.Item] = append(byItem[row.Item], row)
	}
	for _, row := range result.movies {
		if _, err := e.catalog.ReplaceGenres(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	for _, row := range result.series {
		if _, err := e.catalog.ReplaceGenres(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	return nil
}

// The credits fact owns the credits rows of the title, as one set per item.
func (e *enricher) writeCreditRows(ctx context.Context, result *walkResult) error {
	if err := e.mark(ctx, &walkResult{credits: result.credits}); err != nil {
		return err
	}
	byItem := map[string][]creditRow{}
	for _, row := range result.credits {
		byItem[row.Item] = append(byItem[row.Item], row)
	}
	for _, row := range result.movies {
		if _, err := e.catalog.ReplaceCredits(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	for _, row := range result.series {
		if _, err := e.catalog.ReplaceCredits(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	return nil
}

// The trailer fact owns the trailers rows of the title, as one set per item,
// the way the credits fact owns its own.
func (e *enricher) writeTrailerRows(ctx context.Context, result *walkResult) error {
	if err := e.mark(ctx, &walkResult{trailers: result.trailers}); err != nil {
		return err
	}
	byItem := map[string][]trailerRow{}
	for _, row := range result.trailers {
		byItem[row.Item] = append(byItem[row.Item], row)
	}
	for _, row := range result.movies {
		if _, err := e.catalog.ReplaceTrailers(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	for _, row := range result.series {
		if _, err := e.catalog.ReplaceTrailers(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	return nil
}

// The themes of the title itself, as one set. The plot, the tagline, the
// genres, the votes, the keywords, and the length of a film are all in its
// score, so every fact that writes one of them writes the themes too.
func (e *enricher) writeThemeRows(ctx context.Context, result *walkResult) error {
	if err := e.mark(ctx, &walkResult{themes: result.themes}); err != nil {
		return err
	}
	byItem := map[string][]themeRow{}
	for _, row := range result.themes {
		byItem[row.Item] = append(byItem[row.Item], row)
	}
	for _, row := range result.movies {
		if _, err := e.catalog.ReplaceThemes(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	for _, row := range result.series {
		if _, err := e.catalog.ReplaceThemes(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	return nil
}

// The themes that the words of a folder's videos are part of the score of: the
// title's, and each episode's, which has words of its own.
func (e *enricher) writeDialogueThemes(ctx context.Context, result *walkResult) error {
	if err := e.writeThemeRows(ctx, result); err != nil {
		return err
	}
	byItem := map[string][]themeRow{}
	for _, row := range result.themes {
		byItem[row.Item] = append(byItem[row.Item], row)
	}
	for _, row := range result.episodes {
		if _, err := e.catalog.ReplaceThemes(ctx, row.Library, row.Id, byItem[row.Id]); err != nil {
			return err
		}
	}
	return nil
}

// The art phase owns the image files' own rows and links, and the art columns
// of every item the folder holds: a title's poster changes the title's art,
// and a season poster or an episode thumbnail changes an episode's.
func (e *enricher) writeArtRows(ctx context.Context, result *walkResult) error {
	images := filesOfType(result.files, fileTypeImage)
	if err := e.mark(ctx, &walkResult{files: images}); err != nil {
		return err
	}
	if _, err := e.catalog.UpsertFiles(ctx, images); err != nil {
		return err
	}
	if _, err := e.catalog.UpsertFileItems(ctx, images); err != nil {
		return err
	}
	var titles, episodes []itemUpdate
	for _, row := range result.movies {
		titles = append(titles, artUpdate(row.Library, row.Id, row.Art, row.Arts))
	}
	for _, row := range result.series {
		titles = append(titles, artUpdate(row.Library, row.Id, row.Art, row.Arts))
	}
	for _, row := range result.episodes {
		episodes = append(episodes, artUpdate(row.Library, row.Id, row.Art, row.Arts))
	}
	if _, err := e.catalog.UpdateItemArt(ctx, itemTable(e.kind), titles); err != nil {
		return err
	}
	_, err := e.catalog.UpdateItemArt(ctx, "episodes", episodes)
	return err
}

// The person's row and ids, written the moment the credits fact creates the
// entry, so the contributors phase in the same run finds the person in its
// gap. The row lands only where none exists. The contributors phase owns its
// columns from then on.
func (e *enricher) writePersonRows(directory string) {
	if e.catalog == nil {
		return
	}
	result := &walkResult{}
	readContributorFolder(e.root, e.library, filepath.Join(e.root, directory), result)
	ctx := context.Background()
	if err := e.mark(ctx, &walkResult{contributors: result.contributors, contributorAliases: result.contributorAliases}); err != nil {
		e.logf("could not mark the row of %s: %v", entryNamed(directory), err)
		return
	}
	if _, err := e.catalog.InsertContributors(ctx, result.contributors); err != nil {
		e.logf("could not write the row of %s: %v", entryNamed(directory), err)
		return
	}
	if _, err := e.catalog.UpsertContributorIDs(ctx, result.contributorAliases); err != nil {
		e.logf("could not write the ids of %s: %v", entryNamed(directory), err)
	}
}

// The identity fact rescans its folder rather than updating a column, because
// the id it wrote is the key of every other row of the title. The scan's own
// single-folder path reads the rows, writes them, and prunes the rows under
// the old key.
func (e *enricher) rescanTitle(folder string) {
	if e.catalog == nil {
		return
	}
	title := e.titleFolder(folder)
	if _, _, _, err := rescanFolder(context.Background(), e.catalog, e.folderScan(), title); err != nil {
		e.logf("could not rescan %s after its identity: %v", e.named(folder), err)
	}
}

// The title or series folder that holds a path on the volume, which is the
// folder the walk reads as one unit, and whether one was found. A series
// folder is a child of the root. A movie folder is the first level down that
// is a title folder, no deeper than the walk's grouping cap. A level that
// left the volume is that folder, because a rescan of it takes its rows.
func titleFolderOf(root, kind, absolute string) (string, bool) {
	relative := relativePath(root, absolute)
	// The guard names the climb itself and not every name that opens with
	// two dots, so a title such as "...And Then the Sea (1979)" is a
	// title folder and never a path that left the root.
	if relative == absolute || relative == "." ||
		relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	parts := splitPath(relative)
	if len(parts) == 0 {
		return "", false
	}
	if kind == libraryKindSeries {
		return path.Join(root, parts[0]), true
	}
	folder := root
	for depth, part := range parts {
		if depth > movieGroupingDepth {
			return "", false
		}
		folder = path.Join(folder, part)
		info, err := os.Stat(folder)
		if errors.Is(err, fs.ErrNotExist) {
			return folder, true
		}
		if err != nil || !info.IsDir() {
			return "", false
		}
		if isMovieTitleFolder(folder) {
			return folder, true
		}
	}
	return "", false
}

// The folder a fact reads after its write: the title folder that holds the
// path, or the path itself where no title folder holds it, so a fact always
// reads what it was given.
func (e *enricher) titleFolder(absolute string) string {
	if folder, held := titleFolderOf(e.root, e.kind, absolute); held {
		return folder
	}
	return absolute
}
