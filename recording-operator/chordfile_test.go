package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const archivedAt = "practice-room/2026-12-21-1915"

// archivedSession is the directory of a session in an archive, as recorder/ leaves it.
type archivedSession struct {
	root   string
	rate   int
	frames int64
}

func newArchivedSession(t *testing.T, rate int, seconds float64) *archivedSession {
	t.Helper()
	s := &archivedSession{root: t.TempDir(), rate: rate, frames: int64(seconds * float64(rate))}
	if err := os.MkdirAll(s.path(""), 0o755); err != nil {
		t.Fatal(err)
	}
	s.write(t, "session.yaml", fmt.Appendf(nil, "recording: tuesday-practice\nuid: %s\nsampleRate: %d\nframes: %d\n", recordingUID, rate, s.frames))
	return s
}

func (s *archivedSession) path(name string) string { return filepath.Join(s.root, archivedAt, name) }

func (s *archivedSession) write(t *testing.T, name string, body []byte) {
	t.Helper()
	if err := os.WriteFile(s.path(name), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

// track writes a file as recorder/src/wav.rs does.
func (s *archivedSession) track(t *testing.T, name string, sound func(seconds float64) float64) {
	t.Helper()
	size := uint32(3 * s.frames)
	body := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, 72+size)...)
	body = append(body, "WAVEJUNK"...)
	body = append(binary.LittleEndian.AppendUint32(body, 28), make([]byte, 28)...)
	body = binary.LittleEndian.AppendUint32(append(body, "fmt "...), 16)
	body = binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(body, wavePCM), 1)
	body = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(body, uint32(s.rate)), uint32(3*s.rate))
	body = binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(body, 3), 24)
	body = binary.LittleEndian.AppendUint32(append(body, "data"...), size)
	for frame := range s.frames {
		value := int32(math.Round(sound(float64(frame)/float64(s.rate)) * (1<<23 - 1)))
		body = append(body, byte(value), byte(value>>8), byte(value>>16))
	}
	s.write(t, name+".wav", body)
}

func (s *archivedSession) find(t *testing.T, more ...string) (chordReport, int) {
	t.Helper()
	arguments := append([]string{"--archive", s.root, "--directory", archivedAt, "--uid", recordingUID}, more...)
	wish, err := readChordFileArguments(arguments)
	if err != nil {
		t.Fatalf("reading the arguments: %v", err)
	}
	return findSessionChords(wish, func(line string) { t.Log(line) })
}

// skipsComputing is for a test that only computes, in the run that looks for races. It takes
// ten times as long there, and nothing in it could race.
func skipsComputing(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("it only computes")
	}
}

// chordsIn is chords.yaml as another program reads it.
type chordsIn struct {
	Recording  string `json:"recording"`
	UID        string `json:"uid"`
	SampleRate int    `json:"sampleRate"`
	Frames     int64  `json:"frames"`
	Model      string `json:"model"`
	Inputs     []struct {
		Name   string   `json:"name"`
		Tracks []string `json:"tracks"`
		Chords []struct {
			Chord        string `json:"chord"`
			OffsetFrames int64  `json:"offsetFrames"`
			LengthFrames int64  `json:"lengthFrames"`
		} `json:"chords"`
	} `json:"inputs"`
}

