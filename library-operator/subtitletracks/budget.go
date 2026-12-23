package subtitletracks

// budget.go is what one file can take. A size in a file is a claim, and a few
// bytes can claim a gigabyte, or name one large block a hundred thousand
// times. A limit on each element or each track does not bound that, because a
// file has as many of them as it likes. So all the reads of one file spend one
// budget, whatever part of the file asks.

import (
	"fmt"
	"sync/atomic"
)

const (
	// The bytes of the index: the elements of the head and the Cues, or the
	// moov box. They are in memory together. The Cues of a film are under a
	// megabyte, and the moov box of a three-hour film is under 10 MB.
	maxIndex = 16 << 20
	// The blocks of all the text tracks, which are in memory for as long as
	// the file is open, and the most of one track. A film has one or two
	// thousand in each language, and a track of typeset signs has tens of
	// thousands.
	maxFileCues = 150_000
	maxCues     = 60_000
	// The text tracks. A track is larger in memory than the few bytes that can
	// state it, and a disc with every language has under a hundred.
	maxTracks = 256
	// The bytes of the blocks, as the file stores them and again as they are
	// after the reader decompresses them. This bounds the time of a file whose
	// cues all name one block.
	maxPayload = 32 << 20
	// The largest block, and the most text of one track. The text of a film is
	// about 80 KB.
	maxBlock = 1 << 20
	maxText  = 4 << 20
	// A time past this many hours is damage, and not a time.
	maxHours = 1000

	// One in this many blocks of a track can be damaged, and the rest of the
	// track is still its text.
	damagedShare = 20
)

// limitError is a file or a track that asks for more than its budget. A read
// of another block gives the same answer, so nothing skips it as damage.
type limitError string

func overLimit(format string, args ...any) error {
	return limitError(fmt.Sprintf(format, args...))
}

func (e limitError) Error() string { return ErrFormat.Error() + ": " + string(e) }

func (e limitError) Unwrap() error { return ErrFormat }

// The open of a file is one goroutine, and the reads of its blocks are
// several.
type budget struct {
	index   uint64
	tracks  int
	cues    int
	payload atomic.Int64
}

func (b *budget) takeIndex(bytes uint64) error {
	if bytes > maxIndex-b.index {
		return overLimit("its index has more than %d bytes", maxIndex)
	}
	b.index += bytes
	return nil
}

func (b *budget) takeTrack() error {
	if b.tracks++; b.tracks > maxTracks {
		return overLimit("it has more than %d text tracks", maxTracks)
	}
	return nil
}

// takeCues says whether a track that has held blocks can have more of them.
func (b *budget) takeCues(held, more int) error {
	if more > maxCues-held {
		return overLimit("a track with more than %d lines", maxCues)
	}
	if more > maxFileCues-b.cues {
		return overLimit("its tracks have more than %d lines", maxFileCues)
	}
	b.cues += more
	return nil
}

func (b *budget) takePayload(bytes int) error {
	if b.payload.Add(int64(bytes)) > maxPayload {
		return overLimit("its blocks have more than %d bytes", maxPayload)
	}
	return nil
}
