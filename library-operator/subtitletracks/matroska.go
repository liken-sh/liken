package subtitletracks

// The Matroska reader. mkvmerge and FFmpeg write a cue for every block of a
// subtitle track, and the cue names the block's cluster and the block's
// offset in the cluster. So the reader reads the head of the segment, the
// Cues element, and then each block.

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
)

// The elements the reader uses, by the ids of the Matroska specification
// (RFC 9559, section 5).
const (
	elementEBML             = 0x1A45DFA3
	elementSegment          = 0x18538067
	elementSeekHead         = 0x114D9B74
	elementSeek             = 0x4DBB
	elementSeekID           = 0x53AB
	elementSeekPosition     = 0x53AC
	elementInfo             = 0x1549A966
	elementTimestampScale   = 0x2AD7B1
	elementTracks           = 0x1654AE6B
	elementTrackEntry       = 0xAE
	elementTrackNumber      = 0xD7
	elementTrackType        = 0x83
	elementCodecID          = 0x86
	elementLanguage         = 0x22B59C
	elementLanguageBCP47    = 0x22B59D
	elementName             = 0x536E
	elementForced           = 0x55AA
	elementHearingImpaired  = 0x55AB
	elementCommentary       = 0x55AF
	elementEncodings        = 0x6D80
	elementEncoding         = 0x6240
	elementEncodingType     = 0x5033
	elementCompression      = 0x5034
	elementCompressionAlgo  = 0x4254
	elementCompressionBytes = 0x4255
	elementCues             = 0x1C53BB6B
	elementCuePoint         = 0xBB
	elementCueTime          = 0xB3
	elementCuePositions     = 0xB7
	elementCueTrack         = 0xF7
	elementCueCluster       = 0xF1
	elementCueRelative      = 0xF0
	elementCueDuration      = 0xB2
	elementCluster          = 0x1F43B675
	elementBlockGroup       = 0xA0
	elementBlock            = 0xA1
	elementSimpleBlock      = 0xA3
	elementBlockDuration    = 0x9B
)

const (
	matroskaSubtitle = 0x11
	// The language of a track entry with no Language element (RFC 9559,
	// section 5.1.4.1.19).
	matroskaDefaultLanguage = "eng"
	// The compression algorithms of a track's blocks that the reader undoes.
	compressionZlib   = 0
	compressionHeader = 3

	// The first read of a file, which holds the head and the tracks of most.
	matroskaHead = 64 << 10
	// The longest header of an element: 4 bytes of id and 8 of size.
	elementHeader = 12
	// How many elements the reader steps over before the first cluster.
	maxHeadElements = 64
	// How much the reader takes at the place of a block. A line of dialogue
	// and its headers fit in it.
	blockRead = 512
)

func isMatroska(head []byte) bool {
	id, _, _, held := elementAt(head)
	return held && id == elementEBML
}

// One Matroska file: where its segment starts, the length of a tick, and the
// compression and the cues of each text track, in the order of File.Tracks.
type matroska struct {
	source source
	start  int64
	scale  uint64
	tracks []matroskaTrack
	// The length of a cluster's header, which is the same for every cluster
	// a muxer writes, once a block has shown it.
	usualHeader atomic.Int64
}

type matroskaTrack struct {
	number uint64
	zlib   bool
	// The bytes that the muxer took off the front of every block.
	stripped []byte
	cues     []block
	// Why the index gives no block of the track that the reader can read.
	err error
}

// Takes the track out of what the reader reads, with the memory of its cues.
func (t *matroskaTrack) drop(spent *budget, why error) {
	spent.cues -= len(t.cues)
	t.cues, t.err = nil, why
}

