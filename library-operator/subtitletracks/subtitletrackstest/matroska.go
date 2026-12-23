// Package subtitletrackstest builds small video files with known subtitle
// tracks, for the tests of the packages that read them.
package subtitletrackstest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"math"
)

// Line is one line of dialogue: its times in milliseconds and its text, in
// the form the track's codec stores it.
type Line struct {
	Start int
	End   int
	Text  string
}

// Track is one subtitle track of a file to build. Codec is the container's
// own name, and an empty one is SubRip in Matroska and tx3g in mp4.
type Track struct {
	Codec           string
	Language        string
	LanguageBCP47   string
	Name            string
	Forced          bool
	HearingImpaired bool
	Commentary      bool
	Lines           []Line

	// Compress stores each block with zlib, as mkvmerge once did by default.
	Compress bool
	// Twice says that the muxer encoded each block two times.
	Twice bool
	// Stripped is a prefix that every line has and the file states once.
	Stripped string
	// NoCues leaves the track out of the file's index, and NoPlaces leaves
	// out the place of each block in its cluster.
	NoCues   bool
	NoPlaces bool
}

// Matroska is a Matroska file to build: a video track with filler for a
// picture, and the subtitle tracks after it. A cluster starts at every second
// line.
type Matroska struct {
	Tracks []Track
	// CuesFirst puts the index before the clusters. Most muxers write it
	// after them, where only the SeekHead leads to it.
	CuesFirst bool
	// Simple stores each line as a SimpleBlock, with its length in the index
	// alone.
	Simple bool
}

// Bytes is the file.
func (m Matroska) Bytes() []byte {
	info := element(0x1549A966, element(0x2AD7B1, number(1_000_000)))
	entries := element(0xAE, element(0xD7, number(1)), element(0x83, number(1)), element(0x86, []byte("V_VP9")))
	for i, track := range m.Tracks {
		entries = append(entries, track.entry(i+2)...)
	}
	tracks := element(0x1654AE6B, entries)

	// The SeekHead and the Cues hold places, and each number in them has 8
	// bytes, so their lengths do not depend on the places.
	seekHead := func(cues int) []byte {
		return element(0x114D9B74,
			element(0x4DBB, element(0x53AB, []byte{0x1C, 0x53, 0xBB, 0x6B}), element(0x53AC, wide(uint64(cues)))))
	}
	front := len(seekHead(0)) + len(info) + len(tracks)
	clusters, cues := m.clusters(0)
	first := front
	if m.CuesFirst {
		first += len(cues)
	}
	clusters, cues = m.clusters(first)

	var body []byte
	if m.CuesFirst {
		body = bytes.Join([][]byte{seekHead(front), info, tracks, cues, clusters}, nil)
	} else {
		body = bytes.Join([][]byte{seekHead(front + len(clusters)), info, tracks, clusters, cues}, nil)
	}
	return append(element(0x1A45DFA3, element(0x4282, []byte("matroska"))), element(0x18538067, body)...)
}

// The clusters and the index of them, with the first cluster at a place in
// the segment.
func (m Matroska) clusters(first int) (clusters, cues []byte) {
	var points []byte
	for i, track := range m.Tracks {
		for at := 0; at < len(track.Lines); at += 2 {
			begins := track.Lines[at].Start
			data := bytes.Join([][]byte{
				element(0xE7, number(uint64(begins))),
				element(0xA3, []byte{0x81, 0, 0, 0x80}, bytes.Repeat([]byte{0xAB}, 700)),
			}, nil)
			for _, line := range track.Lines[at:min(at+2, len(track.Lines))] {
				if !track.NoCues {
					points = append(points, track.point(i+2, line, first+len(clusters), len(data))...)
				}
				data = append(data, track.block(i+2, line, line.Start-begins, m.Simple)...)
			}
			clusters = append(clusters, element(0x1F43B675, data)...)
		}
	}
	return clusters, element(0x1C53BB6B, points)
}

func (t Track) entry(number int) []byte {
	codec := t.Codec
	if codec == "" {
		codec = "S_TEXT/UTF8"
	}
	parts := [][]byte{element(0xD7, []byte{byte(number)}), element(0x83, []byte{0x11}), element(0x86, []byte(codec))}
	if t.Language != "" {
		parts = append(parts, element(0x22B59C, []byte(t.Language)))
	}
	if t.LanguageBCP47 != "" {
		parts = append(parts, element(0x22B59D, []byte(t.LanguageBCP47)))
	}
	if t.Name != "" {
		parts = append(parts, element(0x536E, []byte(t.Name)))
	}
	for _, flag := range []struct {
		id  uint64
		set bool
	}{{0x55AA, t.Forced}, {0x55AB, t.HearingImpaired}, {0x55AF, t.Commentary}} {
		if flag.set {
			parts = append(parts, element(flag.id, []byte{1}))
		}
	}
	if t.Compress {
		once := element(0x6240, element(0x5034, element(0x4254, []byte{0})))
		if t.Twice {
			once = append(once, once...)
		}
		parts = append(parts, element(0x6D80, once))
	}
	if t.Stripped != "" {
		parts = append(parts, element(0x6D80, element(0x6240,
			element(0x5034, element(0x4254, []byte{3}), element(0x4255, []byte(t.Stripped))))))
	}
	return element(0xAE, parts...)
}

