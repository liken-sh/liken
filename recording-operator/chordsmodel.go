package main

// The net of a chord finder. The program has one of its own, and an image that has only files can
// replace it, as with the splitter's. The chord finder works without one too. chordnet reads and runs the net,
// and chordear mixes it with the arithmetic.
//
// The program says on GET /model what became of the files, a stream of JSON lines as GET /state:
//
//	{"name":"small-1"}
//	{"name":"small-1","failure":"chords.safetensors: conv1a.bias is missing"}
//
// The operator reads it for ChordsReady. It's a path of its own, because the program listens to
// the inputs for as long as somebody reads the other one.

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordear"
	"github.com/liken-sh/liken/recording-operator/chordnet"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const modelStatePath = "/model"

// chordsModel is one line. It never changes while the program runs.
type chordsModel struct {
	Name    string `json:"name,omitempty"`
	Failure string `json:"failure,omitempty"`
}

func (m chordsModel) differs(next chordsModel) bool { return m != next }

func readChordsModel(line []byte) (chordsModel, error) {
	var model chordsModel
	err := json.Unmarshal(line, &model)
	return model, err
}

// loadModel reads the net from a directory, or takes the one of the program. A net that it can't
// use is no reason to stop.
func (p *chordsProgram) loadModel(directory string) {
	model, err := (*chordnet.Model)(nil), error(nil)
	if directory != "" {
		if model, err = chordnet.Read(directory); err != nil {
			p.model.Failure = err.Error()
			p.log("can't use the model, so it takes its own: " + p.model.Failure)
		}
	}
	if model == nil {
		if model, err = chordnet.Own(); err != nil {
			p.log("can't use its own model, so the chords come without one: " + err.Error())
			return
		}
	}
	p.model.Name, p.net = model.Name, model
	p.log("uses the model " + model.Name)
	for _, input := range p.inputs {
		if input.splits {
			p.giveNet(input, model)
		}
	}
}

// giveNet lets an input that people hear later use the net, which needs the seconds that follow.
func (p *chordsProgram) giveNet(input *listenedInput, model *chordnet.Model) {
	input.sound.newEar = func(rate int) (songEar, error) {
		ear, err := chordear.NewWith(rate, timedNet{chordnet.New(model), &input.answers})
		return timedEar{ear, &input.hearing}, err
	}
	input.sound.ended = func(song *heardSong) {
		if heard := song.ear.Heard(); input.answers.count > 0 && heard > 0 {
			p.log(fmt.Sprintf("the end of a song of %v on %s. No chord sounded in %.0f%% of it. Finding its chords took %.1f%% of that time, and %v at most in one go. An answer of the model took %v on average and %v at most",
				heard.Round(time.Second), input.name, 100*song.ear.Silent().Seconds()/heard.Seconds(), 100*input.hearing.all.Seconds()/heard.Seconds(), tenths(input.hearing.worst),
				tenths(input.answers.all/time.Duration(input.answers.count)), tenths(input.answers.worst)))
		}
		input.answers, input.hearing = stopwatch{}, stopwatch{}
	}
}

// timedEar and timedNet measure what a song costs, for the log. All of it runs in the goroutine
// that hears the sound, so a machine that is too slow shows here first.
type timedEar struct {
	*chordear.Ear
	watch *stopwatch
}

func (e timedEar) Hear(samples []float32) bool {
	began := time.Now()
	defer func() { e.watch.add(time.Since(began)) }()
	return e.Ear.Hear(samples)
}

type timedNet struct {
	*chordnet.Net
	watch *stopwatch
}

func (n timedNet) Answer() {
	began := time.Now()
	n.Net.Answer()
	n.watch.add(time.Since(began))
}

// stopwatch has the times of one kind of work in one song.
type stopwatch struct {
	count      int
	all, worst time.Duration
}

func (s *stopwatch) add(took time.Duration) {
	s.count++
	s.all += took
	s.worst = max(s.worst, took)
}

func tenths(took time.Duration) time.Duration { return took.Round(100 * time.Microsecond) }

func (p *chordsProgram) modelLine() ([]byte, <-chan struct{}) {
	line, _ := json.Marshal(p.model)
	return append(line, '\n'), nil
}

// chordsModelNote is what ChordsReady says about the model.
func (o *operator) chordsModelNote(r *recording.Recorder, address string) string {
	image := r.Spec.ChordsModelImage()
	if image == "" || address == "" {
		o.chordModels.stop(r.Metadata.UID)
		return ""
	}
	said := o.chordModels.read(r.Metadata.UID, address)
	switch {
	case said.state != nil && said.state.Failure != "":
		return fmt.Sprintf("It can't use the model of %s, so it uses its own: %s", image, said.state.Failure)
	case said.state != nil:
		return "It uses the model " + said.state.Name
	case said.failure != nil:
		return fmt.Sprintf("The operator can't ask it about the model of %s: %v", image, said.failure)
	}
	return ""
}
