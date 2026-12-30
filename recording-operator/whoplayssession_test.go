package main

// The rule of whoplays.go on the files of a real session. Somebody runs it by hand
// and compares the answer with what they remember:
//
//	WHO_PLAYED=/a/directory WHO_PLAYED_AT="95-160 210.5-240" \
//	  go test -run TestWhoPlayedInASession -v .
//
// The directory is the one of a session, in the outbox or in the archive: the WAV
// files or overview.jsonl, and session.json or session.yaml. WHO_PLAYED can also
// be the overview itself, which has only one level a second. The stretches are in
// seconds of the files. WHO_PLAYED_BACKING is the name of a backing track, which the
// files don't have. The minute before each one is the quiet room, as in control.

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"sigs.k8s.io/yaml"
)

const overviewName = "overview.jsonl"

func TestWhoPlayedInASession(t *testing.T) {
	t.Parallel()
	path, stretches := os.Getenv("WHO_PLAYED"), os.Getenv("WHO_PLAYED_AT")
	if path == "" {
		t.Skip("WHO_PLAYED has no session")
	}
	answer, err := whoPlayedAt(path, stretches, os.Getenv("WHO_PLAYED_BACKING"))
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + answer)
}

// filesOfSession has the levels of the tracks of a session, by seconds.
type filesOfSession interface {
	// levels returns the highest level of each track for each step between two
	// times.
	levels(track int, from, to float64) ([]float64, error)
	step() time.Duration
}

func whoPlayedAt(path, stretches, backing string) (string, error) {
	directory, overview := path, ""
	if strings.HasSuffix(path, ".jsonl") {
		directory, overview = filepath.Dir(path), path
	}
	tracks, rows, err := inputsOf(directory)
	if err != nil {
		return "", err
	}
	for index := range rows {
		rows[index].backing = rows[index].name == backing
	}
	var files filesOfSession = wavFiles{directory, tracks}
	if _, err := os.Stat(filepath.Join(directory, tracks[0].Name+".wav")); err != nil && overview == "" {
		overview = filepath.Join(directory, overviewName)
	}
	if overview != "" {
		if files, err = readOverview(overview); err != nil {
			return "", err
		}
	}
	var lines strings.Builder
	for _, stretch := range strings.Fields(stretches) {
		var from, to float64
		if _, err := fmt.Sscanf(stretch, "%g-%g", &from, &to); err != nil || to <= from {
			return "", fmt.Errorf("%q is no stretch. Write it like 95-160", stretch)
		}
		ears, heard, err := hearFiles(files, tracks, from, to)
		if err != nil {
			return "", err
		}
		take, also := whoPlayed(rows, heard)
		fmt.Fprintf(&lines, "%s: %s\n", stretch, strings.Join(take, ", "))
		if len(also) > 0 {
			fmt.Fprintf(&lines, "    also %s\n", strings.Join(also, ", "))
		}
		for _, row := range rows {
			for _, track := range row.names() {
				held := heard.of(track)
				fmt.Fprintf(&lines, "    %-20s quiet %5.1f  top %5.1f  played %5.1f s  rose %6.0f\n",
					track, ears.quiet(track), held.top, held.up.Seconds(), held.rose)
			}
		}
	}
	return lines.String(), nil
}

// hearFiles does with files what control does with the recorder's lines.
func hearFiles(files filesOfSession, tracks []recording.Track, from, to float64) (*ears, tally, error) {
	before := max(0, from-quietSeconds)
	columns := make([][]float64, len(tracks))
	for index := range tracks {
		var err error
		if columns[index], err = files.levels(index, before, to); err != nil {
			return nil, nil, err
		}
	}
	ears, heard := &ears{}, tally{}
	for step := range columns[0] {
		at := time.Duration(step) * files.step()
		var line []heardLevel
		for index, track := range tracks {
			if step < len(columns[index]) {
				line = append(line, heardLevel{track.Name, columns[index][step]})
			}
		}
		if before+at.Seconds() < from {
			ears.hear(time.Unix(0, 0).Add(at), line, false)
			continue
		}
		heard.hear(ears, line, files.step(), int64(step))
	}
	return ears, heard, nil
}

