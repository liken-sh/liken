package main

// scanwrite.go writes a walk's rows to the catalog. The scanner is the one
// writer of its agent's catalog. It upserts every row a walk read, and a
// separate mark-and-sweep pass in prune.go removes the rows a walk did not
// reach.

import "context"

// scanFlushBatch bounds how many items the streaming full walk buffers before it
// writes them, so the walk holds one batch and never the whole library. It is a
// var so a test drives several flushes over a small set, the way pruneBatch
// bounds the prune.
var scanFlushBatch = 512

// flushWalk writes a buffer of walked rows to the catalog and marks their keys
// with the walk's epoch. Both the streaming full walk and a webhook rescan write
// a folder through it. The marks go first, because the sweep of a walk beside a
// rescan can run between the two (prune.go).
func flushWalk(ctx context.Context, catalog *Catalog, result *walkResult, epoch int64) error {
	if _, err := catalog.markSeen(ctx, markKeys(result), epoch); err != nil {
		return err
	}
	return upsertWalk(ctx, catalog, result)
}

// upsertWalk writes every row a walk produced: the items, the files and their
// item links, the aliases, and the attempts read out of the .liken files.
func upsertWalk(ctx context.Context, catalog *Catalog, result *walkResult) error {
	steps := []func() (int, error){
		func() (int, error) { return catalog.UpsertMovies(ctx, result.movies) },
		func() (int, error) { return catalog.UpsertSets(ctx, result.sets) },
		func() (int, error) { return catalog.UpsertSeries(ctx, result.series) },
		func() (int, error) { return catalog.UpsertEpisodes(ctx, result.episodes) },
		func() (int, error) { return catalog.UpsertFiles(ctx, result.files) },
		func() (int, error) { return catalog.UpsertStreams(ctx, result.streams) },
		func() (int, error) { return catalog.UpsertMarks(ctx, result.files, result.marks) },
		func() (int, error) { return catalog.UpsertDialogue(ctx, result.dialogue) },
		func() (int, error) { return catalog.UpsertFileItems(ctx, result.files) },
		func() (int, error) { return catalog.UpsertAliases(ctx, result.aliases) },
		func() (int, error) { return catalog.UpsertAttempts(ctx, result.attempts) },
		func() (int, error) { return catalog.UpsertContributors(ctx, result.contributors) },
		func() (int, error) {
			return catalog.UpsertContributorIDs(ctx, result.contributorAliases)
		},
		func() (int, error) { return catalog.UpsertContributorMerges(ctx, result.contributorMerges) },
		func() (int, error) { return catalog.UpsertCredits(ctx, result.credits) },
		func() (int, error) { return catalog.UpsertTrailers(ctx, result.trailers) },
		func() (int, error) { return catalog.UpsertGenres(ctx, result.genres) },
		func() (int, error) { return catalog.UpsertThemes(ctx, result.themes) },
		func() (int, error) { return catalog.UpsertFranchises(ctx, result.franchises) },
		func() (int, error) {
			return catalog.UpsertFranchiseMembers(ctx, result.franchiseMembers)
		},
		func() (int, error) { return catalog.UpsertFranchiseRuns(ctx, result.franchiseRuns) },
	}
	for _, step := range steps {
		if _, err := step(); err != nil {
			return err
		}
	}
	return nil
}
