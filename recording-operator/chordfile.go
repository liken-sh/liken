package main

// The chords of a session that is in the archive, in chords.yaml beside session.yaml. The
// operator's binary runs with the argument name-chords for this, in a Job of its own
// (chordsjob.go). It only reads the tracks, and it writes that one file.
//
// It names the chords as the chord finder does for the screen. The net has all of the sound, so
// the names are the ones of a person who hears a song some seconds late. The file has only what
// the finder is sure of.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

const (
	nameChordsCommand = "name-chords"

	chordFileName   = "chords.yaml"
	summaryFileName = "session.yaml"

	// mostReported is what the kubelet keeps of a termination message, in bytes.
	mostReported = 4096
)

// chordInput is a name of spec.chords.inputs with the tracks that have its sound.
type chordInput struct {
	name   string
	tracks []string
}

type chordFileWish struct {
	archive, directory, uid string
	// model is the directory of another net than the program's own, or empty.
	model  string
	inputs []chordInput
}

func (w chordFileWish) arguments() []string {
	arguments := []string{nameChordsCommand, "--directory", w.directory, "--uid", w.uid}
	for _, each := range w.inputs {
		arguments = append(arguments, "--input", each.name+"="+strings.Join(each.tracks, ","))
	}
	if w.model != "" {
		arguments = append(arguments, "--model", w.model)
	}
	return arguments
}

func readChordFileArguments(arguments []string) (chordFileWish, error) {
	var wish chordFileWish
	flags := flag.NewFlagSet(nameChordsCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&wish.archive, "archive", archivePath, "where the archive is mounted")
	flags.StringVar(&wish.directory, "directory", "", "the directory of the session in the archive")
	flags.StringVar(&wish.uid, "uid", "", "the uid of the Recording")
	flags.StringVar(&wish.model, "model", "", "the directory of a net")
	flags.Func("input", "a name and its tracks, such as piano=piano-left,piano-right", func(text string) error {
		name, tracks, _ := strings.Cut(text, "=")
		input := chordInput{name, strings.Split(tracks, ",")}
		if name == "" || slices.ContainsFunc(input.tracks, func(track string) bool { return !dnsLabel.MatchString(track) }) {
			return errors.New("want a name, an equals sign, and tracks, such as piano=piano-left,piano-right")
		}
		wish.inputs = append(wish.inputs, input)
		return nil
	})
	if err := flags.Parse(arguments); err != nil {
		return chordFileWish{}, fmt.Errorf("reading the arguments of %s: %w", nameChordsCommand, err)
	}
	if !filepath.IsLocal(wish.directory) || wish.uid == "" || len(wish.inputs) == 0 || flags.NArg() > 0 {
		return chordFileWish{}, fmt.Errorf("the arguments of %s are %q, want --directory and --uid once, and --input for each input", nameChordsCommand, arguments)
	}
	return wish, nil
}

// chordReport is the termination message. Its failures have the form and the reasons of the
// recorder's report.
type chordReport struct {
	// Model is the name of the net that named the chords, and ModelFailure why it isn't the one
	// of the image.
	Model        string       `json:"model,omitempty"`
	ModelFailure string       `json:"modelFailure,omitempty"`
	Failed       []failedFile `json:"failed,omitempty"`
}

func (r chordReport) line() []byte {
	line, _ := json.Marshal(r)
	for limit := mostReported / 2; len(line) > mostReported; limit /= 2 {
		r.ModelFailure = cut(r.ModelFailure, limit)
		for index := range r.Failed {
			r.Failed[index].Message = cut(r.Failed[index].Message, limit)
		}
		line, _ = json.Marshal(r)
	}
	return line
}

// terminationLog is where the kubelet reads the report.
const terminationLog = "/dev/termination-log"

// runNameChords returns the exit status, which means the same as one of the recorder's
// (recorder/README.md).
func runNameChords(arguments []string, reportPath string, out, errors io.Writer) int {
	log := func(line string) { fmt.Fprintf(errors, "recording-operator %s: %s\n", nameChordsCommand, line) }
	line, status := []byte(nil), exitRefused
	if wish, err := readChordFileArguments(arguments); err != nil {
		line = []byte(cut(err.Error(), mostReported))
	} else {
		var report chordReport
		report, status = findSessionChords(wish, log)
		line = report.line()
	}
	fmt.Fprintf(out, "%s\n", line)
	if err := os.WriteFile(reportPath, line, 0o644); err != nil {
		log("writing the report: " + err.Error())
	}
	return status
}

