package main

// matroska.go builds the Matroska file of an invented video: a video track
// with filler for a picture, and the subtitle tracks after it. A cluster starts
// at every second line.

import (
	"bytes"
	"encoding/binary"
)

// subtitleLine is one line of dialogue, with its times in milliseconds.
type subtitleLine struct {
	Start int
	End   int
	Text  string
}

// subtitleTrack is one SubRip track of a file.
type subtitleTrack struct {
	Language        string
	Name            string
	Forced          bool
	HearingImpaired bool
	Lines           []subtitleLine
}

// matroska returns the file. cuesFirst puts the index before the clusters.
// Most muxers write it after them, where only the SeekHead leads to it.
func matroska(subtitles []subtitleTrack, cuesFirst bool) []byte {
	info := element(0x1549A966, element(0x2AD7B1, shortest(1_000_000)))
	entries := element(0xAE, element(0xD7, shortest(1)), element(0x83, shortest(1)), element(0x86, []byte("V_VP9")))
	for at, track := range subtitles {
		entries = append(entries, track.entry(at+2)...)
	}
	tracks := element(0x1654AE6B, entries)

	// The SeekHead and the Cues hold places, and each number in them has 8
	// bytes, so their lengths do not depend on the places.
	seekHead := func(cues int) []byte {
		return element(0x114D9B74,
			element(0x4DBB, element(0x53AB, []byte{0x1C, 0x53, 0xBB, 0x6B}), element(0x53AC, eightBytes(uint64(cues)))))
	}
	front := len(seekHead(0)) + len(info) + len(tracks)
	clusters, cues := clustersOf(subtitles, 0)
	first := front
	if cuesFirst {
		first += len(cues)
	}
	clusters, cues = clustersOf(subtitles, first)

	parts := [][]byte{seekHead(front + len(clusters)), info, tracks, clusters, cues}
	if cuesFirst {
		parts = [][]byte{seekHead(front), info, tracks, cues, clusters}
	}
	return append(element(0x1A45DFA3, element(0x4282, []byte("matroska"))), element(0x18538067, parts...)...)
}

// The clusters and the index of them, with the first cluster at a place in
// the segment.
func clustersOf(subtitles []subtitleTrack, first int) (clusters, cues []byte) {
	var points []byte
	for index, track := range subtitles {
		for at := 0; at < len(track.Lines); at += 2 {
			begins := track.Lines[at].Start
			data := bytes.Join([][]byte{
				element(0xE7, shortest(uint64(begins))),
				element(0xA3, []byte{0x81, 0, 0, 0x80}, bytes.Repeat([]byte{0xAB}, 700)),
			}, nil)
			for _, line := range track.Lines[at:min(at+2, len(track.Lines))] {
				points = append(points, line.point(index+2, first+len(clusters), len(data))...)
				data = append(data, line.block(index+2, line.Start-begins)...)
			}
			clusters = append(clusters, element(0x1F43B675, data)...)
		}
	}
	return clusters, element(0x1C53BB6B, points)
}

func (t subtitleTrack) entry(number int) []byte {
	parts := [][]byte{element(0xD7, []byte{byte(number)}), element(0x83, []byte{0x11}),
		element(0x86, []byte("S_TEXT/UTF8")), element(0x22B59C, []byte(t.Language))}
	if t.Name != "" {
		parts = append(parts, element(0x536E, []byte(t.Name)))
	}
	if t.Forced {
		parts = append(parts, element(0x55AA, []byte{1}))
	}
	if t.HearingImpaired {
		parts = append(parts, element(0x55AB, []byte{1}))
	}
	return element(0xAE, parts...)
}

func (l subtitleLine) point(track, cluster, relative int) []byte {
	return element(0xBB, element(0xB3, shortest(uint64(l.Start))), element(0xB7,
		element(0xF7, []byte{byte(track)}), element(0xF1, eightBytes(uint64(cluster))),
		element(0xF0, eightBytes(uint64(relative))), element(0xB2, shortest(uint64(l.End-l.Start)))))
}

func (l subtitleLine) block(track, offset int) []byte {
	head := []byte{0x80 | byte(track), byte(offset >> 8), byte(offset), 0}
	return element(0xA0, element(0xA1, head, []byte(l.Text)), element(0x9B, shortest(uint64(l.End-l.Start))))
}

// One EBML element: its id, its size in 8 bytes, and its data.
func element(id uint64, data ...[]byte) []byte {
	body := bytes.Join(data, nil)
	out := shortest(id)
	out = binary.BigEndian.AppendUint64(out, 1<<56|uint64(len(body)))
	return append(out, body...)
}

// A number in as few bytes as hold it.
func shortest(value uint64) []byte {
	out := eightBytes(value)
	for len(out) > 1 && out[0] == 0 {
		out = out[1:]
	}
	return out
}

func eightBytes(value uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, value)
}
