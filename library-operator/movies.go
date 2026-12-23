package main

// movies.go reads one folder per title into item, file, and alias rows. A
// movies volume holds title folders at its root or under grouping folders, as
// the lab's volume groups by genre, so the walk steps through a grouping
// folder until it reaches a title folder or the depth cap.
//
// It reads every file a title folder holds, and the extras folders beside the
// feature, and not the video files alone. files.go classifies each one.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// walkMovies reads a whole movies root into one walkResult by collecting the
// folder stream. The tests and a small library use this whole-root read. It
// keeps no arrival ledger, so a walk of a checked-in tree writes nothing into
// it.
func walkMovies(root, library string, ignore ignoreSet) *walkResult {
	scan := folderScan{root: root, library: library, kind: libraryKindMovies, ignore: ignore}
	return collectFolders(walkTree(context.Background(), root, movieFolderRule(scan)))
}

// movieGroupingDepth bounds how deep the walk descends through grouping
// folders. A volume that groups by genre and then by studio nests a title
// two levels down, so the cap leaves room for that and more, and it stops a
// deep or looping tree from running the walk away.
const movieGroupingDepth = 8

// movieFolderRule is what the pool in walk.go needs to walk a movies volume. A
// directory that holds a movie.nfo or a video file is a title folder. A
// directory with neither is a grouping folder to descend into, down to the
// depth cap.
func movieFolderRule(scan folderScan) folderRule {
	return folderRule{
		isTitle: isMovieTitleFolder,
		scan: func(dir string, result *walkResult) {
			scanMovieFolder(scan, dir, result)
		},
		ignore:    scan.ignore,
		maxDepth:  movieGroupingDepth,
		subgenres: scan.subgenres,
	}
}

// isMovieTitleFolder reports whether a directory is a title folder: it holds a
// movie.nfo or a video file. A directory with neither is a grouping folder the
// walk steps through.
func isMovieTitleFolder(dir string) bool {
	if exists, err := fileExists(filepath.Join(dir, "movie.nfo")); err == nil && exists {
		return true
	}
	videos, err := listVideoFiles(dir)
	return err == nil && len(videos) > 0
}

// scanMovieFolder reads one title folder into the result: a movie row, a file
// row per video file, a genre row per genre, and the alias rows. The identity
// comes from movie.nfo where the folder holds one, and from the folder name
// where it does not. A folder that yields neither an .nfo file nor a year is
// counted unidentified and cataloged by its folder name, so it is still
// browsable and the count is accurate. The added column is the arrival of the
// folder's first video, the one movie.nfo describes.
func scanMovieFolder(scan folderScan, dir string, result *walkResult) {
	root, library := scan.root, scan.library
	name := filepath.Base(dir)
	meta, identified, err := movieIdentity(dir, name)
	// A folder whose .nfo file could not be read has no identity this
	// pass, so it writes no row. A row written from the name alone would
	// carry a different id from the one the catalog holds. The walk is
	// already marked incomplete, so the rows the catalog holds stand.
	if err != nil {
		result.noteReadError(err)
		return
	}

	title := meta.Title
	if !identified {
		title = name
	}

	key := folderKey(name)
	id := itemID(scopeMovie, meta.ProviderIDs, key)
	relativeDir := relativePath(root, dir)
	primaryArt, allArt, err := discoverArt(root, dir)
	result.noteReadError(err)

	body := meta.Body
	body.ProviderIDs = meta.ProviderIDs

	files, err := listVideoFiles(dir)
	result.noteReadError(err)
	arrivals, err := folderArrivals(dir, files)
	result.noteReadError(err)
	ledgers := newProbeLedgers(libraryKindMovies)
	probes, err := ledgers.of(dir)
	result.noteReadError(err)
	var added int64
	if len(files) > 0 {
		added = arrivals[files[0]].added
	}

	movie := len(result.movies)
	result.movies = append(result.movies, movieRow{
		Id:       id,
		Library:  library,
		Kind:     libraryKindMovies,
		Path:     relativeDir,
		Title:    title,
		SortKey:  sortKey(title),
		Slug:     slug(title, meta.Year),
		Released: meta.Released,
		Added:    added,
		Art:      primaryArt,
		Arts:     allArt,
		Duration: meta.Duration,
		Body:     body,
		SetID:    meta.SetID,
		NFOFacts: meta.NFOFacts,
	})
	result.genres = append(result.genres, genreRows(library, id, body.Genres)...)
	result.themeSubjects = append(result.themeSubjects, meta.themeSubject(library, id, title))

	videos := map[string]bool{}
	for i, video := range files {
		videos[video] = true
		stream, err := movieFileStream(dir, video, i, meta.Stream)
		result.noteReadError(err)
		if err != nil {
			continue
		}
		row, err := movieFileRow(root, dir, video, library, id, stream, arrivals[video].arrived)
		result.noteReadError(err)
		if err != nil {
			continue
		}
		result.streams = append(result.streams, probes.fill(&row, video, filepath.Join(dir, video), result.fileIdentities())...)
		result.files = append(result.files, row)
	}

	scanMovieFiles(root, dir, library, id, videos, ledgers, result)

	result.aliases = append(result.aliases, aliasRowsForItem(library, scopeMovie, meta.ProviderIDs, key, id)...)
	alternates := readLikenDir(likenDir{root: root, dir: dir, library: library, item: id,
		emptyNFO: meta.NFOFacts == "" && nfoHoldsNoFact(filepath.Join(dir, movieNFOName)),
		unnamed:  len(meta.ProviderIDs) == 0, dialogueLanguages: scan.dialogueLanguages}, result)
	result.movies[movie].Body.AlternateTitles = alternatesOf(alternates, title)
	if scan.sweep {
		result.swept = result.swept.add(scan.sweepTitle(dir, time.Now()))
	}
	result.titles++
	if !identified {
		result.unidentified++
		result.unidentifiedNames = append(result.unidentifiedNames, relativeDir)
	}
}

