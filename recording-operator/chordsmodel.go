package main

// The net of a chord finder. The program has one of its own, and an image that has only files can
// replace it, as with the splitter's. The chord finder works without one too.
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
