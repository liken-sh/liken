package subtitletracks_test

// limits_test.go reads small files that ask for much: a few kilobytes that
// name one large block thousands of times, or that state a size of gigabytes.
// Each test measures what a limit is there to protect, which is the memory the
// container has and the time and the reads that one file can take.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	build "github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

const mebibyte = 1 << 20

// sparse is a file that holds data at its front and zeros after it, so a test
// has a file of any size without its bytes. It counts what a reader asks for.
type sparse struct {
	data  []byte
	asked atomic.Int64
}

func (s *sparse) ReadAt(into []byte, offset int64) (int, error) {
	s.asked.Add(int64(len(into)))
	clear(into)
	if offset < int64(len(s.data)) {
		copy(into, s.data[offset:])
	}
	return len(into), nil
}

// Reads every track of a file, and says how much memory the read allocated in
// all, how much of it is still held with the cues, and how many bytes it asked
// the file for.
type cost struct {
	allocated, held, asked int64
	cues                   int
	err                    error
}

func costOf(t *testing.T, data []byte, size int64) cost {
	t.Helper()
	file := &sparse{data: data}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	var spent cost
	var all [][]subtitletracks.Cue
	held, err := subtitletracks.Open(t.Context(), file, size)
	spent.err = err
	if err == nil {
		for _, track := range held.Tracks {
			cues, err := held.Cues(t.Context(), track, 4)
			all = append(all, cues)
			spent.cues += len(cues)
			if spent.err == nil {
				spent.err = err
			}
		}
	}

	runtime.ReadMemStats(&after)
	spent.allocated = int64(after.TotalAlloc - before.TotalAlloc)
	runtime.GC()
	runtime.ReadMemStats(&after)
	spent.held = int64(after.HeapAlloc) - int64(before.HeapAlloc)
	spent.asked = file.asked.Load()
	runtime.KeepAlive(all)
	runtime.KeepAlive(held)
	return spent
}

// An mp4 text track whose one time entry stands for a number of samples.
func manySamples(samples uint32, place uint32) []byte {
	return timedSamples(samples, place, build.Words(0, 1, samples, 1))
}

func timedSamples(samples uint32, place uint32, times []byte) []byte {
	header := build.Words(0, 0, 0, 1000, 0, 0)
	return build.Box("trak", build.Box("mdia", build.Box("mdhd", header), build.Box("minf", build.Box("stbl",
		build.Box("stsd", build.Words(0, 1), build.Box("tx3g")),
		build.Box("stts", times),
		build.Box("stsz", build.Words(0, 4, samples)),
		build.Box("stsc", build.Words(0, 1, 1, samples, 1)),
		build.Box("stco", build.Words(0, 1, place))))))
}

func mp4Of(traks ...[]byte) []byte {
	return append(build.Box("ftyp", []byte("isom")), build.Box("moov", traks...)...)
}

