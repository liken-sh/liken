package subtitletracks_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	build "github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

// A track of three lines, in the order a film speaks them.
var spoken = []build.Line{
	{Start: 1000, End: 2500, Text: "The tide is early."},
	{Start: 61_250, End: 63_000, Text: "<i>Row!</i>\r\nRow for the light!"},
	{Start: 3_723_004, End: 3_725_000, Text: "Nobody keeps a lamp for us."},
}

var spokenCues = []subtitletracks.Cue{
	{Start: 1000, End: 2500, Text: "The tide is early."},
	{Start: 61_250, End: 63_000, Text: "<i>Row!</i>\nRow for the light!"},
	{Start: 3_723_004, End: 3_725_000, Text: "Nobody keeps a lamp for us."},
}

func open(t *testing.T, data []byte) *subtitletracks.File {
	t.Helper()
	file, err := subtitletracks.Open(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestATrackReadsFromEveryFormOfFile(t *testing.T) {
	for name, data := range map[string][]byte{
		"an index after the clusters":    build.Matroska{Tracks: []build.Track{{Lines: spoken}}}.Bytes(),
		"an index before the clusters":   build.Matroska{Tracks: []build.Track{{Lines: spoken}}, CuesFirst: true}.Bytes(),
		"simple blocks":                  build.Matroska{Tracks: []build.Track{{Lines: spoken}}, Simple: true}.Bytes(),
		"cluster headers of many sizes":  build.Uneven(build.Track{Lines: spoken}),
		"zlib blocks":                    build.Matroska{Tracks: []build.Track{{Lines: spoken, Compress: true}}}.Bytes(),
		"mp4 with 32-bit chunk places":   build.MP4{Tracks: []build.Track{{Lines: spoken}}}.Bytes(),
		"mp4 with 64-bit chunk places":   build.MP4{Tracks: []build.Track{{Lines: spoken}}, Wide: true}.Bytes(),
		"mp4 with the QuickTime codec":   build.MP4{Tracks: []build.Track{{Lines: spoken, Codec: "text"}}}.Bytes(),
		"the second of two text tracks":  build.Matroska{Tracks: []build.Track{{Lines: spoken}, {Lines: spoken}}}.Bytes(),
		"a track beside pictures of one": build.Matroska{Tracks: []build.Track{{Codec: "S_HDMV/PGS", Lines: spoken}, {Lines: spoken}}}.Bytes(),
	} {
		t.Run(name, func(t *testing.T) {
			file := open(t, data)

			cues, err := file.Cues(t.Context(), file.Tracks[len(file.Tracks)-1], 4)

			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cues, spokenCues) {
				t.Errorf("cues = %+v, want %+v", cues, spokenCues)
			}
		})
	}
}

func TestTheTracksSayWhatTheyAre(t *testing.T) {
	data := build.Matroska{Tracks: []build.Track{
		{Lines: spoken},
		{Language: "fre", LanguageBCP47: "fr-CA", Name: "Forcés", Forced: true, Lines: spoken[:1]},
		{Language: "und", HearingImpaired: true, Lines: spoken},
		{Language: "ger", Codec: "S_TEXT/ASS", Commentary: true, NoCues: true, Lines: spoken},
		{Codec: "S_VOBSUB", Lines: spoken},
		{Language: "dut", Compress: true, Twice: true, Lines: spoken},
	}}.Bytes()

	tracks := open(t, data).Tracks

	type described struct {
		language, name           string
		forced, heard, commented bool
		cues                     int
	}
	var got []described
	for _, track := range tracks {
		got = append(got, described{track.Language, track.Name, track.Forced, track.HearingImpaired, track.Commentary, track.Cues})
	}
	want := []described{
		{language: "eng", cues: 3},
		{language: "fr-CA", name: "Forcés", forced: true, cues: 1},
		{language: "und", heard: true, cues: 3},
		{language: "ger", commented: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("tracks = %+v, want %+v", got, want)
	}
}

func TestAnMP4TrackSaysItsLanguage(t *testing.T) {
	tracks := open(t, build.MP4{Tracks: []build.Track{{Language: "spa", Lines: spoken}}}.Bytes()).Tracks

	if len(tracks) != 1 || tracks[0].Language != "spa" {
		t.Errorf("tracks = %+v, want one in spa", tracks)
	}
}

func TestAnEmptyEditHoldsTheTrackBack(t *testing.T) {
	file := open(t, build.MP4{Tracks: []build.Track{{Lines: spoken}}, Delay: 400}.Bytes())

	cues, err := file.Cues(t.Context(), file.Tracks[0], 1)

	if err != nil || len(cues) == 0 || cues[0].Start != 1400 || cues[0].End != 2900 {
		t.Errorf("cues = %v, err = %v, want the first line at 1400 to 2900", cues, err)
	}
}

func TestABlockReadsAsItsPlainText(t *testing.T) {
	tests := []struct {
		name  string
		track build.Track
		want  string
	}{
		{name: "an event of SubStation", want: "Hold the line,\nthen run.",
			track: build.Track{Codec: "S_TEXT/ASS", Lines: []build.Line{{End: 1, Text: `7,0,Default,,0,0,0,,{\i1}Hold the line,\Nthen{\i0}\hrun.`}}}},
		{name: "bytes after a zero", want: "Hold.",
			track: build.Track{Codec: "S_TEXT/ASS", Lines: []build.Line{{End: 1, Text: "7,0,Default,,0,0,0,,Hold.\x00old bytes"}}}},
		{name: "a shape", want: "The lighthouse",
			track: build.Track{Codec: "S_TEXT/ASS", Lines: []build.Line{{End: 1, Text: `7,0,Sign,,0,0,0,,{\pos(1,2)\p1}m 0 0 l 9 9{\p0}The lighthouse`}}}},
		{name: "a brace that nothing closes", want: "a {b",
			track: build.Track{Codec: "S_TEXT/ASS", Lines: []build.Line{{End: 1, Text: `7,0,Sign,,0,0,0,,a {b`}}}},
		{name: "a blank line inside a cue", want: "One\nTwo",
			track: build.Track{Lines: []build.Line{{End: 1, Text: "One\n \nTwo\n\n"}}}},
		{name: "bytes that are not UTF-8", want: "caf\uFFFD",
			track: build.Track{Lines: []build.Line{{End: 1, Text: "caf\xe9"}}}},
		{name: "a prefix the file states once", want: "- Yes.",
			track: build.Track{Stripped: "- ", Lines: []build.Line{{End: 1, Text: "- Yes."}}}},
		{name: "a line longer than the first read", want: strings.Repeat("row ", 400) + "home",
			track: build.Track{Lines: []build.Line{{End: 1, Text: strings.Repeat("row ", 400) + "home"}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file := open(t, build.Matroska{Tracks: []build.Track{test.track}}.Bytes())

			cues, err := file.Cues(t.Context(), file.Tracks[0], 1)

			if err != nil || len(cues) != 1 || cues[0].Text != test.want {
				t.Errorf("cues = %+v, err = %v, want %q", cues, err, test.want)
			}
		})
	}
}

func TestUTF16TimedTextReadsAsItsWords(t *testing.T) {
	file := open(t, build.MP4{Tracks: []build.Track{{Lines: []build.Line{{End: 1, Text: "\xFE\xFF\x00O\x00k"}}}}}.Bytes())

	cues, err := file.Cues(t.Context(), file.Tracks[0], 1)

	if err != nil || len(cues) != 1 || cues[0].Text != "Ok" {
		t.Errorf("cues = %+v, err = %v, want Ok", cues, err)
	}
}

func TestATrackTheIndexDoesNotLocateIsAMiss(t *testing.T) {
	for name, track := range map[string]build.Track{
		"no cues":             {Lines: spoken, NoCues: true},
		"no place in cluster": {Lines: spoken, NoPlaces: true},
	} {
		t.Run(name, func(t *testing.T) {
			file := open(t, build.Matroska{Tracks: []build.Track{track}}.Bytes())

			_, err := file.Cues(t.Context(), file.Tracks[0], 1)

			if !errors.Is(err, subtitletracks.ErrNoIndex) || file.Tracks[0].Cues != 0 {
				t.Errorf("err = %v with %d cues, want ErrNoIndex", err, file.Tracks[0].Cues)
			}
		})
	}
}

func TestAnotherFileIsNoVideo(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":                 {},
		"text":                  []byte("1\n00:00:01,000 --> 00:00:02,000\nHello.\n"),
		"a header and no more":  build.Matroska{}.Bytes()[:20],
		"an mp4 with no tracks": []byte("\x00\x00\x00\x0cftypisom"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := subtitletracks.Open(t.Context(), bytes.NewReader(data), int64(len(data)))

			if !errors.Is(err, subtitletracks.ErrFormat) {
				t.Errorf("err = %v, want ErrFormat", err)
			}
		})
	}
}

// A volume that fails is not a damaged file, so the caller must be able to
// tell the two apart.
type failing struct{ err error }

func (f failing) ReadAt([]byte, int64) (int, error) { return 0, f.err }

func TestAFailedReadIsTheErrorOfTheVolume(t *testing.T) {
	refused := errors.New("the server went away")

	_, err := subtitletracks.Open(t.Context(), failing{err: refused}, 1<<30)

	if !errors.Is(err, refused) || errors.Is(err, subtitletracks.ErrFormat) {
		t.Errorf("err = %v, want the volume's own", err)
	}
}

func TestAStoppedReadIsTheErrorOfTheStop(t *testing.T) {
	file := open(t, build.Matroska{Tracks: []build.Track{{Lines: spoken}}}.Bytes())
	stopped, stop := context.WithCancel(t.Context())
	stop()

	_, err := file.Cues(stopped, file.Tracks[0], 2)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestSubRipWritesTheCuesAsAFile(t *testing.T) {
	got := string(subtitletracks.SubRip(spokenCues))

	want := "1\n00:00:01,000 --> 00:00:02,500\nThe tide is early.\n\n" +
		"2\n00:01:01,250 --> 00:01:03,000\n<i>Row!</i>\nRow for the light!\n\n" +
		"3\n01:02:03,004 --> 01:02:05,000\nNobody keeps a lamp for us.\n\n"
	if got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
}

// The largest allocation one read asks for, which a damaged size must not
// raise. The reader reads several blocks at once.
type measured struct {
	io.ReaderAt
	largest atomic.Int64
}

func (m *measured) ReadAt(data []byte, offset int64) (int, error) {
	for held := m.largest.Load(); int64(len(data)) > held && !m.largest.CompareAndSwap(held, int64(len(data))); {
		held = m.largest.Load()
	}
	return m.ReaderAt.ReadAt(data, offset)
}

func FuzzOpen(f *testing.F) {
	f.Add(build.Matroska{Tracks: []build.Track{{Lines: spoken}, {Codec: "S_TEXT/ASS", Lines: spoken}}}.Bytes())
	f.Add(build.Matroska{Tracks: []build.Track{{Lines: spoken, Compress: true}}, CuesFirst: true, Simple: true}.Bytes())
	f.Add(build.Matroska{Tracks: []build.Track{{Lines: spoken, Stripped: "- "}}}.Bytes())
	f.Add(build.MP4{Tracks: []build.Track{{Lines: spoken}}}.Bytes())
	f.Add(build.MP4{Tracks: []build.Track{{Lines: spoken}}, Delay: 400, Wide: true}.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		from := &measured{ReaderAt: bytes.NewReader(data)}
		file, err := subtitletracks.Open(t.Context(), from, int64(len(data)))
		if err == nil {
			for _, track := range file.Tracks {
				cues, _ := file.Cues(t.Context(), track, 2)
				subtitletracks.SubRip(cues)
			}
		}
		if from.largest.Load() > int64(max(len(data), 1)) {
			t.Errorf("a read of %d bytes from a file of %d", from.largest.Load(), len(data))
		}
	})
}