func (s *archivedSession) chords(t *testing.T) (file chordsIn) {
	t.Helper()
	body, err := os.ReadFile(s.path(chordFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(body, &file, yaml.DisallowUnknownFields); err != nil && !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("reading %s: %v\n%s", chordFileName, err, body)
	}
	return file
}

// lineOf writes the chords of an input with the second at which each one begins.
func (f chordsIn) lineOf(input int) string {
	var line []string
	for _, each := range f.Inputs[input].Chords {
		line = append(line, fmt.Sprintf("%s@%.0f", each.Chord, float64(each.OffsetFrames)/float64(f.SampleRate)))
	}
	return strings.Join(line, " ")
}

// silentFrom is a song that ends.
func silentFrom(end float64, sound func(float64) float64) func(float64) float64 {
	return func(seconds float64) float64 {
		if seconds >= end {
			return 0
		}
		return sound(seconds)
	}
}

// slowPiano plays the chords of lowPiano, four seconds each.
func slowPiano(seconds float64) float64 {
	return lowPiano(math.Mod(seconds, 2) + 2*math.Floor(seconds/4))
}

func TestTheChordsOfASession(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 48000, 40)
	s.track(t, "piano", silentFrom(32, slowPiano))
	s.track(t, "silent", func(float64) float64 { return 0 })
	report, status := s.find(t, "--input", "piano=piano", "--input", "singer=silent")
	if status != exitDone || report.Model == "" || len(report.Failed) > 0 {
		t.Fatalf("the program ended with %d and the report %+v", status, report)
	}
	got := s.chords(t)
	if got.Recording != recordingName || got.UID != recordingUID || got.SampleRate != 48000 || got.Frames != 40*48000 || got.Model != report.Model {
		t.Errorf("the file says %+v", got)
	}
	if len(got.Inputs) != 2 || got.Inputs[0].Name != "piano" || !slices.Equal(got.Inputs[0].Tracks, []string{"piano"}) || got.Inputs[1].Name != "singer" {
		t.Fatalf("the inputs are %+v, want both in the order of the arguments", got.Inputs)
	}
	if line := got.lineOf(0); line != "G@0 D@4 Em@8 C@12 G@16 D@20 Em@24 C@28" {
		t.Errorf("the chords are %q", line)
	}
	if last := got.Inputs[0].Chords[len(got.Inputs[0].Chords)-1]; math.Abs(float64(last.OffsetFrames+last.LengthFrames)/48000-32) > 0.6 {
		t.Errorf("the last chord ends at %.1f s, want 32", float64(last.OffsetFrames+last.LengthFrames)/48000)
	}
	if got.Inputs[1].Chords == nil || len(got.Inputs[1].Chords) != 0 {
		t.Errorf("the silent input has %+v, want an empty list", got.Inputs[1].Chords)
	}
}

// A song later in the session has the times of the files and not its own, at any sample rate.
func TestTheTimesOfASecondSong(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 44100, 50)
	s.track(t, "piano", func(seconds float64) float64 {
		if seconds >= 16 && seconds < 30 || seconds > 46 {
			return 0
		}
		if seconds >= 30 {
			seconds -= 30
		}
		return slowPiano(seconds)
	})
	if _, status := s.find(t, "--input", "piano=piano"); status != exitDone {
		t.Fatalf("the program ended with %d", status)
	}
	if line := s.chords(t).lineOf(0); line != "G@0 D@4 Em@8 C@12 G@30 D@34 Em@38 C@42" {
		t.Errorf("the chords are %q", line)
	}
}

// More chords than an ear keeps, and a file that ends in the middle of one.
func TestALongSessionLosesNoChord(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("it only computes")
	}
	const seconds = 600
	s := newArchivedSession(t, 16000, seconds)
	// It repeats eight chords of a second each, because the sines take longer than the ear.
	var loop [8 * 16000]float64
	for at := range loop {
		place := float64(at) / 16000
		loop[at] = lowPiano(2*math.Floor(place) + math.Mod(place, 1))
	}
	s.track(t, "piano", func(at float64) float64 { return loop[int(math.Round(at*16000))%len(loop)] })
	if _, status := s.find(t, "--input", "piano=piano"); status != exitDone {
		t.Fatalf("the program ended with %d", status)
	}
	chords := s.chords(t).Inputs[0].Chords
	if len(chords) < 590 || len(chords) > 605 {
		t.Errorf("there are %d chords, want about %d", len(chords), seconds)
	}
	end := int64(0)
	for _, each := range chords {
		if each.OffsetFrames < end || each.LengthFrames <= 0 || each.OffsetFrames > end+16000*3 && end > 0 {
			t.Fatalf("a chord is at %d with the length %d after one that ends at %d", each.OffsetFrames, each.LengthFrames, end)
		}
		end = each.OffsetFrames + each.LengthFrames
	}
	if end < (seconds-2)*16000 || end > seconds*16000 {
		t.Errorf("the last chord ends at the frame %d, want one near the end of the files, at %d", end, seconds*16000)
	}
}