func TestASmallFileCannotTakeTheMemoryOfTheContainer(t *testing.T) {
	prefixed := build.Track{Stripped: "- "}.Entry(2)
	letter := []byte("a" + strings.Repeat(" ", mebibyte-10))
	tests := []struct {
		name string
		data []byte
		// The size the file has, where it is not the length of data.
		size                   int64
		allocated, held, asked int64
	}{
		{name: "a compressed block that thousands of cues name",
			data: build.Shared(build.Track{Compress: true}, letter, 3000), allocated: 400 * mebibyte, held: mebibyte, asked: 8 * mebibyte},
		{name: "a small block that decompresses to a hundred megabytes",
			data: build.Shared(build.Track{Compress: true}, bytes.Repeat(letter, 100), 1), allocated: 8 * mebibyte, held: mebibyte, asked: mebibyte},
		{name: "a small prefix in a large list of tracks",
			data:      build.Segment(build.Element(0x1654AE6B, build.Element(0xEC, bytes.Repeat(letter, 12)), prefixed), build.Element(0x1F43B675)),
			allocated: 40 * mebibyte, held: mebibyte, asked: 16 * mebibyte},
		{name: "large blocks with one letter in each",
			data: build.Shared(build.Track{Compress: true}, letter, 24), allocated: 400 * mebibyte, held: mebibyte, asked: mebibyte},
		{name: "a large block that thousands of cues name",
			data: build.Shared(build.Track{}, letter, 3000), allocated: 400 * mebibyte, held: 3 * mebibyte, asked: 70 * mebibyte},
		{name: "a large prefix that every block takes",
			data: build.Shared(build.Track{Stripped: string(letter)}, letter, 3000), allocated: 400 * mebibyte, held: 3 * mebibyte, asked: 8 * mebibyte},
		{name: "hundreds of mp4 tracks of tens of thousands of samples",
			data: mp4Of(bytes.Repeat(manySamples(50_000, 0), 200)), allocated: 60 * mebibyte, held: 16 * mebibyte, asked: 160 * mebibyte},
		{name: "an mp4 sample of a gigabyte",
			data: mp4Of(bytes.Replace(manySamples(1, 0), build.Words(0, 4, 1), build.Words(0, 1<<30, 1), 1)), size: 1 << 31,
			allocated: mebibyte, held: mebibyte, asked: mebibyte},
		{name: "a moov box of a gigabyte",
			data: append(build.Box("ftyp", []byte("isom")), append(build.Words(1<<30), "moov"...)...), size: 1 << 31,
			allocated: mebibyte, held: mebibyte, asked: mebibyte},
		{name: "lines past the text of any film",
			data: build.Shared(build.Track{}, []byte(strings.Repeat("row ", 1000)), 4000), allocated: 100 * mebibyte, held: mebibyte, asked: 40 * mebibyte},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			spent := costOf(t, test.data, max(test.size, int64(len(test.data))))

			t.Logf("a file of %d KiB: allocated %d MiB, held %d KiB, asked for %d MiB, %d cues, %v", len(test.data)>>10,
				spent.allocated>>20, spent.held>>10, spent.asked>>20, spent.cues, spent.err)
			if spent.allocated > test.allocated || spent.held > test.held || spent.asked > test.asked {
				t.Errorf("want at most %d MiB allocated, %d KiB held, and %d MiB asked for", test.allocated>>20, test.held>>10, test.asked>>20)
			}
			if spent.err != nil && !errors.Is(spent.err, subtitletracks.ErrFormat) && !errors.Is(spent.err, subtitletracks.ErrNoIndex) {
				t.Errorf("err = %v, want a miss", spent.err)
			}
		})
	}
}