func openMatroska(ctx context.Context, from source) (*File, error) {
	head, err := from.upTo(ctx, 0, matroskaHead)
	if err != nil {
		return nil, err
	}
	_, size, header, _ := elementAt(head)
	segment := from.offset(int64(header), size)
	if segment < 0 || segment >= int64(len(head)) {
		return nil, fmt.Errorf("%w: it has no segment", ErrFormat)
	}
	id, _, header, held := elementAt(head[segment:])
	if !held || id != elementSegment {
		return nil, fmt.Errorf("%w: it has no segment", ErrFormat)
	}
	m := &matroska{source: from, start: segment + int64(header), scale: 1e6}
	parts, err := m.head(ctx, head)
	if err != nil {
		return nil, err
	}
	for id, data := range elements(parts[elementInfo]) {
		if id == elementTimestampScale {
			m.scale = number(data)
		}
	}
	file := &File{source: from, blocks: m.blocks, read: m.read}
	for id, data := range elements(parts[elementTracks]) {
		if id != elementTrackEntry {
			continue
		}
		if track, own, held := textTrackOf(data); held {
			if err := from.budget.takeTrack(); err != nil {
				return nil, err
			}
			track.at = len(m.tracks)
			m.tracks = append(m.tracks, own)
			file.Tracks = append(file.Tracks, track)
		}
	}
	m.takeCues(parts[elementCues])
	for i, own := range m.tracks {
		file.Tracks[i].Cues, file.Tracks[i].Err = len(own.cues), own.err
		if len(own.cues) == 0 && own.err == nil {
			file.Tracks[i].Err = ErrNoIndex
		}
	}
	return file, nil
}

// The elements of the segment's head that the reader needs, by id. Some
// muxers write the Cues after the clusters, so the reader first steps through
// the elements before the first cluster, and then goes to each place the
// SeekHead names.
func (m *matroska) head(ctx context.Context, head []byte) (map[uint64][]byte, error) {
	parts := map[uint64][]byte{}
	places := map[uint64]int64{}
	take := func(at int64) (id uint64, next int64, err error) {
		id, data, next, err := m.element(ctx, head, at)
		if err != nil {
			return 0, 0, err
		}
		if _, taken := parts[id]; data != nil && !taken {
			parts[id] = data
		}
		if id == elementSeekHead {
			m.seekPlaces(data, places)
		}
		return id, next, nil
	}
	at := m.start
	for range maxHeadElements {
		id, next, err := take(at)
		// A damaged element, or the end of a file with no clusters, ends the
		// steps, because the SeekHead can still name what is past it. A read
		// that failed ends the open.
		if err != nil && !errors.Is(err, ErrFormat) {
			return nil, err
		}
		if err != nil || id == elementCluster {
			break
		}
		at = next
	}
	for _, id := range []uint64{elementSeekHead, elementInfo, elementTracks, elementCues} {
		place, named := places[id]
		if _, taken := parts[id]; !named || (taken && id != elementSeekHead) {
			continue
		}
		if _, _, err := take(place); err != nil {
			return nil, err
		}
	}
	if parts[elementTracks] == nil {
		return nil, fmt.Errorf("%w: it has no tracks", ErrFormat)
	}
	return parts, nil
}

// The elements of the segment's head that the reader needs.
func isHeadElement(id uint64) bool {
	return id == elementSeekHead || id == elementInfo || id == elementTracks || id == elementCues
}

// The place that a SeekHead names for each element the reader needs, by id.
func (m *matroska) seekPlaces(seekHead []byte, places map[uint64]int64) {
	for id, seek := range elements(seekHead) {
		if id != elementSeek {
			continue
		}
		var target, position uint64
		for id, data := range elements(seek) {
			switch id {
			case elementSeekID:
				target = number(data)
			case elementSeekPosition:
				position = number(data)
			}
		}
		if _, held := places[target]; !held && isHeadElement(target) {
			places[target] = m.source.offset(m.start, position)
		}
	}
}

// The element at an offset: its id, where the next one starts, and its data
// where it is one the reader needs. The bytes come from the first read of the
// file where that holds them.
func (m *matroska) element(ctx context.Context, head []byte, at int64) (id uint64, data []byte, next int64, err error) {
	var opening []byte
	if at >= 0 && at+elementHeader <= int64(len(head)) {
		opening = head[at : at+elementHeader]
	} else if opening, err = m.source.upTo(ctx, at, elementHeader); err != nil {
		return 0, nil, 0, err
	}
	id, size, header, held := elementAt(opening)
	if !held {
		return 0, nil, 0, fmt.Errorf("%w: no element at %d", ErrFormat, at)
	}
	begins := at + int64(header)
	next = m.source.offset(begins, size)
	if !isHeadElement(id) {
		return id, nil, next, nil
	}
	if err := m.source.budget.takeIndex(size); err != nil {
		return 0, nil, 0, err
	}
	if next >= 0 && next <= int64(len(head)) {
		return id, head[begins:next], next, nil
	}
	data, err = m.source.exactly(ctx, begins, int64(size))
	return id, data, next, err
}

