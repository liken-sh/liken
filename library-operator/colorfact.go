package main

// colorfact.go is the color fact: which films are in black and white (plan
// 112). It measures the trickplay tiles beside each video of a film
// (colormeasure.go) and writes what it found in the ledger. It asks no
// provider and it opens no video. The walk reads the ledger, so no reader of
// the catalog opens a tile.

import (
	"context"
	"path/filepath"
	"time"
)

const (
	// The name of the container that runs this fact.
	colorContainerName = factColor

	// How long the fact works through its gap before it reads the gap again, so
	// a new film doesn't wait for a backlog.
	colorPassTime = 30 * time.Second

	// One sheet is in memory at a time. The worker's own sheets take 35 MB of
	// the process in all, and the largest sheet that the measurement accepts is
	// three times the size of one of those.
	colorMemoryLimit = "128Mi"
)

// What the tiles of one video showed. Tiles is the modified time of the tile
// directory, so tiles that are made again are measured again.
type colorEntry struct {
	Path        string    `yaml:"path"`
	Tiles       int64     `yaml:"tiles"`
	Measurement int       `yaml:"measurement"`
	Pictures    int       `yaml:"pictures"`
	Colorless   int       `yaml:"colorless"`
	At          time.Time `yaml:"at"`
}

// The color block of the spec, on unless the owner turns it off, because the
// fact asks no provider and reads a few megabytes of each film once.
type LibraryColor struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (c LibraryColor) runs() bool { return c.Enabled == nil || *c.Enabled }

// The gap: a film with tiles beside one of its main videos that the fact has
// not answered for, the newest arrival first. Where the walk finds other tiles
// than the ones the ledger names, it takes the attempt out of the rows
// (settlefacts.go), so no condition here compares the two.
func colorGapSQL() string {
	return `SELECT id FROM movies WHERE library = ?1 ` +
		`AND id IN (SELECT item FROM file_items WHERE file_items.library = ?1 ` +
		`AND path IN (SELECT path FROM files WHERE files.library = ?1 AND ` + tiledVideoClause + `)) ` +
		`AND ` + gapClause(factColor, "id", `id NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 `+
		`AND `+attemptFactColumn+` = '`+factColor+`' AND result = '`+attemptFound+`')`) +
		` ORDER BY added DESC, id`
}

const tiledVideoClause = `type = '` + fileTypeVideo + `' AND role = '` + fileRolePrimary + `' ` +
	`AND present = 1 AND trickplay != ''`

// One main video of a film and its tile directory, relative to the root.
type tiledVideo struct {
	path  string
	tiles string
}

func (c *Catalog) tiledVideosOf(ctx context.Context, library, item string) ([]tiledVideo, error) {
	var videos []tiledVideo
	err := c.stream(ctx, `SELECT path, trickplay FROM files WHERE library = ?1 AND `+tiledVideoClause+
		` AND path IN (SELECT path FROM file_items WHERE file_items.library = ?1 AND item = ?2) ORDER BY path`,
		[]any{library, item}, func(cells []any) error {
			if len(cells) < 2 {
				return nil
			}
			var video tiledVideo
			video.path, _ = cells[0].(string)
			video.tiles, _ = cells[1].(string)
			videos = append(videos, video)
			return nil
		})
	return videos, err
}

// One pass over the front of the gap.
func (e *enricher) colorFact(ctx context.Context) error {
	ids, err := e.gaps(ctx, factColor, time.Now().UTC())
	if err != nil {
		return err
	}
	measured := 0
	until := time.Now().Add(colorPassTime)
	for _, id := range ids {
		if ctx.Err() != nil || !time.Now().Before(until) || !e.mayStartTitle() {
			break
		}
		item, held, err := e.catalog.identityItem(ctx, e.library, id)
		if err != nil {
			return err
		}
		if !held || !e.inScope(item.path) {
			continue
		}
		written, err := e.measureFilm(ctx, item)
		if err != nil {
			return err
		}
		if written {
			measured++
		}
	}
	if measured > 0 {
		e.logf("measured the color of %d films", measured)
	}
	return ctx.Err()
}