// Nobody can tell the chord of noise. The file says nothing about it.
func TestAnUnsureChordIsNotInTheFile(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 16000, 30)
	next := uint32(1)
	s.track(t, "snare", func(float64) float64 {
		next = next*1664525 + 1013904223
		return 0.2 * (float64(next)/math.MaxUint32 - 0.5)
	})
	if _, status := s.find(t, "--input", "drums=snare"); status != exitDone {
		t.Fatalf("the program ended with %d", status)
	}
	if line := s.chords(t).lineOf(0); line != "" {
		t.Errorf("noise has the chords %q", line)
	}
}

// Two microphones on one instrument are one sound. Alone, the tracks here have two notes or one.
func TestSeveralTracksAreOneSound(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 16000, 20)
	tone := func(notes ...float64) func(float64) float64 {
		return func(seconds float64) (sum float64) {
			for _, note := range notes {
				for partial := 1.0; partial <= 5; partial++ {
					sum += 0.05 * math.Pow(0.5, partial) * math.Sin(2*math.Pi*partial*440*math.Pow(2, (note-69)/12)*seconds)
				}
			}
			return sum
		}
	}
	s.track(t, "left", tone(45, 57, 64))
	s.track(t, "right", tone(60, 57))
	if _, status := s.find(t, "--input", "keys=left,right"); status != exitDone {
		t.Fatalf("the program ended with %d", status)
	}
	if line := s.chords(t).lineOf(0); line != "Am@0" {
		t.Errorf("the chords are %q, want Am", line)
	}
}