// One track entry as a text subtitle track, and false for any other track:
// video, sound, pictures of text, and text the reader cannot decompress.
func textTrackOf(entry []byte) (Track, matroskaTrack, bool) {
	track := Track{Language: matroskaDefaultLanguage}
	own := matroskaTrack{}
	var kind uint64
	var codec, tag string
	readable := true
	for id, data := range elements(entry) {
		switch id {
		case elementTrackNumber:
			own.number = number(data)
		case elementTrackType:
			kind = number(data)
		case elementCodecID:
			codec = terminated(data)
		case elementLanguage:
			track.Language = terminated(data)
		case elementLanguageBCP47:
			tag = terminated(data)
		case elementName:
			track.Name = terminated(data)
		case elementForced:
			track.Forced = number(data) == 1
		case elementHearingImpaired:
			track.HearingImpaired = number(data) == 1
		case elementCommentary:
			track.Commentary = number(data) == 1
		case elementEncodings:
			readable = own.takeEncodings(data)
		}
	}
	// A track with both holds the older element for readers that do not know
	// the newer one.
	if tag != "" {
		track.Language = tag
	}
	format, held := matroskaFormats[codec]
	track.format = format
	return track, own, held && readable && kind == matroskaSubtitle
}

var matroskaFormats = map[string]textFormat{
	"S_TEXT/UTF8":   formatSubRip,
	"S_TEXT/ASCII":  formatSubRip,
	"S_TEXT/WEBVTT": formatSubRip,
	"S_TEXT/ASS":    formatSubStation,
	"S_TEXT/SSA":    formatSubStation,
	"S_ASS":         formatSubStation,
	"S_SSA":         formatSubStation,
}

// Reads how the muxer encoded the blocks of a track, and says whether the
// reader can undo it. It cannot undo encryption or the two old algorithms.
func (t *matroskaTrack) takeEncodings(encodings []byte) bool {
	count := 0
	for id, encoding := range elements(encodings) {
		if id != elementEncoding {
			continue
		}
		count++
		for id, data := range elements(encoding) {
			switch id {
			case elementEncodingType:
				if number(data) != 0 {
					return false
				}
			case elementCompression:
				algorithm := uint64(compressionZlib)
				var stripped []byte
				for id, data := range elements(data) {
					switch id {
					case elementCompressionAlgo:
						algorithm = number(data)
					case elementCompressionBytes:
						stripped = data
					}
				}
				switch algorithm {
				case compressionZlib:
					t.zlib = true
				case compressionHeader:
					if len(stripped) > maxBlock {
						return false
					}
					t.stripped = slices.Clone(stripped)
				default:
					return false
				}
			}
		}
	}
	return count <= 1
}

// Sorts the cues of the text tracks out of the Cues element, which also has
// the cues of the video.
func (m *matroska) takeCues(cues []byte) {
	byNumber := map[uint64]*matroskaTrack{}
	for i := range m.tracks {
		byNumber[m.tracks[i].number] = &m.tracks[i]
	}
	for id, point := range elements(cues) {
		if id != elementCuePoint {
			continue
		}
		var at uint64
		for id, data := range elements(point) {
			switch id {
			case elementCueTime:
				at = number(data)
			case elementCuePositions:
				m.takePosition(byNumber, at, data)
			}
		}
	}
}

func (m *matroska) takePosition(byNumber map[uint64]*matroskaTrack, at uint64, position []byte) {
	var track, cluster, relative, duration uint64
	placed := false
	for id, data := range elements(position) {
		switch id {
		case elementCueTrack:
			track = number(data)
		case elementCueCluster:
			cluster = number(data)
		case elementCueRelative:
			relative, placed = number(data), true
		case elementCueDuration:
			duration = number(data)
		}
	}
	own, held := byNumber[track]
	if !held || own.err != nil {
		return
	}
	if !placed {
		own.drop(m.source.budget, ErrNoIndex)
		return
	}
	if err := m.source.budget.takeCues(len(own.cues), 1); err != nil {
		own.drop(m.source.budget, err)
		return
	}
	start, timed := milliseconds(at, m.scale)
	length, lasting := milliseconds(duration, m.scale)
	if !timed || !lasting {
		// The read of a block outside the file is a damaged block.
		own.cues = append(own.cues, block{base: -1})
		return
	}
	own.cues = append(own.cues, block{
		base:  m.source.offset(m.start, cluster),
		at:    m.source.offset(0, relative),
		start: start, end: start + length,
	})
}

