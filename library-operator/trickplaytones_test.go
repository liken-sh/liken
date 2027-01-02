package main

// The tone mapping of the tiles of an HDR video: which videos get it, and how
// a volume with tiles from before it gets new ones.

import (
	"testing"
)

// The video stream of each kind of source.
var (
	sdrStream = probedStream{Kind: fileTypeVideo, Codec: "h264", Width: 1920, Height: 1080, Depth: 8,
		Color: probedColor{Primaries: "bt709", Transfer: "bt709", Space: "bt709"}}
	hdr10Stream = probedStream{Kind: fileTypeVideo, Codec: "hevc", Width: 3840, Height: 2160, Depth: 10,
		Color: probedColor{Primaries: "bt2020", Transfer: transferPQ, Space: "bt2020nc"}}
	profile5Stream = probedStream{Kind: fileTypeVideo, Codec: "hevc", Width: 3840, Height: 2160, Depth: 10,
		DolbyVision: true}
)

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