func TestWhatKeepsTheChordsFromTheArchive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, uid string
		spoil     func(*testing.T, *archivedSession)
		status    int
		reason    string
		file      string
	}{
		{"no session.yaml", recordingUID, func(t *testing.T, s *archivedSession) { remove(t, s.path("session.yaml")) }, exitPerson, "Missing", "session.yaml"},
		{"another session", "another", func(*testing.T, *archivedSession) {}, exitPerson, "NameConflict", "session.yaml"},
		{"no track", recordingUID, func(t *testing.T, s *archivedSession) { remove(t, s.path("piano.wav")) }, exitPerson, "Missing", "piano.wav"},
		{"a track that is too short", recordingUID, func(t *testing.T, s *archivedSession) {
			if err := os.Truncate(s.path("piano.wav"), 4000); err != nil {
				t.Fatal(err)
			}
		}, exitPerson, "NameConflict", "piano.wav"},
		{"a track that is no WAVE file", recordingUID, func(t *testing.T, s *archivedSession) { s.write(t, "piano.wav", []byte("a note about the piano")) }, exitPerson, "NameConflict", "piano.wav"},
		{"a file of somebody else", recordingUID, func(t *testing.T, s *archivedSession) { s.write(t, chordFileName, []byte("G D Em C\n")) }, exitPerson, "NameConflict", chordFileName},
		{"a file that nobody can write", recordingUID, func(t *testing.T, s *archivedSession) {
			if err := os.Mkdir(s.path("."+chordFileName+".partial"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, exitRetry, "CopyFailed", chordFileName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newArchivedSession(t, 16000, 5)
			s.track(t, "piano", lowPiano)
			c.spoil(t, s)
			report, status := findSessionChords(chordFileWish{archive: s.root, directory: archivedAt, uid: c.uid, inputs: []chordInput{{"piano", []string{"piano"}}}}, func(string) {})
			if status != c.status || len(report.Failed) != 1 || report.Failed[0].Reason != c.reason || report.Failed[0].File != c.file || report.Failed[0].Message == "" {
				t.Errorf("the program ended with %d and %+v, want %d and %s for %s", status, report, c.status, c.reason, c.file)
			}
		})
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// The recorder's tests read the same example.
func TestTheExampleOfAChordFile(t *testing.T) {
	t.Parallel()
	want, err := os.ReadFile("recorder/testdata/chords.yaml")
	if err != nil {
		t.Fatal(err)
	}
	file := chordFile{
		session: archivedSummary{Recording: "tuesday-practice", UID: "6f1c8a52-3f0e-4c5b-9a57-0d5b8f0c7e21", SampleRate: 48000, Frames: 354780000},
		model:   "own-1",
		inputs: []inputChords{
			{chordInput{"vocal", []string{"vocal"}}, []placedName{{"Am", 3000000, 96000}, {"C/G", 3096000, 96000}}},
			{chordInput{"drums", []string{"kick", "overhead-left", "overhead-right"}}, nil},
		},
	}
	if got := string(file.bytes()); got != string(want) {
		t.Errorf("the file is\n%s\nwant\n%s", got, want)
	}
}

// A pod that starts again after the file was finished has nothing to do, and keeps what a person
// changed in it.
func TestAFileThatIsFinishedStays(t *testing.T) {
	t.Parallel()
	s := newArchivedSession(t, 16000, 5)
	s.track(t, "piano", lowPiano)
	s.find(t, "--input", "piano=piano")
	body, _ := os.ReadFile(s.path(chordFileName))
	corrected := strings.Replace(string(body), "chord: G", "chord: G7", 1)
	s.write(t, chordFileName, []byte(corrected))
	remove(t, s.path("piano.wav"))
	report, status := s.find(t, "--input", "piano=piano")
	if after, _ := os.ReadFile(s.path(chordFileName)); status != exitDone || report.Model == "" || string(after) != corrected {
		t.Errorf("the program ended with %d and %+v, and the file is\n%s", status, report, after)
	}
}

// The chords come all the same with a model that nobody can read, as on the screen.
func TestAModelThatTheFileCannotHave(t *testing.T) {
	t.Parallel()
	s := newArchivedSession(t, 16000, 5)
	s.track(t, "piano", lowPiano)
	report, status := s.find(t, "--input", "piano=piano", "--model", t.TempDir())
	if status != exitDone || report.Model == "" || report.ModelFailure == "" {
		t.Errorf("the program ended with %d and %+v, want its own model and why", status, report)
	}
}

func TestTheArgumentsOfAChordFile(t *testing.T) {
	t.Parallel()
	good := []string{"--archive", "/archive", "--directory", archivedAt, "--uid", "u"}
	cases := map[string][]string{
		"no input":             good,
		"an input alone":       append(slices.Clone(good), "--input", "piano"),
		"an input of nothing":  append(slices.Clone(good), "--input", "piano="),
		"a track with a slash": append(slices.Clone(good), "--input", "piano=../piano"),
		"no uid":               {"--directory", archivedAt, "--input", "piano=piano"},
		"a path out of it":     {"--directory", "../other", "--uid", "u", "--input", "piano=piano"},
		"more than flags":      append(slices.Clone(good), "--input", "piano=piano", "more"),
	}
	for name, arguments := range cases {
		if wish, err := readChordFileArguments(arguments); err == nil {
			t.Errorf("%s: got %+v, want an error", name, wish)
		}
	}
}

// The kubelet keeps 4096 bytes of the report.
func TestTheReportOfAChordFile(t *testing.T) {
	t.Parallel()
	line := chordReport{Model: "own-1", Failed: []failedFile{{File: "piano.wav", Reason: "Missing", Message: strings.Repeat("ä", 5000)}}}.line()
	var back chordReport
	if err := json.Unmarshal(line, &back); err != nil || len(line) > 4096 || back.Failed[0].Reason != "Missing" {
		t.Errorf("the report has %d bytes and is %+v (%v)", len(line), back, err)
	}
}

func TestTheProgramLeavesItsReportForTheKubelet(t *testing.T) {
	t.Parallel()
	s := newArchivedSession(t, 16000, 1)
	s.track(t, "piano", func(float64) float64 { return 0 })
	good := []string{"--archive", s.root, "--directory", archivedAt, "--uid", recordingUID, "--input", "piano=piano"}
	for _, c := range []struct {
		name, says string
		arguments  []string
		status     int
	}{
		{"it can't", `"reason":"Missing"`, append(slices.Clone(good), "--input", "organ=organ"), exitPerson},
		{"it wrote the file", `"model":`, good, exitDone},
		{"its arguments are wrong", "want --directory", nil, exitRefused},
	} {
		t.Run(c.name, func(t *testing.T) {
			report := filepath.Join(t.TempDir(), "report")
			var out, log strings.Builder
			status := runNameChords(c.arguments, report, &out, &log)
			body, _ := os.ReadFile(report)
			if status != c.status || !strings.Contains(string(body), c.says) || out.String() != string(body)+"\n" {
				t.Errorf("the program ended with %d and said %q, want %d and %q", status, body, c.status, c.says)
			}
		})
	}
}