// chordFault is a failure with its reason. The reasons in permanent need a person.
type chordFault struct{ file, reason, message string }

func (f *chordFault) Error() string { return f.message }

// findSessionChords writes the file, and returns the report and the exit status.
func findSessionChords(wish chordFileWish, log func(string)) (chordReport, int) {
	report, err := chordReport{}, error(nil)
	model, failure := netFor(wish.model)
	if failure != nil {
		report.ModelFailure = failure.Error()
		log("can't use the model, so it takes its own: " + report.ModelFailure)
	}
	if report.Model, err = writeSessionChords(wish, model, log); err == nil {
		return report, exitDone
	}
	fault := &chordFault{chordFileName, "CopyFailed", err.Error()}
	errors.As(err, &fault)
	log(fault.message)
	report.Failed = []failedFile{{File: fault.file, Reason: fault.reason, Message: fault.message}}
	if permanent[fault.reason] {
		return report, exitPerson
	}
	return report, exitRetry
}

// netFor reads the net of a directory. The program's own stands in for one that it can't read.
func netFor(directory string) (*chordnet.Model, error) {
	var failure error
	if directory != "" {
		model, err := chordnet.Read(directory)
		if err == nil {
			return model, nil
		}
		failure = err
	}
	model, err := chordnet.Own()
	return model, errors.Join(failure, err)
}

// archivedSummary is what this program needs of session.yaml.
type archivedSummary struct {
	Recording  string `json:"recording"`
	UID        string `json:"uid"`
	SampleRate int    `json:"sampleRate"`
	Frames     int64  `json:"frames"`
}

// writeSessionChords returns the name of the net that the file has.
func writeSessionChords(wish chordFileWish, model *chordnet.Model, log func(string)) (string, error) {
	directory, err := openArchived(wish)
	if err != nil {
		return "", err
	}
	defer func() { _ = directory.Close() }()
	session, err := readArchivedSummary(directory, wish)
	if err != nil {
		return "", err
	}
	if written, err := writtenChords(directory, wish); written != "" || err != nil {
		return written, err
	}
	file := chordFile{session: session}
	if model != nil {
		file.model = model.Name
	}
	for _, input := range wish.inputs {
		began := time.Now()
		stretch := trackStretch{root: directory, tracks: input.tracks, sampleRate: session.SampleRate, frames: session.Frames}
		chords, err := chordsOfStretch(context.Background(), stretch, model)
		if err != nil {
			return "", archiveFault(err)
		}
		// A gap in the file says the same as a chord without a name.
		chords = slices.DeleteFunc(chords, func(chord placedName) bool { return chord.name == "" })
		log(fmt.Sprintf("found %s of %s in %v", count(len(chords), "chord"), input.name, time.Since(began).Round(time.Millisecond)))
		file.inputs = append(file.inputs, inputChords{input, chords})
	}
	return file.model, file.write(directory)
}

// archiveFault says what a track that can't be read means for an archive. Nobody writes these
// tracks any more, so one that isn't there or that is too short needs a person.
func archiveFault(err error) error {
	var track *trackError
	switch {
	case !errors.As(err, &track):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return &chordFault{track.file, reasonMissing, "the archive has no " + track.file}
	case errors.Is(err, errNoTrack), errors.Is(err, errTrackShort):
		return &chordFault{track.file, "NameConflict", fmt.Sprintf("%s isn't the track that session.yaml describes: %v", track.file, track.err)}
	}
	return &chordFault{track.file, "CopyFailed", err.Error()}
}

// openArchived opens the session's directory. A link in the archive can't lead out of it.
func openArchived(wish chordFileWish) (*os.Root, error) {
	archive, err := os.OpenRoot(wish.archive)
	if err != nil {
		return nil, fmt.Errorf("opening the archive: %w", err)
	}
	defer func() { _ = archive.Close() }()
	directory, err := archive.OpenRoot(wish.directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, noSummary(wish)
	}
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", wish.directory, err)
	}
	return directory, nil
}

func noSummary(wish chordFileWish) error {
	return &chordFault{summaryFileName, reasonMissing, fmt.Sprintf("the archive has no %s/%s", wish.directory, summaryFileName)}
}

