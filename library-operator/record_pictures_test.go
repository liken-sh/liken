package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// A subtitle picture with up to three bands.
func randomPicture(random *rand.Rand, entries int) [][]uint8 {
	width, height := 8+random.IntN(90), 2+random.IntN(40)
	var bands []band
	for range random.IntN(4) {
		start := random.IntN(height)
		bands = append(bands, band{start: start, end: start + 1 + random.IntN(14), entry: uint8(random.IntN(entries)), box: random.IntN(5) == 0})
	}
	return picture(width, height, bands...)
}

// The packets of one stream, in time order.
func randomPackets(random *rand.Rand, codec string, count int) [][]byte {
	var packets [][]byte
	var last pgsTestSet
	for range count {
		var packet []byte
		if codec == codecVobSub {
			packet = spuTest{x: random.IntN(50), y: random.IntN(260), alpha: [4]uint8{0, oneOf[uint8](random, 15, 15, 7, 8), 15, uint8(random.IntN(16))},
				picture: randomPicture(random, 4), noAlpha: random.IntN(6) == 0}.packet()
			if random.IntN(6) == 0 {
				half := len(packet) / 2
				packets = append(packets, packet[:half])
				packet = packet[half:]
			}
		} else {
			set := pgsTestSet{canvasHeight: 300, split: random.IntN(4) == 0, cropped: random.IntN(6) == 0}
			for id := range 1 + random.IntN(2) {
				set.objects = append(set.objects, pgsTestObject{id: uint16(id), x: random.IntN(50), y: random.IntN(260), picture: randomPicture(random, 3)})
			}
			switch random.IntN(6) {
			case 0:
				set = last
				set.alpha = map[uint8]uint8{0: 0, 1: uint8(random.IntN(256)), 2: uint8(random.IntN(256))}
			case 1:
				set.undefined = true
				set.state = oneOf[byte](random, 0, 0x40, 0xc0)
			}
			last = set
			packet = set.packet()
			if random.IntN(3) == 0 {
				packets = append(packets, packet)
				packet = pgsClear()
			}
		}
		if random.IntN(7) == 0 {
			packet = damaged(random, packet)
		}
		packets = append(packets, packet)
	}
	return packets
}

// What the decoders make of each packet of a stream.
func TestTheRecordedPicturesAreCurrent(t *testing.T) {
	type bitmap struct {
		Top   int      `json:"top"`
		Lines [][2]int `json:"lines"`
	}
	type answer struct {
		Codec    string     `json:"codec"`
		Packets  [][]byte   `json:"packets"`
		Pictures [][]bitmap `json:"pictures"`
	}
	random := recordedRandom("pictures")
	var answers []answer
	for at := range generatedCases(40) {
		made := answer{Codec: oneOf(random, codecPGS, codecVobSub)}
		made.Packets = randomPackets(random, made.Codec, 1+random.IntN(5))
		if at%4 == 3 {
			which := random.IntN(len(made.Packets))
			made.Packets[which] = damaged(random, made.Packets[which])
		}
		stream := &imageStream{decoder: &pgsDecoder{}}
		if made.Codec == codecVobSub {
			stream = &imageStream{decoder: &vobsubDecoder{canvasHeight: 300}}
		}
		take := func(shown []imageBitmap) {
			pictures := []bitmap{}
			for _, one := range shown {
				lines := [][2]int{}
				for _, line := range one.lines {
					lines = append(lines, [2]int{line.start, line.end})
				}
				pictures = append(pictures, bitmap{Top: one.top, Lines: lines})
			}
			made.Pictures = append(made.Pictures, pictures)
		}
		for _, packet := range made.Packets {
			take(stream.decoder.decode(packet))
		}
		take(stream.decoder.finish())
		answers = append(answers, made)
	}
	keepCases(t, "subtitles/pictures.jsonl", answers)
}

