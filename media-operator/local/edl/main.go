package main

// edl prints the mpv EDL timeline of an album directory, or with -block
// the presentation block of a Play item that plays it. local/music runs
// it on a workstation. mpv reads the timeline as one item with one
// chapter per track, so track selection uses the same chapter keys as a
// film. The player shim in the playback pod builds its timeline with the
// same edl package, so the timeline printed here is the one a Play runs.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/liken-sh/liken/media-operator/edl"
)

// block is the presentation block of a Play item. The field order sets
// the JSON key order.
type block struct {
	Type   string `json:"type"`
	Hint   string `json:"hint"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	Year   int    `json:"year,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("edl", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asBlock := flags.Bool("block", false, "print the presentation block instead of the timeline")
	if err := flags.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "edl: want one album directory, got %d arguments\nusage: edl [-block] <album-dir>\n", flags.NArg())
		return 2
	}

	files, err := edl.AlbumFiles(flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "edl: %v\n", err)
		return 1
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "edl: no audio files in %q\n", flags.Arg(0))
		return 1
	}

	if *asBlock {
		err = json.NewEncoder(stdout).Encode(albumBlock(files))
	} else {
		_, err = fmt.Fprint(stdout, edl.Timeline(files))
	}
	if err != nil {
		fmt.Fprintf(stderr, "edl: %v\n", err)
		return 1
	}
	return 0
}

// albumBlock sets Type and Hint whatever the tags say, because the
// player shim expands a directory into a timeline only when the item has
// type music and hint album. Without them the Play plays nothing.
func albumBlock(files []string) block {
	facts := edl.AlbumFacts(files)
	return block{
		Type:   "music",
		Hint:   "album",
		Artist: facts.Artist,
		Album:  facts.Album,
		Year:   facts.Year,
	}
}