func (m *matroska) blocks(track Track) []block { return m.tracks[track.at].cues }

// Reads one block. The cue counts the block's offset from the end of the
// cluster's header, whose length the cue does not say. Every cluster of one
// muxer has a header of one length, so the reader tries the length that the
// last cluster it read had, and reads the header of this cluster only where
// that place holds no block of the track.
func (m *matroska) read(ctx context.Context, track Track, at block) (payload, error) {
	own := &m.tracks[track.at]
	if usual := m.usualHeader.Load(); usual > 0 {
		held, err := m.blockAt(ctx, own, at, usual)
		if !isDamage(err) {
			return held, err
		}
	}
	opening, err := m.source.upTo(ctx, at.base, elementHeader)
	if err != nil {
		return payload{}, err
	}
	id, _, header, held := elementAt(opening)
	if !held || id != elementCluster {
		return payload{}, fmt.Errorf("%w: no cluster at %d", ErrFormat, at.base)
	}
	m.usualHeader.Store(int64(header))
	return m.blockAt(ctx, own, at, int64(header))
}

func (m *matroska) blockAt(ctx context.Context, own *matroskaTrack, at block, header int64) (payload, error) {
	if at.base < 0 || at.at < 0 {
		return payload{}, fmt.Errorf("%w: a cue outside the file", ErrFormat)
	}
	place := at.base + header + at.at
	data, err := m.source.upTo(ctx, place, blockRead)
	if err != nil {
		return payload{}, err
	}
	id, size, opening, held := elementAt(data)
	if !held || (id != elementBlockGroup && id != elementSimpleBlock) || size > maxBlock {
		return payload{}, fmt.Errorf("%w: no block at %d", ErrFormat, place)
	}
	if err := m.source.budget.takePayload(int(size)); err != nil {
		return payload{}, err
	}
	whole := int64(opening) + int64(size)
	if whole > int64(len(data)) {
		if data, err = m.source.exactly(ctx, place, whole); err != nil {
			return payload{}, err
		}
	}
	data = data[opening:whole]
	end := at.end
	if id == elementBlockGroup {
		group := data
		data = nil
		for id, part := range elements(group) {
			switch id {
			case elementBlock:
				data = part
			case elementBlockDuration:
				length, timed := milliseconds(number(part), m.scale)
				if !timed {
					return payload{}, fmt.Errorf("%w: a block of %d ticks", ErrFormat, number(part))
				}
				end = at.start + length
			}
		}
	}
	text, err := own.decode(data, m.source.budget)
	return payload{start: at.start, end: end, data: text}, err
}

// The payload of one block: the bytes after its track number, its two bytes
// of time, and its byte of flags.
func (t *matroskaTrack) decode(data []byte, spent *budget) ([]byte, error) {
	owner, length := variable(data, false)
	if length == 0 || owner != t.number || len(data) < length+3 {
		return nil, fmt.Errorf("%w: a block of track %d, and not of track %d", ErrFormat, owner, t.number)
	}
	const laced = 0x06
	if data[length+2]&laced != 0 {
		return nil, fmt.Errorf("%w: a subtitle block with several frames", ErrFormat)
	}
	data = data[length+3:]
	if t.zlib {
		reader, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		if data, err = io.ReadAll(io.LimitReader(reader, maxBlock+1)); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		if len(data) > maxBlock {
			return nil, fmt.Errorf("%w: a block of more than %d bytes", ErrFormat, maxBlock)
		}
	}
	if t.zlib || len(t.stripped) > 0 {
		if err := spent.takePayload(len(t.stripped) + len(data)); err != nil {
			return nil, err
		}
	}
	return slices.Concat(t.stripped, data), nil
}

// A string of the file, which a muxer can end with zero bytes.
func terminated(data []byte) string {
	text, _, _ := strings.Cut(string(data), "\x00")
	return strings.ToValidUTF8(text, "")
}
