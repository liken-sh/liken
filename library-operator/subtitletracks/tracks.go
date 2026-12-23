// Package subtitletracks reads the text subtitle tracks inside a video
// without reading the video. A Matroska file has a cue for each block of a
// subtitle track, and an mp4 file has a table of every sample, so the
// package reads the file's index and then a few hundred bytes for each line
// of dialogue. A film takes about a megabyte of reads.
//
// Every size and offset in a file is a claim that the file makes. The package
// checks each one against the size of the file, and against a budget that all
// of the file shares (budget.go), before it allocates or reads. So a damaged
// file gives an error and never a large allocation.
package subtitletracks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
)

var (
	// ErrFormat is a file that this package cannot read as Matroska or mp4:
	// another container, or a damaged or truncated one. A second read of the
	// same file gives the same answer.
	ErrFormat = errors.New("not a readable Matroska or mp4 file")
	// ErrNoIndex is a track whose blocks the file's index does not locate.
	// Only a read of the whole file could find them.
	ErrNoIndex = errors.New("the file has no index of the track")
)

// Track is one text subtitle track. Language and Name are as the file states
// them, and Language is empty where the file states none. Cues is how many
// blocks the file's index has for the track, and Err says why it has none that
// the package can read. A track with an Err takes nothing from the others.
type Track struct {
	Language        string
	Name            string
	Forced          bool
	HearingImpaired bool
	Commentary      bool
	Cues            int
	Err             error

	format textFormat
	// The track's place in its container's own list.
	at int
}

// Cue is one line of dialogue: its times in milliseconds from the start of
// the file, and its text with line breaks as newlines.
type Cue struct {
	Start int64
	End   int64
	Text  string
}

// File is one open video and its text subtitle tracks.
type File struct {
	Tracks []Track

	source source
	// The blocks of a track, in the order of the file's index.
	blocks func(track Track) []block
	// Reads the payload of one block and its times.
	read func(ctx context.Context, track Track, at block) (payload, error)
}

// The place of one block in the file, and the times its index gives it. The
// meaning of base is the container's own.
type block struct {
	base  int64
	at    int64
	size  int64
	start int64
	end   int64
}

// The bytes of one block with its times.
type payload struct {
	start int64
	end   int64
	data  []byte
}

// Open reads the head and the index of a video. size is the file's size.
func Open(ctx context.Context, file io.ReaderAt, size int64) (*File, error) {
	from := source{file: file, size: size, budget: &budget{}}
	head, err := from.upTo(ctx, 0, 12)
	if err != nil {
		return nil, err
	}
	switch {
	case isMatroska(head):
		return openMatroska(ctx, from)
	case isMP4(head):
		return openMP4(ctx, from)
	}
	return nil, ErrFormat
}

// Cues reads every line of one track, in the order of their times. width is
// how many reads are in flight at once. A block with no text gives no cue.
//
// A few damaged blocks do not lose the rest of the track, so the reader leaves
// out up to one in damagedShare of them. A track with more is not the text of
// the film.
func (f *File) Cues(ctx context.Context, track Track, width int) ([]Cue, error) {
	if track.Err != nil {
		return nil, track.Err
	}
	blocks := f.blocks(track)
	cues := make([]Cue, len(blocks))
	mayBeDamaged := int64((len(blocks) + damagedShare - 1) / damagedShare)
	var kept, damaged atomic.Int64
	err := each(ctx, len(blocks), width, func(ctx context.Context, i int) error {
		held, err := f.read(ctx, track, blocks[i])
		if isDamage(err) && int(damaged.Add(1)) < len(blocks) && damaged.Load() <= mayBeDamaged {
			return nil
		}
		if err != nil {
			return err
		}
		text := track.format.text(held.data)
		if kept.Add(int64(len(text))) > maxText {
			return overLimit("a track with more than %d bytes of text", maxText)
		}
		cues[i] = Cue{Start: held.start, End: held.end, Text: text}
		return nil
	})
	if err != nil {
		return nil, err
	}
	cues = slices.DeleteFunc(cues, func(cue Cue) bool { return cue.Text == "" })
	slices.SortStableFunc(cues, func(a, b Cue) int { return cmp.Compare(a.Start, b.Start) })
	return cues, nil
}

// Whether an error is about the one block that gave it, and not about the
// volume or the budget of the file.
func isDamage(err error) bool {
	var limit limitError
	return errors.Is(err, ErrFormat) && !errors.As(err, &limit)
}

// Runs do for every index under n, width at a time. The first error stops
// the rest.
func each(ctx context.Context, n, width int, do func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var next atomic.Int64
	var workers sync.WaitGroup
	for range max(1, min(width, n)) {
		workers.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				if err := do(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(ctx)
}

// The bytes of one file, read with every offset and length checked.
type source struct {
	file   io.ReaderAt
	size   int64
	budget *budget
}

// Reads exactly length bytes at an offset. A range outside the file is
// ErrFormat, and a read that fails is the error of the read.
func (s source) exactly(ctx context.Context, offset, length int64) ([]byte, error) {
	if offset < 0 || length < 0 || offset > s.size || length > s.size-offset {
		return nil, fmt.Errorf("%w: it names %d bytes at %d of a file of %d bytes", ErrFormat, length, offset, s.size)
	}
	if err := ctx.Err(); err != nil {
		return nil, context.Cause(ctx)
	}
	data := make([]byte, length)
	read, err := s.file.ReadAt(data, offset)
	if read == len(data) {
		return data, nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: it ended at %d of %d bytes", ErrFormat, offset+int64(read), s.size)
	}
	return nil, err
}

// Reads length bytes at an offset, or fewer where the file ends first.
func (s source) upTo(ctx context.Context, offset, length int64) ([]byte, error) {
	if offset < 0 || offset > s.size {
		return s.exactly(ctx, offset, length)
	}
	return s.exactly(ctx, offset, min(length, s.size-offset))
}

// An offset from a base that a file states, which is unsigned and can be any
// number. The answer is out of the file, and so refused by every read, where
// the sum has no place in it.
func (s source) offset(base int64, add uint64) int64 {
	if base < 0 || add > uint64(s.size) {
		return -1
	}
	return base + int64(add)
}

// A time as milliseconds, from ticks of so many nanoseconds, and false for a
// time no video has.
func milliseconds(ticks, nanoseconds uint64) (int64, bool) {
	const longest = maxHours * 3600 * 1e9
	if nanoseconds == 0 || ticks > longest/nanoseconds {
		return 0, false
	}
	return int64(ticks * nanoseconds / 1e6), true
}