func readArchivedSummary(directory *os.Root, wish chordFileWish) (session archivedSummary, err error) {
	body, err := directory.ReadFile(summaryFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return session, noSummary(wish)
	}
	if err != nil {
		return session, fmt.Errorf("reading %s: %w", summaryFileName, err)
	}
	if err := yaml.Unmarshal(body, &session); err != nil || session.SampleRate <= 0 || session.Frames < 0 {
		return session, &chordFault{summaryFileName, "NameConflict", fmt.Sprintf("%s/%s doesn't have the sample rate and the length of the tracks (%v)", wish.directory, summaryFileName, err)}
	}
	if session.UID != wish.uid {
		return session, &chordFault{summaryFileName, "NameConflict", fmt.Sprintf("%s belongs to the Recording with uid %s, and this one has uid %s", wish.directory, session.UID, wish.uid)}
	}
	return session, nil
}

// writtenChords returns the model of a file that an earlier pod of the Job finished, and nothing
// when there is no file. A file of anybody else stays as it is.
func writtenChords(directory *os.Root, wish chordFileWish) (string, error) {
	body, err := directory.ReadFile(chordFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", chordFileName, err)
	}
	var written struct {
		UID   string `json:"uid"`
		Model string `json:"model"`
	}
	if err := yaml.Unmarshal(body, &written); err != nil || written.UID != wish.uid {
		return "", &chordFault{chordFileName, "NameConflict", fmt.Sprintf("the archive already has a different file at %s/%s", wish.directory, chordFileName)}
	}
	return written.Model, nil
}

// placedName is a chord with its place in the files.
type placedName struct {
	name         string
	from, frames int64
}

type inputChords struct {
	chordInput
	chords []placedName
}

// chordFile is chords.yaml. recorder/testdata/chords.yaml is an example.
type chordFile struct {
	session archivedSummary
	model   string
	inputs  []inputChords
}

const chordFileExplanation = `# The chords that recording-operator heard in the tracks of this session.
# offsetFrames counts the samples from the start of every file, and offset
# is the same as hours, minutes, and seconds. Between two chords, nothing
# played or the name wasn't sure. A name with a 5, as in A5, is a chord
# whose third wasn't clear.
`

// bytes writes one line for each chord, so that a person can read it, and grep too.
func (f chordFile) bytes() []byte {
	text := []byte(chordFileExplanation)
	text = fmt.Appendf(text, "recording: %s\nuid: %s\nsampleRate: %d\nframes: %d\n", scalar(f.session.Recording), scalar(f.session.UID), f.session.SampleRate, f.session.Frames)
	if f.model != "" {
		text = fmt.Appendf(text, "model: %s\n", scalar(f.model))
	}
	text = append(text, "inputs:\n"...)
	for _, input := range f.inputs {
		text = fmt.Appendf(text, "- name: %s\n  tracks:\n", scalar(input.name))
		for _, track := range input.tracks {
			text = fmt.Appendf(text, "  - %s\n", scalar(track))
		}
		if len(input.chords) == 0 {
			text = append(text, "  chords: []\n"...)
			continue
		}
		text = append(text, "  chords:\n"...)
		for _, chord := range input.chords {
			text = fmt.Appendf(text, "  - {offset: %s, offsetFrames: %d, length: %s, lengthFrames: %d, chord: %s}\n",
				f.time(chord.from), chord.from, f.time(chord.frames), chord.frames, scalar(chord.name))
		}
	}
	return text
}

// time writes a number of frames as session.yaml does.
func (f chordFile) time(frames int64) string {
	rate := int64(f.session.SampleRate)
	seconds := frames / rate
	return fmt.Sprintf("%d:%02d:%02d.%03d", seconds/3600, seconds/60%60, seconds%60, frames%rate*1000/rate)
}

// scalar writes a text, with quotes where YAML needs them.
func scalar(text string) string {
	body, _ := yaml.Marshal(text)
	return strings.TrimSpace(string(body))
}

// write gives the file its name only when the archive has all of it.
func (f chordFile) write(directory *os.Root) error {
	partial := "." + chordFileName + ".partial"
	file, err := directory.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("writing %s: %w", chordFileName, err)
	}
	_, err = file.Write(f.bytes())
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = directory.Rename(partial, chordFileName)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", chordFileName, err)
	}
	return nil
}
