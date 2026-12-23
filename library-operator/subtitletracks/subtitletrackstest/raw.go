package subtitletrackstest

// raw.go gives a test the pieces of a file, for a file that no muxer writes:
// one block that many cues name, or a size that is not true.

import "bytes"

// Element is one EBML element: its id and its data.
func Element(id uint64, data ...[]byte) []byte { return element(id, data...) }

// Box is one mp4 box.
func Box(name string, data ...[]byte) []byte { return box(name, data...) }

// Words is each value in 4 bytes, as an mp4 table holds them.
func Words(values ...uint32) []byte { return words(values...) }

// Shared is a Matroska file whose every cue names the one block it has, so a
// small file asks for a large read many times over. Compress and Codec of the
// track count, and its Lines do not.
func Shared(track Track, text []byte, cues int) []byte {
	block := track.block(2, Line{End: 1, Text: string(text)}, 0, true)
	tracks := element(0x1654AE6B, track.entry(2))
	index := func(cluster int) []byte {
		return element(0x1C53BB6B, bytes.Repeat(track.point(2, Line{Start: 1000, End: 2000}, cluster, 0), cues))
	}
	return Segment(tracks, index(len(tracks)+len(index(0))), element(0x1F43B675, block))
}

// Segment is a Matroska file of the elements given.
func Segment(parts ...[]byte) []byte {
	return append(element(0x1A45DFA3, element(0x4282, []byte("matroska"))), element(0x18538067, parts...)...)
}

// Uneven is a Matroska file with a cluster for each line of the track, where
// the size in the header of each cluster takes a byte less than in the one
// before.
func Uneven(track Track) []byte {
	tracks := element(0x1654AE6B, track.entry(2))
	var clusters, points []byte
	index := func(first int) []byte {
		clusters, points = nil, nil
		for at, line := range track.Lines {
			points = append(points, track.point(2, line, first+len(clusters), 0)...)
			block := track.block(2, line, 0, true)
			width := 8 - at
			size := wide(uint64(len(block)) | 1<<(7*width))[8-width:]
			clusters = append(clusters, bytes.Join([][]byte{number(0x1F43B675), size, block}, nil)...)
		}
		return element(0x1C53BB6B, points)
	}
	return Segment(tracks, index(len(tracks)+len(index(0))), clusters)
}

// Entry is the track's entry in the list of tracks.
func (t Track) Entry(number int) []byte { return t.entry(number) }