func (t Track) point(track int, line Line, cluster, relative int) []byte {
	parts := [][]byte{element(0xF7, []byte{byte(track)}), element(0xF1, wide(uint64(cluster)))}
	if !t.NoPlaces {
		parts = append(parts, element(0xF0, wide(uint64(relative))))
	}
	parts = append(parts, element(0xB2, number(uint64(line.End-line.Start))))
	return element(0xBB, element(0xB3, number(uint64(line.Start))), element(0xB7, parts...))
}

func (t Track) block(track int, line Line, offset int, simple bool) []byte {
	text := []byte(line.Text)
	if t.Compress {
		var packed bytes.Buffer
		writer := zlib.NewWriter(&packed)
		_, _ = writer.Write(text)
		_ = writer.Close()
		text = packed.Bytes()
	}
	text = bytes.TrimPrefix(text, []byte(t.Stripped))
	head := []byte{0x80 | byte(track), byte(offset >> 8), byte(offset), 0}
	if simple {
		return element(0xA3, head, text)
	}
	return element(0xA0, element(0xA1, head, text), element(0x9B, number(uint64(line.End-line.Start))))
}

// One EBML element: its id, its size in 8 bytes, and its data.
func element(id uint64, data ...[]byte) []byte {
	body := bytes.Join(data, nil)
	out := number(id)
	out = binary.BigEndian.AppendUint64(out, 1<<56|uint64(len(body)))
	return append(out, body...)
}

// A number in as few bytes as hold it.
func number(value uint64) []byte {
	out := wide(value)
	for len(out) > 1 && out[0] == 0 {
		out = out[1:]
	}
	return out
}

func wide(value uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, value)
}

// MP4 is an mp4 file to build: each track's samples, two to a chunk, and the
// moov box after them.
type MP4 struct {
	Tracks []Track
	// Delay is an empty edit at the start of every track, in milliseconds.
	Delay int
	// Wide states the places of the chunks in 64 bits.
	Wide bool
}

// Bytes is the file.
func (m MP4) Bytes() []byte {
	file := box("ftyp", []byte("isom\x00\x00\x02\x00isommp42"))
	var traks []byte
	media := []byte{}
	first := len(file) + 8
	for _, track := range m.Tracks {
		samples, places := track.samples(first + len(media))
		media = append(media, samples...)
		traks = append(traks, m.trak(track, places)...)
	}
	file = append(file, box("mdat", media)...)
	return append(file, box("moov", box("mvhd", header(1000)), traks)...)
}

// The samples of a track with an empty one in each gap, and the place of
// each chunk.
func (t Track) samples(first int) (data []byte, places []int) {
	for i, sample := range t.timed() {
		if i%2 == 0 {
			places = append(places, first+len(data))
		}
		data = append(data, sample.data...)
	}
	return data, places
}

type sample struct {
	length int
	data   []byte
}

func (t Track) timed() []sample {
	var samples []sample
	at := 0
	for _, line := range t.Lines {
		if line.Start > at {
			samples = append(samples, sample{length: line.Start - at, data: []byte{0, 0}})
		}
		data := binary.BigEndian.AppendUint16(nil, uint16(len(line.Text)))
		samples = append(samples, sample{length: line.End - line.Start, data: append(data, line.Text...)})
		at = line.End
	}
	return samples
}

func (m MP4) trak(track Track, places []int) []byte {
	codec, language := track.Codec, track.Language
	if codec == "" {
		codec = "tx3g"
	}
	if language == "" {
		language = "und"
	}
	packed := uint16(language[0]-'a'+1)<<10 | uint16(language[1]-'a'+1)<<5 | uint16(language[2]-'a'+1)
	samples := track.timed()
	times, sizes := words(uint32(len(samples))), words(0, uint32(len(samples)))
	for _, sample := range samples {
		times = append(times, words(1, uint32(sample.length))...)
		sizes = append(sizes, words(uint32(len(sample.data)))...)
	}
	chunks, name := words(uint32(len(places))), "stco"
	if m.Wide {
		name = "co64"
	}
	for _, place := range places {
		if m.Wide {
			chunks = append(chunks, words(0)...)
		}
		chunks = append(chunks, words(uint32(place))...)
	}
	full := []byte{0, 0, 0, 0}
	tables := box("stbl",
		box("stsd", full, words(1), box(codec)),
		box("stts", full, times), box("stsz", full, sizes),
		box("stsc", full, words(1, 1, 2, 1)), box(name, full, chunks))
	media := box("mdia",
		box("mdhd", header(1000), binary.BigEndian.AppendUint16(nil, packed), []byte{0, 0}),
		box("minf", tables))
	edits := box("edts", box("elst", full, words(2, uint32(m.Delay), math.MaxUint32, 1<<16, 0, 0, 1<<16)))
	return box("trak", edits, media)
}

// The front of an mvhd or an mdhd box: the version and flags, two times, the
// ticks in a second, and the duration.
func header(scale uint32) []byte {
	return words(0, 0, 0, scale, 0)
}

func words(values ...uint32) []byte {
	var out []byte
	for _, value := range values {
		out = binary.BigEndian.AppendUint32(out, value)
	}
	return out
}

func box(name string, data ...[]byte) []byte {
	body := bytes.Join(data, nil)
	return bytes.Join([][]byte{words(uint32(len(body) + 8)), []byte(name), body}, nil)
}