// One film: a measurement of each of its videos, and one write of the ledger.
// The answer is whether the volume took the write.
// The error is a catalog that didn't answer or a shutdown, and neither records
// an attempt.
func (e *enricher) measureFilm(ctx context.Context, item identityItem) (bool, error) {
	videos, err := e.catalog.tiledVideosOf(ctx, e.library, item.id)
	if err != nil {
		return false, err
	}
	folder := filepath.Join(e.root, item.path)
	attempt := likenAttempt{Path: likenSelfPath, At: time.Now().UTC(), Result: attemptFound}
	// A volume that refuses the ledger keeps no attempt, so each walk opens the
	// film's gap again. The check costs one small file, and the sheets cost 4 MB.
	if err := e.writer.checkLikenLedger(folder, factColor); err != nil {
		return false, e.noteUnwrittenColor(ctx, item, attempt.At, err)
	}
	var entries []colorEntry
	for _, video := range videos {
		entry, err := e.measureVideo(ctx, folder, video)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			e.logf("could not measure the color of %s: %v", e.named(video.path), err)
			attempt.Result, attempt.Reason = attemptError, opaqueError(err, e.root)
			continue
		}
		entries = append(entries, entry)
	}
	e.tallies.add(tallyAttempts, 1, "fact", factColor, "result", attempt.Result)
	if err := e.writer.updateLikenLedger(folder, factColor, func(ledger *likenLedger) {
		ledger.Colors = entries
		ledger.noteAttempt(attempt)
	}); err != nil {
		return false, e.noteUnwrittenColor(ctx, item, attempt.At, err)
	}
	e.writeRows(factColor, folder, true)
	return true, nil
}

// The time of the tiles is read before the sheets, so tiles that are replaced
// during the read are measured again.
func (e *enricher) measureVideo(ctx context.Context, folder string, video tiledVideo) (colorEntry, error) {
	directory := filepath.Join(e.root, video.tiles)
	_, modified, err := statFile(directory)
	if err != nil {
		return colorEntry{}, err
	}
	measured, err := measureColors(ctx, directory)
	if err != nil {
		return colorEntry{}, err
	}
	return colorEntry{
		Path:  relativePath(folder, filepath.Join(e.root, video.path)),
		Tiles: modified, Measurement: colorMeasurement,
		Pictures: measured.pictures, Colorless: measured.colorless, At: time.Now().UTC(),
	}, nil
}

// The attempt of a film whose folder refuses the ledger, straight into the
// catalog, so the film leaves the front of the gap for a day. The next walk
// takes the row out, because the volume holds no such attempt.
func (e *enricher) noteUnwrittenColor(ctx context.Context, item identityItem, at time.Time, refused error) error {
	e.logf("could not write the %s ledger of %s: %v", factColor, e.named(item.path), refused)
	return e.writeAttemptRows(ctx, []attemptRow{{Library: e.library, Item: item.id,
		Fact: factColor, At: at.Unix(), Result: attemptError}})
}

// One entry of the ledger as the walk found it, with the video's path relative
// to the root.
type notedColor struct {
	path  string
	entry colorEntry
}

func (s likenDir) notedColors(entries []colorEntry) []notedColor {
	noted := make([]notedColor, len(entries))
	for at, entry := range entries {
		noted[at] = notedColor{path: relativePath(s.root, filepath.Join(s.dir, entry.Path)), entry: entry}
	}
	return noted
}

// fillColors keeps, for each film, the measurements of the tiles that are on
// the volume now. It returns the films with a video whose tiles have none: the
// tiles are newer than the measurement, or an earlier version made it. The
// settle then drops the film's attempt, so the fact measures the film again.
func (r *walkResult) fillColors() (unmeasured map[string]bool) {
	noted := map[string]colorEntry{}
	for _, color := range r.notedColors {
		noted[color.path] = color.entry
	}
	r.notedColors = nil
	made := map[string]int64{}
	for _, tiles := range filesOfType(r.files, fileTypeTrickplay) {
		made[tiles.Path] = tiles.Modified
	}
	unmeasured = map[string]bool{}
	for _, video := range filesOfType(r.files, fileTypeVideo) {
		if video.Role != fileRolePrimary || video.Trickplay == "" {
			continue
		}
		entry, held := noted[video.Path]
		current := held && entry.Measurement >= colorMeasurement && entry.Tiles == made[video.Trickplay]
		for _, link := range video.Items {
			if !current {
				unmeasured[link.Item] = true
				continue
			}
			if r.pictures == nil {
				r.pictures = map[string][]pictureEvidence{}
			}
			r.pictures[link.Item] = append(r.pictures[link.Item], pictureEvidence{
				pictures: entry.Pictures, colorless: entry.Colorless, seconds: video.DurationMs / 1000})
		}
	}
	return unmeasured
}