// Four elements of the head, each under any limit of its own.
func TestTheHeadOfAFileHasOneLimit(t *testing.T) {
	const each = 20 * mebibyte
	place := func(id uint64, at uint32) []byte {
		return build.Element(0x4DBB, build.Element(0x53AB, build.Words(uint32(id))), build.Element(0x53AC, build.Words(at)))
	}
	ids := []uint64{0x1549A966, 0x1654AE6B, 0x1C53BB6B}
	var seeks []byte
	for i, id := range ids {
		seeks = append(seeks, place(id, uint32(mebibyte+i*2*each))...)
	}
	front := build.Segment(build.Element(0x114D9B74, seeks), []byte{0x1F, 0x43, 0xB6, 0x75, 0x81, 0})
	segment := int64(len(front) - len(build.Element(0x114D9B74, seeks)) - 6)
	// The segment runs to the end of the file, whatever its size says.
	file := &placed{sparse: sparse{data: front}, at: map[int64][]byte{}}
	for i, id := range ids {
		file.at[segment+int64(mebibyte+i*2*each)] = append(build.Words(uint32(id)), append([]byte{0x08}, build.Words(0, 0)...)...)
		copy(file.at[segment+int64(mebibyte+i*2*each)][4:], append([]byte{0x01, 0, 0, 0}, build.Words(each)...))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	_, err := subtitletracks.Open(t.Context(), file, 1<<30)

	runtime.ReadMemStats(&after)
	if spent := (after.TotalAlloc - before.TotalAlloc) >> 20; spent > 20 {
		t.Errorf("the head took %d MiB, want one limit for all of it", spent)
	}
	if !errors.Is(err, subtitletracks.ErrFormat) {
		t.Errorf("err = %v, want a miss", err)
	}
}

// placed is a sparse file with more bytes at some of its places.
type placed struct {
	sparse
	at map[int64][]byte
}

func (p *placed) ReadAt(into []byte, offset int64) (int, error) {
	if data, held := p.at[offset]; held {
		clear(into)
		copy(into, data)
		return len(into), nil
	}
	return p.sparse.ReadAt(into, offset)
}

var _ io.ReaderAt = (*placed)(nil)

func manyLines(count int) []build.Line {
	lines := make([]build.Line, count)
	for at := range lines {
		lines[at] = build.Line{Start: at * 100, End: at*100 + 50, Text: "Hello there."}
	}
	return lines
}

// One track that is over a limit, or whose tables are damaged, takes no other
// track with it.
func TestATrackPastItsLimitLeavesTheOthers(t *testing.T) {
	large := build.Track{Codec: "S_TEXT/ASS", Language: "jpn", Lines: manyLines(60_001)}
	speech := build.Track{Language: "eng", Lines: spoken}
	unscaled := bytes.Replace(manySamples(3, 0), build.Words(0, 0, 0, 1000), build.Words(0, 0, 0, 0), 1)
	whole := build.MP4{Tracks: []build.Track{speech}}.Bytes()
	moov := bytes.Index(whole, []byte("moov")) - 4
	mixed := append(bytes.Clone(whole[:moov]), build.Box("moov", unscaled, manySamples(60_001, 0), whole[moov+8:])...)
	for name, data := range map[string][]byte{
		"a Matroska track of typeset signs": build.Matroska{Tracks: []build.Track{speech, large}}.Bytes(),
		"mp4 tracks with damaged tables":    mixed,
	} {
		t.Run(name, func(t *testing.T) {
			file := open(t, data)

			read, refused := 0, 0
			for _, track := range file.Tracks {
				cues, err := file.Cues(t.Context(), track, 4)
				if errors.Is(err, subtitletracks.ErrFormat) && track.Err != nil && track.Cues == 0 {
					refused++
				}
				if slices.Equal(cues, spokenCues) {
					read++
				}
			}

			if read != 1 || refused != len(file.Tracks)-1 || refused == 0 {
				t.Errorf("%d tracks read and %d are refused of %d, want all but one refused", read, refused, len(file.Tracks))
			}
		})
	}
}

// The tracks of a file share one budget. A track that is refused before the
// reader lists its samples takes nothing from it, and one that is refused after
// that has done its work.
func TestTheTracksOfAFileShareTheirLines(t *testing.T) {
	const each = 59_000
	// A track that is refused after the first of its two entries.
	halves := timedSamples(2*each, 0, build.Words(0, 2, each, 1, each, 1))
	file := open(t, mp4Of(manySamples(each, 0), halves, bytes.Repeat(manySamples(each, 0), 2), manySamples(60_001, 0), manySamples(each/2, 0)))

	var got []int
	for _, track := range file.Tracks {
		got = append(got, track.Cues)
	}

	if want := []int{each, 0, 0, 0, 0, each / 2}; !slices.Equal(got, want) {
		t.Errorf("lines = %v, want %v", got, want)
	}
}

func TestAFewDamagedBlocksLoseOnlyTheirLines(t *testing.T) {
	tests := []struct {
		name           string
		lines, damaged int
		want           int
		lost           bool
	}{
		{name: "one of a thousand", lines: 1000, damaged: 1, want: 999},
		{name: "one in twenty", lines: 1000, damaged: 50, want: 950},
		{name: "more than one in twenty", lines: 1000, damaged: 51, lost: true},
		{name: "the only one", lines: 1, damaged: 1, lost: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := build.Matroska{Tracks: []build.Track{{Lines: manyLines(test.lines)}}}.Bytes()
			at := 0
			for range test.damaged {
				at += bytes.Index(data[at:], []byte("Hello there.")) + 1
				// The flags of the block then say that it has several frames.
				data[at-2] = 0x06
			}
			file := open(t, data)

			cues, err := file.Cues(t.Context(), file.Tracks[0], 4)

			if len(cues) != test.want || errors.Is(err, subtitletracks.ErrFormat) != test.lost {
				t.Errorf("%d lines and %v, want %d lines, and lost = %v", len(cues), err, test.want, test.lost)
			}
		})
	}
}

