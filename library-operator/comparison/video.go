package main

// video.go makes the files that stand for videos. None holds a picture. Each
// ends with the answer that ffprobe gives for it, which the stand-in of
// ffprobe prints (tool/main.go), and a file with text tracks is a real Matroska
// file, because the programs read those tracks themselves.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"

	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

// The line before the answer in a file. The tool has it too.
var probeMark = []byte("\ncomparison-probe:")

type probeStream map[string]any

// videoFile is one video of some minutes. kind turns through the forms that
// the probe reads.
func videoFile(rng *rand.Rand, minutes, kind int) []byte {
	seconds := float64(minutes*60) + float64(rng.IntN(1000))/1000
	format := map[string]any{"format_name": "matroska,webm", "duration": fmt.Sprintf("%.6f", seconds),
		"size": "1000000", "bit_rate": fmt.Sprint(1000000 + rng.IntN(9000000))}
	video := probeStream{"index": 0, "codec_type": "video", "codec_name": "h264", "profile": "High", "width": 1920, "height": 1080,
		"pix_fmt": "yuv420p", "avg_frame_rate": "24000/1001", "r_frame_rate": "24000/1001", "bits_per_raw_sample": "8",
		"color_space": "bt709", "color_transfer": "bt709", "color_primaries": "bt709", "disposition": map[string]int{"default": 1}}
	audio := probeStream{"index": 1, "codec_type": "audio", "codec_name": "ac3", "sample_rate": "48000", "channels": 6,
		"channel_layout": "5.1(side)", "bit_rate": "448000", "tags": map[string]string{"language": "eng", "title": "Main & <more>"},
		"disposition": map[string]int{"default": 1}}
	streams := []probeStream{video, audio}
	var body []byte
	var chapters []map[string]any
	switch kind % 8 {
	case 1:
		video["codec_name"], video["profile"], video["width"], video["height"] = "hevc", "Main 10", 3840, 2160
		video["pix_fmt"], video["color_transfer"], video["color_primaries"], video["color_space"] = "yuv420p10le", "smpte2084", "bt2020", "bt2020nc"
		video["side_data_list"] = []map[string]any{{"side_data_type": "DOVI configuration record", "dv_profile": 8}}
	case 2, 3:
		tracks := []subtitletrackstest.Track{{Language: "eng", Lines: spoken(rng, seconds, 30)}}
		if kind%8 == 3 {
			tracks = append(tracks, subtitletrackstest.Track{Language: "fre", Name: "Forcés", Forced: true, Lines: spoken(rng, seconds, 3)},
				subtitletrackstest.Track{Language: "eng", HearingImpaired: true, Lines: spoken(rng, seconds, 40)})
		}
		body = subtitletrackstest.Matroska{Tracks: tracks, CuesFirst: kind%2 == 0}.Bytes()
		for at, track := range tracks {
			streams = append(streams, probeStream{"index": 2 + at, "codec_type": "subtitle", "codec_name": "subrip",
				"tags":        map[string]string{"language": track.Language, "title": track.Name, "NUMBER_OF_FRAMES": fmt.Sprint(len(track.Lines))},
				"disposition": map[string]int{"default": 0, "forced": truth(track.Forced), "hearing_impaired": truth(track.HearingImpaired)}})
		}
	case 4:
		for at, name := range []string{"Opening", "Intro", "Act One", "Credits"} {
			chapters = append(chapters, map[string]any{"id": at, "time_base": "1/1000", "start_time": fmt.Sprintf("%.6f", seconds*float64(at)/4),
				"end_time": fmt.Sprintf("%.6f", seconds*float64(at+1)/4), "tags": map[string]string{"title": name}})
		}
	case 5:
		format["format_name"] = "mov,mp4,m4a,3gp,3g2,mj2"
		video["width"], video["height"], video["avg_frame_rate"] = 640, 480, "30000/1001"
		delete(audio, "tags")
	case 6:
		streams = append(streams, probeStream{"index": 2, "codec_type": "video", "codec_name": "mjpeg", "width": 600, "height": 900,
			"disposition": map[string]int{"attached_pic": 1}})
	case 7:
		streams = streams[:1]
		format["duration"] = "N/A"
	}
	answer, _ := json.Marshal(map[string]any{"streams": streams, "chapters": chapters, "format": format, "bars": kind % 3})
	body = append(body, bytes.Repeat([]byte{byte(kind)}, 100+rng.IntN(3000))...)
	return append(append(body, probeMark...), answer...)
}

func truth(held bool) int {
	if held {
		return 1
	}
	return 0
}

// The words of a film, which a theme can score.
var spokenWords = []string{"We open the vault at midnight.", "The detective knows.", "Merry Christmas, Ilse.", "Run to the ferry!",
	"<i>A bell, far off.</i>", "♪ the tide comes in ♪", "[door slams]", "Où est la clé ?", "Ten safecrackers & one plan.", "- No.\n- Yes."}

func spoken(rng *rand.Rand, seconds float64, count int) []subtitletrackstest.Line {
	lines := make([]subtitletrackstest.Line, count)
	for at := range lines {
		start := int(seconds * 900 * float64(at) / float64(count))
		lines[at] = subtitletrackstest.Line{Start: start, End: start + 800 + rng.IntN(1500), Text: pick(rng, spokenWords)}
	}
	return lines
}

// subRip is the same words as a file beside the video.
func subRip(rng *rand.Rand, minutes, count int) string {
	var out bytes.Buffer
	stamp := func(ms int) string {
		return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
	}
	for at, line := range spoken(rng, float64(minutes*60), count) {
		fmt.Fprintf(&out, "%d\r\n%s --> %s\r\n%s\r\n\r\n", at+1, stamp(line.Start), stamp(line.End), line.Text)
	}
	return out.String()
}

// seeded is a source of numbers that a text gives in every run.
func seeded(text string) *rand.Rand { return rand.New(rand.NewPCG(uint64(number(text, 1<<30)), 11)) }
