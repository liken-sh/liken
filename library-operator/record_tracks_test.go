package main

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	build "github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

// The text subtitle tracks of whole files, of damaged ones, and of ones that
// end too early.
func TestTheRecordedTracksAreCurrent(t *testing.T) {
	type track struct {
		Language        string `json:"language"`
		Name            string `json:"name"`
		Forced          bool   `json:"forced"`
		HearingImpaired bool   `json:"hearing_impaired"`
		Commentary      bool   `json:"commentary"`
		Cues            int    `json:"cues"`
		Miss            string `json:"miss"`
		Text            string `json:"text"`
	}
	type answer struct {
		Data   []byte  `json:"data"`
		Size   int     `json:"size"`
		Miss   string  `json:"miss"`
		Tracks []track `json:"tracks"`
	}
	why := func(err error) string {
		var corrupt flate.CorruptInputError
		switch {
		case err == nil:
			return ""
		case errors.Is(err, zlib.ErrHeader), errors.Is(err, zlib.ErrChecksum), errors.Is(err, zlib.ErrDictionary),
			errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF), errors.As(err, &corrupt):
			return subtitletracks.ErrFormat.Error() + ": a block that can't be decompressed"
		}
		return err.Error()
	}
	random := recordedRandom("tracks")
	whole := videosWithText()
	var answers []answer
	for at := range len(whole) + generatedCases(90) {
		made := answer{Tracks: []track{}}
		if at < len(whole) {
			made.Data = whole[at]
			made.Size = len(made.Data)
		} else {
			made.Data = damagedVideo(random, oneOf(random, whole...))
			made.Size = len(made.Data)
			if random.IntN(8) == 0 {
				made.Size += random.IntN(400)
			}
		}
		file, err := subtitletracks.Open(t.Context(), bytes.NewReader(made.Data), int64(made.Size))
		made.Miss = why(err)
		if err == nil {
			for _, one := range file.Tracks {
				cues, err := file.Cues(t.Context(), one, 1)
				made.Tracks = append(made.Tracks, track{Language: one.Language, Name: one.Name, Forced: one.Forced, HearingImpaired: one.HearingImpaired,
					Commentary: one.Commentary, Cues: one.Cues, Miss: why(err), Text: string(subtitletracks.SubRip(cues))})
			}
		}
		answers = append(answers, made)
	}
	keepCases(t, "subtitles/tracks.jsonl", answers)
}

// Small changes, and a number of the index as another one.
func damagedVideo(random *rand.Rand, data []byte) []byte {
	if len(data) == 0 || random.IntN(3) == 0 {
		return damaged(random, data)
	}
	out := bytes.Clone(data)
	for range 1 + random.IntN(3) {
		out[random.IntN(len(out))] = oneOf(random, 0, 1, 2, 0x7f, 0x80, 0x81, 0xff, byte(random.IntN(256)))
	}
	return out
}

func videosWithText() [][]byte {
	spoken := []build.Line{{Start: 1000, End: 2500, Text: "The tide is out."}, {Start: 61_000, End: 62_000, Text: "  <i>Who</i>\r\n\r\n goes\rthere? \x00old"},
		{Start: 50_000, End: 51_000, Text: "caf\xe9\xe9 \u00a0"}, {Start: 3_700_000, End: 3_700_500, Text: "\u3042"}}
	events := []build.Line{{Start: 0, End: 900, Text: "0,0,Default,,0,0,0,,One\\Ntwo\\hthree, {\\i1}four{\\i0} {open"},
		{Start: 1000, End: 2000, Text: "1,0,Default,,0,0,0,,{\\p1}m 0 0 l 1 1{\\p0}Words{\\pos(1,2)\\p0 2}drawn{\\pbo3\\p00 }again"}, {Start: 3000, End: 4000, Text: "no fields"}}
	wide := append([]byte{0xFE, 0xFF}, 0, 'H', 0xD8, 0x3D, 0xDE, 0, 0xD8, 0, 0, 'i', 0, 0, 0, 'x')
	timed := []build.Line{{Start: 0, End: 1000, Text: "One\x00two"}, {Start: 1500, End: 2500, Text: string(wide)},
		{Start: 3000, End: 4000, Text: "\xff\xfeH\x00i\x00!"}, {Start: 5000, End: 6000, Text: ""}}
	return [][]byte{
		build.Matroska{Tracks: []build.Track{{Lines: spoken, Name: "English", Forced: true}, {Codec: "S_TEXT/ASS", Lines: events, Language: "jpn", HearingImpaired: true}}}.Bytes(),
		build.Matroska{Tracks: []build.Track{{Lines: spoken, LanguageBCP47: "en-US", Commentary: true}}, CuesFirst: true, Simple: true}.Bytes(),
		build.Matroska{Tracks: []build.Track{{Lines: spoken, Compress: true}, {Lines: spoken, Compress: true, Twice: true}}}.Bytes(),
		build.Matroska{Tracks: []build.Track{{Lines: spoken[:1], Stripped: "T"}, {Lines: spoken, NoCues: true}, {Lines: spoken, NoPlaces: true}}}.Bytes(),
		build.Uneven(build.Track{Lines: spoken}),
		build.MP4{Tracks: []build.Track{{Lines: timed, Language: "eng", Name: "Sub"}, {Lines: timed, Codec: "text"}}, Delay: 400}.Bytes(),
		build.MP4{Tracks: []build.Track{{Lines: timed}}, Wide: true}.Bytes(),
		[]byte("RIFF, which is another container"), {}, []byte("\x00\x00\x00\x08ftyp"),
	}
}
