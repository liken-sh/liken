package main

// What ffprobe's answers become: the record in the ledger, the element in the
// .nfo file, and the two chapters that the marks read.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type probeCase struct {
	Answer  string   `json:"answer"`
	Failed  bool     `json:"failed"`
	Ledger  string   `json:"ledger"`
	Element string   `json:"element"`
	Credits int64    `json:"credits"`
	Intro   timeSpan `json:"intro"`
}

func TestTheRecordedProbesAreCurrent(t *testing.T) {
	random := recordedRandom("probes")
	answers := []string{`{}`, ``, `{"streams":null,"chapters":null,"format":null}`,
		`{"streams":[{"codec_type":"video","tags":null,"disposition":null,"side_data_list":null}]}`, `{"streams":[{}],"format":{}}`, `{"streams":[{"width":"1"}]}`,
		`{"streams":[{"codec_type":"audio","tags":{"LANGUAGE":"eng","Title":"Stereo","bps":"128000"}}]}`,
		"{\"streams\":[{\"codec_type\":\"audio\",\"tags\":{\"title\":\"a\xffb\"}}]}"}
	for range generatedCases(24) {
		answers = append(answers, probeAnswerText(random))
	}
	var cases []probeCase
	for _, answer := range answers {
		one := probeCase{Answer: strings.ToValidUTF8(answer, "\u00ff")}
		record, err := readProbeRecord(context.Background(),
			func(context.Context, string) ([]byte, error) { return []byte(one.Answer), nil }, "film.mkv")
		if err != nil {
			one.Failed = true
			cases = append(cases, one)
			continue
		}
		record.Path, record.At = "film.mkv", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
		ledger, err := yaml.Marshal(likenLedger{Probes: []probedFile{record}})
		if err != nil {
			t.Fatal(err)
		}
		element, err := xml.MarshalIndent(record.fileInfo(), "  ", "  ")
		if err != nil {
			t.Fatal(err)
		}
		one.Ledger, one.Element = string(ledger), string(element)
		one.Credits, one.Intro = record.creditsChapter(), record.introChapter()
		cases = append(cases, one)
	}
	keepCases(t, "probe/answers.jsonl", cases)
}

// An answer with the fields and the kinds of values that ffprobe writes.
func probeAnswerText(random *rand.Rand) string {
	number := func() string {
		return oneOf(random, "", "N/A", "0", "-5", " 48000 ", "192000", "5000000000", "+7", "1e3", "0x10", "1_000",
			fmt.Sprint(random.IntN(9000000)))
	}
	seconds := func() string {
		return oneOf(random, "", "N/A", "0.000000", "-1.000000", "5400.512000", "1e2",
			fmt.Sprintf("%.6f", random.Float64()*7000))
	}
	rate := func() string { return oneOf(random, "", "0/0", "24000/1001", "25/1", "90000/1") }
	streams := []map[string]any{}
	for range random.IntN(5) {
		tags := map[string]any{}
		for _, name := range []string{"language", "LANGUAGE", "title", "Title", "BPS", "bps", "BPS-eng", "NUMBER_OF_FRAMES",
			"NUMBER_OF_FRAMES-eng", "encoder"} {
			if random.IntN(3) == 0 {
				tags[name] = oneOf(random, number(), "eng", "pt-BR", "Director's <Cut> & \"more\"", "É\n", "a: b", "- x", "'", "yes", "")
			}
		}
		stream := map[string]any{
			"index": len(streams), "codec_type": oneOf(random, "video", "video", "audio", "subtitle", "data", "attachment"),
			"codec_name": oneOf(random, "hevc", "h264", "mjpeg", "flac", "subrip", "hdmv_pgs_subtitle", ""),
			"profile":    oneOf(random, "", "Main 10", "4", "DTS-HD MA"),
			"width":      oneOf(random, 0, 1920, 3840, 718, -2), "height": oneOf(random, 0, 1080, 1607, 480, -1),
			"pix_fmt":             oneOf(random, "", "yuv420p", "yuv420p10le", "yuv422p12le", "gray10"),
			"bits_per_raw_sample": number(), "avg_frame_rate": rate(), "r_frame_rate": rate(),
			"color_primaries": oneOf(random, "", "bt2020"), "color_transfer": oneOf(random, "", "smpte2084", "arib-std-b67", "bt709"),
			"color_space": oneOf(random, "", "bt2020nc"), "channels": oneOf(random, 0, 2, 6, 8),
			"channel_layout": oneOf(random, "", "stereo", "5.1(side)"), "sample_rate": number(), "bit_rate": number(),
			"duration":    seconds(),
			"disposition": map[string]any{"default": random.IntN(3), "forced": random.IntN(3), "attached_pic": random.IntN(2) * random.IntN(2)},
		}
		if len(tags) > 0 {
			stream["tags"] = tags
		}
		if random.IntN(3) == 0 {
			stream["side_data_list"] = []map[string]any{{"side_data_type": "Mastering display metadata"},
				{"side_data_type": oneOf(random, "DOVI configuration record", "x"), "dv_profile": 8}}
		}
		for _, name := range slices.Sorted(maps.Keys(stream)) {
			if name != "codec_type" && random.IntN(5) == 0 {
				delete(stream, name)
			}
		}
		streams = append(streams, stream)
	}
	length := 600 + random.Float64()*6000
	chapters := []map[string]any{}
	for range random.IntN(7) {
		start := random.Float64() * length
		chapters = append(chapters, map[string]any{"id": len(chapters), "start_time": fmt.Sprintf("%.6f", start),
			"end_time": fmt.Sprintf("%.6f", start+random.Float64()*200-20),
			"tags": map[string]any{oneOf(random, "title", "TITLE"): oneOf(random, "", "Chapter 1", "End Credits", "OUTRO", "Intro",
				"The Opening", "Main Title", "End titles", "Themes", "İntro", "Kredit")}})
	}
	answer := map[string]any{"streams": streams, "chapters": chapters,
		"format": map[string]any{"duration": oneOf(random, seconds(), fmt.Sprintf("%.6f", length), fmt.Sprintf("%.6f", length)),
			"bit_rate": number(), "filename": "film.mkv", "nb_streams": len(streams), "tags": map[string]any{"title": "x"}}}
	text, _ := json.MarshalIndent(answer, "", "  ")
	if random.IntN(12) == 0 {
		return string(text[:random.IntN(len(text))])
	}
	return string(text)
}

