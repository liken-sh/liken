package main

// trickplaytones.go says which videos need tiles with mapped tones, and which
// of their tiles were made without them. An HDR video stores its picture on a
// curve that covers a far wider range of brightness than a JPEG does, so a
// tile that keeps the values as they are looks gray and has little color. The
// worker has the filters (trickplay/src/tones.rs), and plan 113 has the
// comparison with other filters and with the player's own renderer.

// The version of the tone mapping, which the worker writes in the attempt of
// each video that has tiles. A found attempt of a lower version on an HDR
// video opens the trickplay gap again. So a change to the filters that a
// person can see raises this number, and the tiles of every HDR video are
// made once more. VERSION in trickplay/src/tones.rs is the same number.
const toneMapping = 1

// Whether the tiles of this stream need their tones mapped. The probe's record
// decides.
//
// A stream with no transfer function in its record is not one of them, because
// nothing says that it is HDR. The exception is Dolby Vision with more than 8
// bits and no transfer function, which is how profile 5 is tagged. A Dolby
// Vision stream with an HDR10 or an HLG base layer has that layer's transfer
// function, and one with an SDR base layer has an SDR one, so each is treated
// as its base layer.
func (s probedStream) hdr() bool {
	return s.Color.Transfer == transferPQ || s.Color.Transfer == transferHLG ||
		(s.DolbyVision && s.Color.Transfer == "" && s.Depth > 8)
}

// Whether the tiles of a file need their tones mapped. The tiles are made from
// the video stream with the most pixels, and from the first of two equal ones.
func (p probedFile) hdrTiles() bool {
	hdr, pixels := false, 0
	for _, stream := range p.Streams {
		if stream.Kind == fileTypeVideo && stream.Width*stream.Height > pixels {
			pixels, hdr = stream.Width*stream.Height, stream.hdr()
		}
	}
	return hdr
}

// The same rule over the streams table, for the gap.
const hdrVideosSQL = `SELECT path FROM streams WHERE library = ?1 AND kind = '` + fileTypeVideo + `' ` +
	`AND (color_transfer IN ('` + transferPQ + `', '` + transferHLG + `') ` +
	`OR (dolby_vision = 1 AND color_transfer = '' AND depth > 8))`

// The last attempt at one path, and an empty one where the ledger holds none.
func (l *likenLedger) attemptAt(path string) likenAttempt {
	for _, attempt := range l.Attempts {
		if attempt.Path == path {
			return attempt
		}
	}
	return likenAttempt{}
}

// The videos whose found attempt predates the current tone mapping. The walk
// matches them against the probe's records, because only an HDR video needs
// new tiles.
func (s likenDir) earlierTones(ledger likenLedger) []string {
	var paths []string
	for _, attempt := range ledger.Attempts {
		if attempt.Result == attemptFound && attempt.ToneMapping < toneMapping {
			paths = append(paths, s.itemOf(factTrickplay, attempt.Path))
		}
	}
	return paths
}
