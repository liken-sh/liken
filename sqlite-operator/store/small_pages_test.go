//go:build smallpages

package store

const testPage = 1024

// The seed 6 has the fault that seed 10 has with large pages: half a checkpoint, a lost block,
// and no checksum hide the last edit of a row.
const firstBrokenLog = 7