// The measurement of the streams of a file, from what ffprobe writes of its
// packets.
func TestTheRecordedMeasurementsAreCurrent(t *testing.T) {
	type stream struct {
		Codec  string `json:"codec"`
		Height int    `json:"height"`
	}
	type numbers struct {
		CanvasHeight int `json:"canvas_height"`
		LineHeight   int `json:"line_height"`
		InkBottom    int `json:"ink_bottom"`
	}
	type answer struct {
		Streams  []stream   `json:"streams"`
		Duration float64    `json:"duration"`
		Answers  []string   `json:"answers"`
		Starts   []float64  `json:"starts"`
		Read     []int      `json:"read"`
		Failed   bool       `json:"failed"`
		Numbers  []*numbers `json:"numbers"`
	}
	random := recordedRandom("measurements")
	var answers []answer
	for at := range generatedCases(8) {
		made := answer{Duration: oneOf(random, 0.0, 20, 1200, 6000.5), Starts: []float64{}, Read: []int{}, Numbers: []*numbers{}}
		record := probedFile{Duration: made.Duration}
		for range 1 + random.IntN(3) {
			one := stream{Codec: oneOf(random, codecPGS, codecVobSub, "subrip"), Height: oneOf(random, 300, 300, 0)}
			made.Streams = append(made.Streams, one)
			record.Streams = append(record.Streams, probedStream{Kind: fileTypeSubtitle, Codec: one.Codec, Height: one.Height})
		}
		now := made.Duration / 4
		for range 2 {
			var packets []string
			for index, one := range made.Streams {
				if one.Codec == "subrip" {
					packets = append(packets, fmt.Sprintf(`{"stream_index":%d,"pts_time":"%f","data":"\n00000000: 4869                                     Hi\n"}`, index, now))
					continue
				}
				for range oneOf(random, 2, 6, 11, 21) {
					now += random.Float64() * 5
					packets = append(packets, packetLine(random, index, now, lowerPacket(random, one.Codec)))
				}
			}
			text := "{\n    \"packets\": [\n        " + strings.Join(packets, ",\n        ") + "\n    ]\n}\n"
			switch {
			case at == 1:
				text = ""
			case at == 2:
				text = "{\n\n}\n"
			case at%7 == 6:
				// In the middle of a packet, where nothing can read on.
				text = text[:strings.LastIndex(text, "00000000: ")+random.IntN(30)]
			}
			made.Answers = append(made.Answers, text)
		}
		read := func(_ context.Context, _ string, start float64, each func(subtitlePacket) bool) error {
			made.Starts = append(made.Starts, start)
			taken := 0
			_, err := readSubtitlePackets(strings.NewReader(made.Answers[len(made.Starts)-1]), func(packet subtitlePacket) bool {
				taken++
				return each(packet)
			})
			made.Read = append(made.Read, taken)
			return err
		}
		if err := measureImageSubtitles(t.Context(), read, "film.mkv", &record); err != nil {
			made.Failed = true
		} else {
			for _, one := range record.Streams {
				if one.Image == nil {
					made.Numbers = append(made.Numbers, nil)
					continue
				}
				made.Numbers = append(made.Numbers, &numbers{one.Image.CanvasHeight, one.Image.LineHeight, one.Image.InkBottom})
			}
		}
		answers = append(answers, made)
	}
	keepCases(t, "subtitles/measurements.jsonl", answers)
}

func packetLine(random *rand.Rand, index int, at float64, data []byte) string {
	dump := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(hexDump(data))
	when := fmt.Sprintf("%f", at)
	switch random.IntN(20) {
	case 0:
		when = "N/A"
	case 1:
		dump = strings.Replace(dump, ": ", ": x", 1)
	}
	return fmt.Sprintf(`{"stream_index":%d,"pts_time":"%s","data":"%s"}`, index, when, dump)
}

// A cue of one or two lines, mostly in the lower half of the canvas.
func lowerPacket(random *rand.Rand, codec string) []byte {
	height := 7 + random.IntN(3)
	bands := []band{{start: 2, end: 2 + height, entry: 1}}
	if random.IntN(3) == 0 {
		next := 3 + height + random.IntN(4) - 1
		bands = append(bands, band{start: next, end: next + height, entry: 1, box: random.IntN(8) == 0})
	}
	shape := picture(40, bands[len(bands)-1].end+2, bands...)
	y := oneOf(random, 20, 200, 210, 215, 220)
	if codec == codecVobSub {
		return spuTest{x: 10, y: y, alpha: usualSPUAlpha, picture: shape}.packet()
	}
	return pgsTestSet{canvasHeight: 300, objects: []pgsTestObject{{id: 1, x: 5, y: y, picture: shape}}}.packet()
}

// The bytes of a dump, which ffprobe makes of a packet.
func TestTheRecordedDumpsAreCurrent(t *testing.T) {
	type answer struct {
		Dump string `json:"dump"`
		Data []byte `json:"data"`
		Held bool   `json:"held"`
	}
	random := recordedRandom("dumps")
	dumps := []string{"", "\n", "00000000: ", "00000000: 0", "00000000: 01", "00000000: 01 \n", "00000000:01", "0000000: 0102\n00000000: 0a0B 0c\n", "00000000: 01zz\n"}
	for range generatedCases(20) {
		data := binary.BigEndian.AppendUint64(nil, random.Uint64())
		dump := hexDump(bytes.Repeat(data, 3)[:1+random.IntN(23)])
		if random.IntN(2) == 0 {
			dump = strings.ToValidUTF8(string(damaged(random, []byte(dump))), "?")
		}
		dumps = append(dumps, strings.ReplaceAll(dump, "\v", " "))
	}
	var answers []answer
	for _, dump := range dumps {
		data, err := packetBytes(dump)
		if err != nil {
			data = nil
		}
		answers = append(answers, answer{Dump: dump, Data: data, Held: err == nil})
	}
	keepCases(t, "subtitles/dumps.jsonl", answers)
}
