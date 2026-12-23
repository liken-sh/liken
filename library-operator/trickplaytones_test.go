package main

// The tone mapping of the tiles of an HDR video: which videos get it, and how
// a volume with tiles from before it gets new ones.

import (
	"context"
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
		{name: "ICtCp with primaries that zscale has no ICtCp for", streams: []probedStream{hdr10Stream.with(func(s *probedStream) {
			s.Color.Primaries, s.Color.Space = "smpte432", "ictcp"
		})}, want: "color_primaries=bt2020:colorspace=ictcp,zscale=t=linear"},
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

// tiledHDRVideo is an HDR video with tiles that ffmpeg made, and the ledger's
// attempt at it.
type tiledHDRVideo struct {
	root, folder, sheet string
	item                workItem
}

func seedTiledHDRVideo(t *testing.T, attempt likenAttempt) tiledHDRVideo {
	t.Helper()
	root := t.TempDir()
	video := tiledHDRVideo{root: root, folder: filepath.Join(root, trickplayFolder),
		sheet: filepath.Join(trickplayTilesUnder(root), "0.jpg"),
		item:  seedTrickplayItem(t, root, 1050*time.Second)}
	probeTrickplayVideo(t, root, hdr10Stream)
	writeFile(t, video.sheet, ffmpegSheet)
	attempt.Path, attempt.At = trickplayFile, ledgerTime
	writeFactLedger(t, video.folder, factTrickplay, likenLedger{Attempts: []likenAttempt{attempt}})
	return video
}

// visit runs the worker on the video once and returns its log.
func (v tiledHDRVideo) visit(t *testing.T, ctx context.Context) string {
	t.Helper()
	work, log := testFactWorker(t, trickplayWorker, libraryKindMovies, v.root)
	work.trickplayOne(ctx, v.item)
	return log.String()
}

func (v tiledHDRVideo) attempt(t *testing.T) likenAttempt {
	t.Helper()
	return artLedger(t, v.folder, factTrickplay).Attempts[0]
}

// Another tool can keep a second width beside ours. The landing replaces the
// whole directory, so the worker leaves a directory that holds anything but
// the one folder it writes.
func TestTilesBesideAnotherToolsWidthStay(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	wide := filepath.Join(filepath.Dir(trickplayTilesUnder(video.root)), "640 - 10x10", "0.jpg")
	writeFile(t, wide, otherSheet)
	standInFFmpeg(t, 2)

	video.visit(t, t.Context())

	if !fileExistsInTest(t, wide) || readFileString(t, video.sheet) != ffmpegSheet {
		t.Error("the worker replaced a directory that holds another tool's tiles")
	}
}

// A ledger that takes no write cannot record that the tiles are current, so a
// decode there would be made again at each visit.
func TestALedgerThatRefusesWritesCostsNoDecode(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	liken := filepath.Join(video.folder, likenDirectory)
	if err := os.Chmod(liken, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(liken, 0o755) })
	standInFFmpeg(t, 2)

	log := video.visit(t, t.Context())

	if strings.Contains(log, "tiling ") {
		t.Errorf("log = %q, want no decode", log)
	}
}

// A decode that does not finish leaves an error, which is asked again after a
// day. The second in a row leaves a miss, which holds for the long window, so
// a video that always fails does not cost a decode each day.
func TestASecondUnfinishedDecodeIsAMiss(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	standInFFmpegFailingAfterASheet(t)
	for _, want := range []string{attemptError, attemptNothing, attemptNothing} {
		video.visit(t, t.Context())

		if got := video.attempt(t).Result; got != want {
			t.Errorf("result = %q, want %q", got, want)
		}
	}
	if readFileString(t, video.sheet) != ffmpegSheet {
		t.Error("the unfinished decodes took the tiles the video had")
	}
}

// The kernel can kill the whole container for memory, so the attempt is in
// the ledger before the decode starts.
func TestTheAttemptStandsWhileTheTilesAreMadeAgain(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	during := filepath.Join(t.TempDir(), "ledger")
	standInFFmpegDoing(t, "cp '"+filepath.Join(video.folder, likenDirectory, likenLedgerName(factTrickplay))+"' '"+during+"'")

	video.visit(t, t.Context())

	if held := readFileString(t, during); !strings.Contains(held, "result: "+attemptError) {
		t.Errorf("the ledger during the decode is %q, want an error attempt", held)
	}
	if got := video.attempt(t); got.Result != attemptFound || got.ToneMapping != toneMapping || got.Reason != "" {
		t.Errorf("attempt = %+v, want found at version %d", got, toneMapping)
	}
}