type areaCase struct {
	Duration float64           `json:"duration"`
	Samples  []string          `json:"samples"`
	Times    []string          `json:"times"`
	Failed   bool              `json:"failed"`
	Area     *probedActiveArea `json:"area"`
}

func TestTheRecordedActiveAreasAreCurrent(t *testing.T) {
	random := recordedRandom("areas")
	var cases []areaCase
	for range generatedCases(30) {
		one := areaCase{Duration: oneOf(random, 0, -1, 5400.25, random.Float64()*9000, random.Float64()*9000)}
		left, top, right, bottom := random.IntN(300), random.IntN(300), 1919-random.IntN(300), 1079-random.IntN(300)
		failAt := random.IntN(60)
		area, err := measureActiveArea(context.Background(),
			func(_ context.Context, path string, stream int, at float64) ([]byte, error) {
				one.Times = append(one.Times, activeAreaArguments(path, stream, at)[9])
				if len(one.Samples) == failAt {
					return nil, errors.New("no sample")
				}
				var text strings.Builder
				for frame := range random.IntN(3) {
					fmt.Fprintf(&text, "%sframe:%d    pts:%d\n", oneOf(random, "", "  "), frame, frame)
					edges := map[string]int{"x1": left + random.IntN(5), "x2": right - random.IntN(5), "y1": top + random.IntN(5), "y2": bottom - random.IntN(5)}
					if random.IntN(8) == 0 {
						edges["x1"], edges["x2"] = edges["x2"], edges["x1"]
					}
					for _, key := range []string{"x1", "x2", "y1", "y2", "w"} {
						value := fmt.Sprint(edges[key])
						if random.IntN(40) == 0 {
							value = oneOf(random, "", "-4", "+5", " 5", "99999999999999999999", "1.5")
						}
						if random.IntN(40) != 0 {
							fmt.Fprintf(&text, "lavfi.cropdetect.%s=%s%s", key, value, oneOf(random, "\n", "\n", "\r\n"))
						}
					}
				}
				one.Samples = append(one.Samples, text.String())
				return []byte(text.String()), nil
			}, "film.mkv", 0, one.Duration)
		one.Area, one.Failed = area, err != nil
		cases = append(cases, one)
	}
	keepCases(t, "probe/areas.jsonl", cases)
}

type argumentsCase struct {
	At     float64  `json:"at"`
	Window []string `json:"window"`
	Sample []string `json:"sample"`
}

func TestTheRecordedProbeArgumentsAreCurrent(t *testing.T) {
	var cases []argumentsCase
	for _, at := range []float64{0, 0.0005, 1350.128, 1e-7, 2700.25, 5400.512 / 9} {
		cases = append(cases, argumentsCase{At: at, Window: subtitleWindowArguments("film.mkv", at),
			Sample: activeAreaArguments("film.mkv", 2, at)})
	}
	keepCases(t, "probe/arguments.jsonl", cases)
}
