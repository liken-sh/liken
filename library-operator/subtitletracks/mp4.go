package subtitletracks

// The mp4 reader. The moov box of an mp4 file lists the place, the length,
// and the time of every sample of every track, so a text track reads with
// one small read for each line (ISO/IEC 14496-12, section 8).

import (
	"context"
	"encoding/binary"
	"fmt"
	"iter"
	"math"
	"slices"
)

const (
	// The header of a box: its size, its name, and a 64-bit size where the
	// first one is 1.
	boxHeader = 16
	// How many boxes the reader steps over to find moov, which some muxers
	// write last.
	maxBoxes = 1024
)

func isMP4(head []byte) bool {
	return len(head) >= 8 && string(head[4:8]) == "ftyp"
}

// One text track of an mp4 file: every sample of it.
type mp4 struct {
	source source
	tracks [][]block
}

func openMP4(ctx context.Context, from source) (*File, error) {
	moov, err := readMoov(ctx, from)
	if err != nil {
		return nil, err
	}
	movieScale := uint64(0)
	for name, data := range boxes(moov) {
		if name == "mvhd" {
			movieScale, _ = timescale(data)
		}
	}
	m := &mp4{source: from}
	file := &File{source: from, blocks: m.blocks, read: m.read}
	for name, data := range boxes(moov) {
		if name != "trak" {
			continue
		}
		track, samples, held := m.textTrack(data, movieScale)
		if !held {
			continue
		}
		if err := from.budget.takeTrack(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, context.Cause(ctx)
		}
		track.at = len(m.tracks)
		m.tracks = append(m.tracks, samples)
		file.Tracks = append(file.Tracks, track)
	}
	return file, nil
}

func readMoov(ctx context.Context, from source) ([]byte, error) {
	at := int64(0)
	for range maxBoxes {
		opening, err := from.upTo(ctx, at, boxHeader)
		if err != nil {
			return nil, err
		}
		name, size, header, held := boxAt(opening)
		if !held {
			break
		}
		if name == "moov" {
			if err := from.budget.takeIndex(size); err != nil {
				return nil, err
			}
			return from.exactly(ctx, at+int64(header), int64(size)-int64(header))
		}
		at = from.offset(at, size)
	}
	return nil, fmt.Errorf("%w: it has no moov box", ErrFormat)
}

func (m *mp4) blocks(track Track) []block { return m.tracks[track.at] }

func (m *mp4) read(ctx context.Context, _ Track, at block) (payload, error) {
	if at.size > maxBlock {
		return payload{}, fmt.Errorf("%w: a sample of %d bytes", ErrFormat, at.size)
	}
	if err := m.source.budget.takePayload(int(at.size)); err != nil {
		return payload{}, err
	}
	data, err := m.source.exactly(ctx, at.at, at.size)
	return payload{start: at.start, end: at.end, data: data}, err
}

// The name of the box at the front of data, its size with its header, and
// the length of the header. A size of 0 is a box that runs to the end of the
// file, which only the last box can have, and moov is never read that way.
func boxAt(data []byte) (name string, size uint64, header int, held bool) {
	if len(data) < 8 {
		return "", 0, 0, false
	}
	size, header = uint64(binary.BigEndian.Uint32(data)), 8
	if size == 1 {
		if len(data) < boxHeader {
			return "", 0, 0, false
		}
		size, header = binary.BigEndian.Uint64(data[8:]), boxHeader
	}
	return string(data[4:8]), size, header, size >= uint64(header)
}

// The boxes in data, by name. It stops at the first one that does not fit.
func boxes(data []byte) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		for {
			name, size, header, held := boxAt(data)
			if !held || size > uint64(len(data)) {
				return
			}
			if !yield(name, data[header:size]) {
				return
			}
			data = data[size:]
		}
	}
}

// The first box of a name in data, or nothing.
func boxNamed(data []byte, name string) []byte {
	for held, inner := range boxes(data) {
		if held == name {
			return inner
		}
	}
	return nil
}

// A box as a table: its entries start after a count, and each has one width.
type table struct {
	entries []byte
	width   int
	count   int
}

// Reads a table whose count is at an offset. The count is no more than the
// entries the box holds, whatever the box says.
func tableOf(box []byte, at, width int) table {
	if len(box) < at+4 {
		return table{}
	}
	entries := box[at+4:]
	stated := uint64(binary.BigEndian.Uint32(box[at:]))
	return table{entries: entries, width: width, count: int(min(stated, uint64(len(entries)/width)))}
}

// One 32-bit field of one entry.
func (t table) field(entry, field int) uint64 {
	return uint64(binary.BigEndian.Uint32(t.entries[entry*t.width+field*4:]))
}

// The ticks in a second of an mvhd or an mdhd box, and the offset of the
// field after the duration.
func timescale(box []byte) (scale uint64, after int) {
	at, after := 12, 20
	if len(box) > 0 && box[0] == 1 {
		at, after = 20, 32
	}
	if len(box) < after {
		return 0, 0
	}
	return uint64(binary.BigEndian.Uint32(box[at:])), after
}