// movieIdentity reads a folder's identity. A readable movie.nfo with a title
// is the identity, and the folder is identified. A folder with no usable
// .nfo file falls back to the name parse. It is identified only when the
// name yields a year or a provider id, because that shows the parse read a
// real release and not an arbitrary folder. A name's provider ids fill what
// the .nfo file left out, so a person confirms a candidate by naming the
// folder in Jellyfin's form. A missing .nfo file falls through to the name
// parse. An .nfo file that the scanner cannot read is an error, because the
// fall-through would make a different id and sweep the title's own rows.
func movieIdentity(dir, name string) (movieMeta, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "movie.nfo"))
	switch {
	case err == nil:
		if meta, err := parseMovieNFO(data); err == nil && meta.Title != "" {
			meta.ProviderIDs = mergeProviderIDs(meta.ProviderIDs, parseProviderIDs(name))
			return meta, true, nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		return movieMeta{}, false, err
	}
	title, year := parseReleaseName(name)
	if title == "" {
		title = name
	}
	ids := parseProviderIDs(name)
	return movieMeta{
		Title: title, Year: year, Released: releasedFromYear(year), ProviderIDs: ids,
	}, year > 0 || len(ids) > 0, nil
}

// releasedFromYear renders a year as the released column, or leaves it empty
// where there is no year.
func releasedFromYear(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year)
}

// movie.nfo describes the first video of a title folder, and the .nfo file
// beside a file describes every other video. That is the same division the
// probe writes them under.
func movieFileStream(dir, file string, index int, folder streamInfo) (*streamInfo, error) {
	if index == 0 {
		if folder.present() {
			return &folder, nil
		}
		return nil, nil
	}
	return streamBeside(dir, file)
}

// movieFileRow reads one video file into a file row linked to its movie. The
// technical attributes come from the .nfo file's streamdetails where one was
// present, and from the file name where none was.
func movieFileRow(root, dir, file, library, itemID string, stream *streamInfo, arrived int64) (fileRow, error) {
	container, videoCodec, audioCodec, width, height, durationMs := fileAttributes(file, stream)
	absolute := filepath.Join(dir, file)
	size, modified, err := statFile(absolute)
	if err != nil {
		return fileRow{}, err
	}
	class := classifyFile(file, filePlace{kind: libraryKindMovies})
	return fileRow{
		Path:       relativePath(root, absolute),
		Library:    library,
		Container:  container,
		VideoCodec: videoCodec,
		AudioCodec: audioCodec,
		Width:      width,
		Height:     height,
		SizeBytes:  size,
		DurationMs: durationMs,
		Trickplay:  trickplayFor(root, dir, file),
		Present:    true,
		Type:       class.Type,
		Role:       class.Role,
		Modified:   modified,
		Arrived:    arrived,
		Items:      wholeItems(itemID),
	}, nil
}

// scanMovieFiles reads the rest of a movie title folder: the .nfo file, the
// art, the subtitles, the trickplay directory, and the extras folders beside
// the feature. Every one of them links to the movie.
func scanMovieFiles(root, dir, library, itemID string, videos map[string]bool, ledgers *probeLedgers, result *walkResult) {
	probes, err := ledgers.of(dir)
	result.noteReadError(err)
	rows, streams, subdirectories, err := folderFiles{
		root:       root,
		dir:        dir,
		library:    library,
		place:      filePlace{kind: libraryKindMovies},
		item:       constantItem(itemID),
		held:       videos,
		probes:     probes,
		identities: result.fileIdentities(),
	}.read()
	result.noteReadError(err)
	result.files = append(result.files, rows...)
	result.streams = append(result.streams, streams...)

	for _, name := range subdirectories {
		extras := extrasFolderName(name)
		if extras == "" {
			continue
		}
		child := filepath.Join(dir, name)
		probes, err := ledgers.of(child)
		result.noteReadError(err)
		rows, streams, _, err := folderFiles{
			root:       root,
			dir:        child,
			library:    library,
			place:      filePlace{kind: libraryKindMovies, extras: extras},
			item:       constantItem(itemID),
			probes:     probes,
			identities: result.fileIdentities(),
		}.read()
		result.noteReadError(err)
		result.files = append(result.files, rows...)
		result.streams = append(result.streams, streams...)
	}
}
