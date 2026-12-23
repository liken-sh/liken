package main

// The tone mapping of the tiles of an HDR video: which videos get it, and how
// a volume with tiles from before it gets new ones.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The filters every tile had before the tone mapping, which an SDR video
// keeps.
const plainTileFilters = "-vf fps=1/10,scale=320:-2,tile=10x10 "

// The video stream of each kind of source.
var (
	sdrStream = probedStream{Kind: fileTypeVideo, Codec: "h264", Width: 1920, Height: 1080, Depth: 8,
		Color: probedColor{Primaries: "bt709", Transfer: "bt709", Space: "bt709"}}
	hdr10Stream = probedStream{Kind: fileTypeVideo, Codec: "hevc", Width: 3840, Height: 2160, Depth: 10,
		Color: probedColor{Primaries: "bt2020", Transfer: transferPQ, Space: "bt2020nc"}}
	profile5Stream = probedStream{Kind: fileTypeVideo, Codec: "hevc", Width: 3840, Height: 2160, Depth: 10,
		DolbyVision: true}
)

// stream returns a copy of the stream with one change.
func (s probedStream) with(change func(*probedStream)) probedStream {
	change(&s)
	return s
}

// probeTrickplayVideo writes the probe's record of the video that
// seedTrickplayItem put on the volume.
func probeTrickplayVideo(t *testing.T, root string, streams ...probedStream) {
	t.Helper()
	video := filepath.Join(root, trickplayFolder, trickplayFile)
	size, modified, err := statFile(video)
	if err != nil {
		t.Fatal(err)
	}
	writeFactLedger(t, filepath.Join(root, trickplayFolder), factProbe, likenLedger{Probes: []probedFile{{
		Path: trickplayFile, Size: size, Modified: modified, Duration: 1050, Streams: streams}}})
}

func TestTheWorkerMapsTheTonesOfAnHDRVideoAlone(t *testing.T) {
	hlg := hdr10Stream.with(func(s *probedStream) { s.Color.Transfer = transferHLG })
	cases := []struct {
		name    string
		streams []probedStream
		// What the filters hold, and empty where they are the plain ones.
		want string
	}{
		{name: "SDR", streams: []probedStream{sdrStream}},
		{name: "no record of the video"},
		{name: "no color tags", streams: []probedStream{sdrStream.with(func(s *probedStream) {
			s.Color, s.Depth = probedColor{}, 10
		})}},
		{name: "HDR10", streams: []probedStream{hdr10Stream},
			want: "scale=320:-2,setparams=color_trc=smpte2084:color_primaries=bt2020:colorspace=bt2020nc,zscale=t=linear"},
		{name: "HLG", streams: []probedStream{hlg},
			want: "setparams=color_trc=arib-std-b67:color_primaries=bt2020:colorspace=bt2020nc,zscale=t=linear"},
		{name: "HDR10 with no primaries and no matrix", streams: []probedStream{hdr10Stream.with(func(s *probedStream) {
			s.Color.Primaries, s.Color.Space = "", ""
		})}, want: "color_primaries=bt2020:colorspace=bt2020nc,zscale=t=linear"},
		{name: "HDR10 with a matrix no HDR video uses", streams: []probedStream{hdr10Stream.with(func(s *probedStream) {
			s.Color.Space = "bt470bg"
		})}, want: "colorspace=bt2020nc,zscale=t=linear"},
		{name: "Dolby Vision on HDR10", streams: []probedStream{hdr10Stream.with(func(s *probedStream) {
			s.DolbyVision = true
		})}, want: "setparams=color_trc=smpte2084"},
		{name: "Dolby Vision profile 5", streams: []probedStream{profile5Stream}, want: "colorchannelmixer="},
		{name: "Dolby Vision on SDR", streams: []probedStream{sdrStream.with(func(s *probedStream) {
			s.DolbyVision = true
		})}},
		{name: "8-bit Dolby Vision with no color tags", streams: []probedStream{sdrStream.with(func(s *probedStream) {
			s.DolbyVision, s.Color = true, probedColor{}
		})}},
		{name: "a small HDR stream after the SDR one", streams: []probedStream{sdrStream,
			hdr10Stream.with(func(s *probedStream) { s.Width, s.Height = 640, 360 })}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			item := seedTrickplayItem(t, root, 1050*time.Second)
			if test.streams != nil {
				probeTrickplayVideo(t, root, test.streams...)
			}
			seedRenderNodes(t)
			record := standInFFmpegRecordingArguments(t)
			work, _ := testFactWorker(t, trickplayWorker, libraryKindMovies, root)

			work.trickplayOne(t.Context(), item)

			got := readFileString(t, record)
			if plain := strings.Contains(got, plainTileFilters); plain != (test.want == "") {
				t.Errorf("ffmpeg ran with %q, plain filters %v", got, plain)
			}
			if !strings.Contains(got, test.want) {
				t.Errorf("ffmpeg ran with %q, want it to hold %q", got, test.want)
			}
		})
	}
}

// The first bytes of a sheet that ffmpeg wrote, and of one that another
// encoder wrote.
const (
	ffmpegSheet = "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xfe\x00\x10Lavc62.11.100\x00"
	otherSheet  = "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xdb"
)