// A worker Job that is deleted stops its decode, which says nothing about the
// video, so it does not count toward the miss.
func TestAStoppedDecodeIsNoFailureOfTheVideo(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	standInFFmpeg(t, 2)
	stopped, stop := context.WithCancel(t.Context())
	stop()

	video.visit(t, stopped)
	video.visit(t, stopped)

	if got := video.attempt(t).Result; got != attemptError {
		t.Errorf("result = %q, want %q", got, attemptError)
	}
}

// The version describes the tiles on the volume. An error does not change
// them, and neither does a release of a lower version that keeps them.
func TestTheLedgerKeepsTheVersionOfTilesThatStay(t *testing.T) {
	cases := []struct {
		name   string
		result string
		held   int
	}{
		{name: "tiles of a later version", result: attemptFound, held: toneMapping + 1},
		{name: "an error on current tiles", result: attemptError, held: toneMapping},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound, ToneMapping: test.held})
			work, _ := testFactWorker(t, trickplayWorker, libraryKindMovies, video.root)
			if err := work.record(video.folder, trickplayFile, artProviderExisting, test.result); err != nil {
				t.Fatal(err)
			}
			standInFFmpeg(t, 2)

			log := video.visit(t, t.Context())

			if strings.Contains(log, "tiling ") {
				t.Errorf("log = %q, want no decode", log)
			}
			if got := video.attempt(t).ToneMapping; got != test.held {
				t.Errorf("version = %d, want %d", got, test.held)
			}
		})
	}
}

// A stand-in for ffmpeg that writes one sheet and then runs a line of shell.
func standInFFmpegDoing(t *testing.T, line string) {
	t.Helper()
	dir := t.TempDir()
	seed := filepath.Join(dir, "sheet.jpg")
	seedSheet(t, seed)
	writeFile(t, filepath.Join(dir, "ffmpeg"),
		"#!/bin/sh\nfor last; do :; done\ncp \""+seed+"\" \"$(dirname \"$last\")/0.jpg\"\n"+line+"\n")
	if err := os.Chmod(filepath.Join(dir, "ffmpeg"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Jellyfin can write the directory during the decode, which runs for minutes.
// The directory is then newer than the one the worker read, and it stays.
func TestADirectoryThatChangesDuringTheDecodeStays(t *testing.T) {
	video := seedTiledHDRVideo(t, likenAttempt{Result: attemptFound})
	target := filepath.Dir(trickplayTilesUnder(video.root))
	setModified(t, target, time.Now().Add(-time.Minute))
	standInFFmpegDoing(t, "rm -r '"+target+"'; mkdir -p '"+trickplayTilesUnder(video.root)+"'; printf other > '"+video.sheet+"'")

	video.visit(t, t.Context())

	if got := readFileString(t, video.sheet); got != "other" {
		t.Errorf("the sheet reads %.10q, want the one that landed during the decode", got)
	}
}

// The tiles and their tone filters come from one stream, whichever one ffmpeg
// prefers.
func TestTheWorkerDecodesTheStreamItReadTheTonesOf(t *testing.T) {
	root := t.TempDir()
	item := seedTrickplayItem(t, root, 1050*time.Second)
	probeTrickplayVideo(t, root, probedStream{Kind: fileTypeAudio, Codec: "aac"},
		sdrStream.with(func(s *probedStream) { s.Default = true }), hdr10Stream)
	seedRenderNodes(t)
	record := standInFFmpegRecordingArguments(t)
	work, _ := testFactWorker(t, trickplayWorker, libraryKindMovies, root)

	work.trickplayOne(t.Context(), item)

	got := readFileString(t, record)
	if !strings.Contains(got, trickplayFile+" -map 0:2 ") || !strings.Contains(got, "color_trc=smpte2084") {
		t.Errorf("ffmpeg ran with %q, want stream 2 and its tone filters", got)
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