// One trak box as a text track, and false for any other track. A text track
// with damaged tables has the error and no samples.
func (m *mp4) textTrack(trak []byte, movieScale uint64) (Track, []block, bool) {
	media := boxNamed(trak, "mdia")
	tables := boxNamed(boxNamed(media, "minf"), "stbl")
	description := boxNamed(tables, "stsd")
	if len(description) < 16 {
		return Track{}, nil, false
	}
	// tx3g is 3GPP timed text, and text is QuickTime's own.
	if codec := string(description[12:16]); codec != "tx3g" && codec != "text" {
		return Track{}, nil, false
	}
	header := boxNamed(media, "mdhd")
	scale, after := timescale(header)
	track := Track{format: formatTimedText}
	if len(header) >= after+2 {
		track.Language = packedLanguage(binary.BigEndian.Uint16(header[after:]))
	}
	track.Name = terminated(boxNamed(boxNamed(trak, "udta"), "name"))
	if scale == 0 {
		track.Err = fmt.Errorf("%w: a text track with no time scale", ErrFormat)
		return track, nil, true
	}
	samples, err := m.samples(tables, scale, editShift(trak, scale, movieScale))
	if err == nil && len(samples) == 0 {
		err = ErrNoIndex
	}
	track.Cues, track.Err = len(samples), err
	return track, samples, true
}

// The language of an mdhd box: three letters of five bits each. An mdhd with
// an old Macintosh language code reads as no language.
func packedLanguage(packed uint16) string {
	letters := []byte{byte(packed >> 10 & 31), byte(packed >> 5 & 31), byte(packed & 31)}
	for i := range letters {
		letters[i] += 'a' - 1
		if letters[i] < 'a' || letters[i] > 'z' {
			return ""
		}
	}
	return string(letters)
}

// How many milliseconds the track's edit list moves its samples: an empty
// edit at the start holds the track back, and the first real edit can start
// past the first sample. A file with a longer list plays its parts in
// another order, and nothing here follows that.
func editShift(trak []byte, scale, movieScale uint64) int64 {
	list := boxNamed(boxNamed(trak, "edts"), "elst")
	if len(list) == 0 || movieScale == 0 {
		return 0
	}
	// Version 1 has 64-bit fields: the length, then the start.
	width := 12
	if list[0] == 1 {
		width = 20
	}
	edits := tableOf(list, 4, width)
	shift := int64(0)
	for i := range min(edits.count, 2) {
		length, start := edits.field(i, 0), int64(int32(edits.field(i, 1)))
		if width == 20 {
			length = length<<32 | edits.field(i, 1)
			start = int64(edits.field(i, 2)<<32 | edits.field(i, 3))
		}
		if start == -1 {
			held, _ := ticksToMilliseconds(length, movieScale)
			shift += held
			continue
		}
		skipped, _ := ticksToMilliseconds(uint64(max(start, 0)), scale)
		return shift - skipped
	}
	return shift
}

func ticksToMilliseconds(ticks, scale uint64) (int64, bool) {
	if scale == 0 || ticks > math.MaxUint64/1000 || ticks/scale > maxHours*3600 {
		return 0, false
	}
	return int64(ticks * 1000 / scale), true
}

// Every sample of a track: its time from stts, its length from stsz, and its
// place from the chunks of stsc and stco. A sample past the end of a table is
// not in the list, so a damaged table gives a shorter track. A damaged track
// keeps its share of the budget, because the work of it is done, and a file can
// have hundreds of them.
func (m *mp4) samples(tables []byte, scale uint64, shift int64) ([]block, error) {
	sizes := boxNamed(tables, "stsz")
	if len(sizes) < 12 {
		return nil, nil
	}
	var samples []block
	when := uint64(0)
	times := tableOf(boxNamed(tables, "stts"), 4, 8)
	for i := range times.count {
		more := int(times.field(i, 0))
		if err := m.source.budget.takeCues(len(samples), more); err != nil {
			return nil, err
		}
		samples = slices.Grow(samples, more)
		for range more {
			length := times.field(i, 1)
			start, timed := ticksToMilliseconds(when, scale)
			end, lasting := ticksToMilliseconds(when+length, scale)
			if !timed || !lasting {
				return nil, fmt.Errorf("%w: a sample at tick %d", ErrFormat, when)
			}
			samples = append(samples, block{start: max(start+shift, 0), end: max(end+shift, 0)})
			when += length
		}
	}

	same := uint64(binary.BigEndian.Uint32(sizes[4:]))
	lengths := tableOf(sizes, 8, 4)
	chunks, wide := tableOf(boxNamed(tables, "stco"), 4, 4), false
	if chunks.count == 0 {
		chunks, wide = tableOf(boxNamed(tables, "co64"), 4, 8), true
	}
	runs := tableOf(boxNamed(tables, "stsc"), 4, 12)
	placed, run := 0, 0
	for chunk := range chunks.count {
		// A run holds from its first chunk, counted from 1, to the next run's.
		for run+1 < runs.count && runs.field(run+1, 0) <= uint64(chunk)+1 {
			run++
		}
		if run >= runs.count {
			break
		}
		place := chunks.field(chunk, 0)
		if wide {
			place = place<<32 | chunks.field(chunk, 1)
		}
		at := m.source.offset(0, place)
		for range runs.field(run, 1) {
			if placed == len(samples) || (same == 0 && placed >= lengths.count) {
				return samples[:placed], nil
			}
			length := same
			if same == 0 {
				length = lengths.field(placed, 0)
			}
			samples[placed].at, samples[placed].size = at, int64(length)
			at = m.source.offset(at, length)
			placed++
		}
	}
	return samples[:placed], nil
}