// Which tiles the worker makes again when it reaches a video that has some.
// It makes only the tiles that ffmpeg made without the current tone mapping,
// and only those of an HDR video. The next attempt is of the current version
// either way, so the walk does not open the gap again.
func TestWhichTilesTheWorkerMakesAgain(t *testing.T) {
	cases := []struct {
		name   string
		stream probedStream
		sheet  string
		held   int
		again  bool
	}{
		{name: "HDR from before the tone mapping", stream: hdr10Stream, sheet: ffmpegSheet, again: true},
		{name: "profile 5 from before the tone mapping", stream: profile5Stream, sheet: ffmpegSheet, again: true},
		{name: "HDR of the current version", stream: hdr10Stream, sheet: ffmpegSheet, held: toneMapping},
		{name: "HDR from another tool", stream: hdr10Stream, sheet: otherSheet},
		{name: "SDR", stream: sdrStream, sheet: ffmpegSheet},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			item := seedTrickplayItem(t, root, 1050*time.Second)
			probeTrickplayVideo(t, root, test.stream)
			held := filepath.Join(trickplayTilesUnder(root), "0.jpg")
			writeFile(t, held, test.sheet)
			writeFactLedger(t, filepath.Join(root, trickplayFolder), factTrickplay, likenLedger{Attempts: []likenAttempt{
				{Path: trickplayFile, At: ledgerTime, Result: attemptFound, ToneMapping: test.held}}})
			standInFFmpeg(t, 2)
			work, _ := testFactWorker(t, trickplayWorker, libraryKindMovies, root)

			work.trickplayOne(t.Context(), item)

			if again := readFileString(t, held) != test.sheet; again != test.again {
				t.Errorf("made again = %v, want %v", again, test.again)
			}
			attempt := artLedger(t, filepath.Join(root, trickplayFolder), factTrickplay).Attempts[0]
			if attempt.Result != attemptFound || attempt.ToneMapping != toneMapping {
				t.Errorf("attempt = %+v, want found at version %d", attempt, toneMapping)
			}
		})
	}
}

// A decode that fails leaves the earlier tiles, because gray thumbnails still
// help a person more than none.
func TestTilesStayWhenTheirNewDecodeFails(t *testing.T) {
	root := t.TempDir()
	item := seedTrickplayItem(t, root, 1050*time.Second)
	probeTrickplayVideo(t, root, hdr10Stream)
	held := filepath.Join(trickplayTilesUnder(root), "0.jpg")
	writeFile(t, held, ffmpegSheet)
	standInFFmpeg(t, -1)
	work, _ := testFactWorker(t, trickplayWorker, libraryKindMovies, root)

	work.trickplayOne(t.Context(), item)

	if readFileString(t, held) != ffmpegSheet {
		t.Error("the failed decode took the tiles the video had")
	}
	attempt := artLedger(t, filepath.Join(root, trickplayFolder), factTrickplay).Attempts[0]
	if attempt.Result != attemptNothing || attempt.ToneMapping != 0 {
		t.Errorf("attempt = %+v, want a miss with no version", attempt)
	}
}

// The walk opens the gap of an HDR video whose tiles predate the tone
// mapping. The video keeps its tiles in the catalog until the worker has
// better ones, so its seek bar still shows a picture.
func TestTheWalkOpensTheGapOfTilesWithoutToneMapping(t *testing.T) {
	cases := []struct {
		name   string
		stream probedStream
		held   int
		want   int
	}{
		{name: "HDR10", stream: hdr10Stream, want: 1},
		{name: "Dolby Vision profile 5", stream: profile5Stream, want: 1},
		{name: "HDR10 of the current version", stream: hdr10Stream, held: toneMapping},
		{name: "SDR", stream: sdrStream},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			episode := seedEnrichedEpisode(t)
			probe := artLedger(t, episode.season, factProbe)
			probe.Probes[0].Streams = []probedStream{test.stream}
			writeFactLedger(t, episode.season, factProbe, probe)
			tiles := artLedger(t, episode.season, factTrickplay)
			tiles.Attempts[0].ToneMapping = test.held
			writeFactLedger(t, episode.season, factTrickplay, tiles)
			catalog, _ := newSQLiteCatalog(t)

			episode.rescan(t, catalog)

			if got := gapsOf(t, catalog)[factTrickplay]; got != test.want {
				t.Errorf("trickplay gap = %d, want %d", got, test.want)
			}
			for _, row := range readFolder(episode.scan(), episode.series).files {
				if row.Path == episode.path && row.Trickplay == "" {
					t.Error("the video lost its tiles in the catalog")
				}
			}
		})
	}
}

// A sheet that is not there was not made by ffmpeg, so the worker never
// replaces a directory it cannot read.
func TestADirectoryWithNoSheetIsNotFFmpegs(t *testing.T) {
	target := filepath.Join(t.TempDir(), "One (2001)"+trickplayExtension)
	if err := os.MkdirAll(filepath.Join(target, trickplayTilesFolder()), 0o755); err != nil {
		t.Fatal(err)
	}
	if tiledByFFmpeg(target) {
		t.Error("an empty directory reads as ffmpeg's")
	}
}