// Each of these is one line of the track, and the rest of the track is good.
func TestADamagedCueLosesOnlyItsLine(t *testing.T) {
	speech := manyLines(30)
	matroska := build.Matroska{Tracks: []build.Track{{Lines: speech}}}.Bytes()
	owner := bytes.Clone(matroska)
	owner[bytes.Index(owner, []byte("Hello there."))-4] = 0x83
	mp4 := build.MP4{Tracks: []build.Track{{Lines: speech}}}.Bytes()
	large := bytes.Clone(mp4)
	// The first size in the table is the first line's, because the track
	// starts with it.
	copy(large[bytes.Index(large, []byte("stsz"))+16:], build.Words(40*mebibyte))
	for name, data := range map[string][]byte{"a block of another track": owner, "a sample of 40 megabytes": large} {
		t.Run(name, func(t *testing.T) {
			file, err := subtitletracks.Open(t.Context(), &sparse{data: data}, 1<<31)
			if err != nil {
				t.Fatal(err)
			}

			cues, err := file.Cues(t.Context(), file.Tracks[0], 4)

			if err != nil || len(cues) != len(speech)-1 {
				t.Errorf("%d lines and %v, want %d", len(cues), err, len(speech)-1)
			}
		})
	}
}

// A track costs its own memory, whatever it holds, so the count of them is
// part of the budget. Neither file is a video that a person has.
func TestAFileOfMillionsOfTracksIsAMiss(t *testing.T) {
	tiny := build.Element(0xAE, build.Element(0x83, []byte{0x11}), build.Element(0x86, []byte("S_ASS")))
	for name, data := range map[string][]byte{
		"Matroska tracks": build.Segment(build.Element(0x1654AE6B, bytes.Repeat(tiny, 15*mebibyte/len(tiny))), build.Element(0x1F43B675)),
		"mp4 tracks":      mp4Of(bytes.Repeat(manySamples(0, 0), 60_000)),
	} {
		t.Run(name, func(t *testing.T) {
			spent := costOf(t, data, int64(len(data)))

			t.Logf("a file of %d KiB: held %d KiB, %v", len(data)>>10, spent.held>>10, spent.err)
			if spent.held > mebibyte || !errors.Is(spent.err, subtitletracks.ErrFormat) {
				t.Errorf("held %d KiB and %v, want a miss", spent.held>>10, spent.err)
			}
		})
	}
}

// The list of places in the head can name a place for any number of elements,
// and the reader goes to four.
func TestALongListOfPlacesTakesLittleMemory(t *testing.T) {
	var places []byte
	for at := range 480_000 {
		id := []byte{byte(at>>16) | 0x10, byte(at >> 8), byte(at)}
		places = append(places, build.Element(0x4DBB, build.Element(0x53AB, id), build.Element(0x53AC, []byte{1}))...)
	}
	data := build.Segment(build.Element(0x114D9B74, places), build.Element(0x1654AE6B), build.Element(0x1F43B675))

	spent := costOf(t, data, int64(len(data)))

	t.Logf("a list of %d MiB took %d MiB, %v", len(places)>>20, spent.allocated>>20, spent.err)
	if spent.allocated > 20*mebibyte {
		t.Errorf("a list of %d MiB took %d MiB", len(places)>>20, spent.allocated>>20)
	}
}

// Each track states the most lines that one can have, and then a time that no
// video has. The work of the ones before it counts against the file.
func TestDamagedTracksSpendTheBudgetOfTheFile(t *testing.T) {
	damaged := timedSamples(59_001, 0, build.Words(0, 2, 59_000, 0, 1, 1<<32-1))
	data := mp4Of(bytes.Repeat(damaged, 200))

	spent := costOf(t, data, int64(len(data)))

	if spent.allocated > 20*mebibyte {
		t.Errorf("the open allocated %d MiB, want the lines of one file", spent.allocated>>20)
	}
}

func TestTheOpenOfAnMP4FileEndsWithItsContext(t *testing.T) {
	reason := errors.New("the time is over")
	data := mp4Of(manySamples(1, 0))
	ctx, cancel := context.WithCancelCause(t.Context())

	_, err := subtitletracks.Open(ctx, endsAfter{ReaderAt: bytes.NewReader(data), offset: 12, end: func() { cancel(reason) }}, int64(len(data)))

	if !errors.Is(err, reason) {
		t.Errorf("err = %v, want %v", err, reason)
	}
}

// endsAfter calls end once a read past an offset has its bytes.
type endsAfter struct {
	io.ReaderAt
	offset int64
	end    func()
}

func (e endsAfter) ReadAt(into []byte, offset int64) (int, error) {
	read, err := e.ReaderAt.ReadAt(into, offset)
	if offset > e.offset {
		e.end()
	}
	return read, err
}