// inputsOf returns the tracks of a session and their rows on the page. Without
// a session file, each WAV file is an input.
func inputsOf(directory string) ([]recording.Track, []inputRow, error) {
	for _, name := range []string{"session.json", "session.yaml"} {
		body, err := os.ReadFile(filepath.Join(directory, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		var file struct {
			Tracks []struct {
				Name    string `json:"name"`
				Channel int    `json:"channel"`
			} `json:"tracks"`
			Wiring struct {
				Source   string              `json:"source"`
				Channels []recording.Channel `json:"channels"`
			} `json:"wiring"`
			Groups      []recording.Group      `json:"groups"`
			Instruments []recording.Instrument `json:"instruments"`
		}
		if err := yaml.Unmarshal(body, &file); err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", name, err)
		}
		var tracks []recording.Track
		for _, each := range file.Tracks {
			tracks = append(tracks, recording.Track{Number: each.Channel, Name: each.Name})
		}
		if len(tracks) == 0 {
			return nil, nil, fmt.Errorf("%s has no tracks", name)
		}
		taken := &recording.Snapshot{Source: file.Wiring.Source, Channels: file.Wiring.Channels, Groups: file.Groups, Instruments: file.Instruments}
		return tracks, rowsOf(tracks, unitsOfSession(taken)), nil
	}
	found, _ := filepath.Glob(filepath.Join(directory, "*.wav"))
	if len(found) == 0 {
		return nil, nil, fmt.Errorf("%s has no session.json, no session.yaml, and no WAV file", directory)
	}
	var tracks []recording.Track
	for index, path := range found {
		tracks = append(tracks, recording.Track{Number: index + 1, Name: strings.TrimSuffix(filepath.Base(path), ".wav")})
	}
	return tracks, rowsOf(tracks, nil), nil
}

// wavFiles reads the recorder's files: one channel with 24 bits.
type wavFiles struct {
	directory string
	tracks    []recording.Track
}

func (wavFiles) step() time.Duration { return levelStep }

func (w wavFiles) levels(track int, from, to float64) ([]float64, error) {
	file, err := os.Open(filepath.Join(w.directory, w.tracks[track].Name+".wav"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	start, rate, err := samplesOf(file)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", file.Name(), err)
	}
	if _, err := file.Seek(start+3*int64(from*rate), io.SeekStart); err != nil {
		return nil, err
	}
	block := make([]byte, 3*int(rate*levelStep.Seconds()))
	stream, peaks := bufio.NewReaderSize(file, 1<<20), []float64{}
	for range int((to - from) / levelStep.Seconds()) {
		if _, err := io.ReadFull(stream, block); err != nil {
			break
		}
		highest := 0.0
		for at := 0; at < len(block); at += 3 {
			sample := int32(uint32(block[at])<<8|uint32(block[at+1])<<16|uint32(block[at+2])<<24) >> 8
			highest = max(highest, math.Abs(float64(sample))/(1<<23))
		}
		peaks = append(peaks, max(-120, 20*math.Log10(highest)))
	}
	return peaks, nil
}

// samplesOf returns where the samples of a RIFF or RF64 file start.
func samplesOf(file io.ReaderAt) (start int64, rate float64, err error) {
	at := int64(12)
	for {
		var head [24]byte
		if _, err := file.ReadAt(head[:8], at); err != nil {
			return 0, 0, fmt.Errorf("the file has no samples: %w", err)
		}
		size := int64(binary.LittleEndian.Uint32(head[4:]))
		switch string(head[:4]) {
		case "data":
			return at + 8, rate, nil
		case "fmt ":
			if _, err := file.ReadAt(head[:], at); err != nil {
				return 0, 0, err
			}
			channels, bits := binary.LittleEndian.Uint16(head[10:]), binary.LittleEndian.Uint16(head[22:])
			if channels != 1 || bits != 24 {
				return 0, 0, fmt.Errorf("the file has %d channels with %d bits, want 1 with 24", channels, bits)
			}
			rate = float64(binary.LittleEndian.Uint32(head[12:]))
		}
		at += 8 + size + size%2
	}
}

// overviewFile has the peaks of the tracks by the second.
type overviewFile map[int][]*float64

func readOverview(path string) (overviewFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	seconds := overviewFile{}
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var line struct {
			Tracks *struct {
				Second int        `json:"second"`
				Peaks  []*float64 `json:"peaks"`
			} `json:"tracks"`
		}
		// The last line of a recorder that was killed can be cut off.
		if json.Unmarshal(lines.Bytes(), &line) == nil && line.Tracks != nil {
			seconds[line.Tracks.Second] = line.Tracks.Peaks
		}
	}
	return seconds, lines.Err()
}

func (overviewFile) step() time.Duration { return time.Second }

func (o overviewFile) levels(track int, from, to float64) ([]float64, error) {
	var peaks []float64
	for second := int(from); second < int(math.Ceil(to)); second++ {
		peak := -120.0
		if held := o[second]; track < len(held) && held[track] != nil {
			peak = *held[track]
		}
		peaks = append(peaks, peak)
	}
	return peaks, nil
}

// smallSession is a session of 20 seconds, in which somebody plays the kick from
// 5 to 10 and the overheads from 12 to 18.
func smallSession(t *testing.T, extension string) string {
	t.Helper()
	directory := t.TempDir()
	write := func(name string, body []byte) {
		if err := os.WriteFile(filepath.Join(directory, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("session.yaml", []byte(`
tracks: [{name: kick, channel: 1}, {name: overhead-left, channel: 3}, {name: overhead-right, channel: 4}]
groups: [{name: overheads, members: [overhead-left, overhead-right]}]
wiring:
  source: rack-usb
  channels: [{number: 1, name: kick}, {number: 3, name: overhead-left}, {number: 4, name: overhead-right}]
`))
	loud := func(second, from, to int) float64 {
		return map[bool]float64{true: 0.1, false: 0.0005}[second >= from && second < to]
	}
	var lines strings.Builder
	files := map[string][]byte{}
	for second := range 20 {
		levels := map[string]float64{"kick": loud(second, 5, 10), "overhead-left": loud(second, 12, 18), "overhead-right": loud(second, 12, 18)}
		var peaks []string
		for _, name := range []string{"kick", "overhead-left", "overhead-right"} {
			peaks = append(peaks, fmt.Sprintf("%.1f", 20*math.Log10(levels[name])))
			sample := uint32(int32(levels[name] * (1 << 23)))
			files[name] = append(files[name], strings.Repeat(string([]byte{byte(sample), byte(sample >> 8), byte(sample >> 16)}), 8000)...)
		}
		fmt.Fprintf(&lines, "{\"tracks\":{\"second\":%d,\"peaks\":[%s]}}\n", second, strings.Join(peaks, ","))
	}
	lines.WriteString(`{"tracks":{"seco`)
	outputs := map[string]map[string][]byte{overviewName: {overviewName: []byte(lines.String())}, ".wav": {}}
	for name, samples := range files {
		outputs[".wav"][name+".wav"] = append(monoHeader(8000, len(samples)), samples...)
	}
	for name, body := range outputs[extension] {
		write(name, body)
	}
	return directory
}

// monoHeader is the header of a file with 24 bits, with the recorder's empty JUNK
// chunk.
func monoHeader(rate, size int) []byte {
	header := append([]byte("RIFF\x00\x00\x00\x00WAVEJUNK\x1c\x00\x00\x00"), make([]byte, 28)...)
	header = append(header, "fmt \x10\x00\x00\x00\x01\x00\x01\x00"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(rate))
	header = binary.LittleEndian.AppendUint32(header, uint32(rate*3))
	header = append(header, 3, 0, 24, 0)
	return binary.LittleEndian.AppendUint32(append(header, "data"...), uint32(size))
}

func TestWhoPlayedReadsTheFilesOfASession(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, extension, path string }{
		{"WAV files", ".wav", ""},
		{"an overview in the directory", overviewName, ""},
		{"an overview", overviewName, overviewName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(smallSession(t, c.extension), c.path)
			answer, err := whoPlayedAt(path, "5-10 12-18 18-20", "phone")
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"5-10: kick\n", "12-18: overheads\n", "18-20: \n", "kick                 quiet -66.0  top -20.0  played   5.0 s"} {
				if !strings.Contains(answer, want) {
					t.Errorf("the answer is\n%s\nwant %q in it", answer, want)
				}
			}
		})
	}
}
