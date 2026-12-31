package main

// The chord finder that answers in a test. The program is a command of the recorder's image, in
// recorder/, and this has only the answer that the operator reads, about the model of the program.

import (
	"encoding/json"
	"net/http"
)

// modelsInTest has what the finder says about the model of an image.
var modelsInTest = map[string]chordsModel{
	"":               {Name: "own-1"},
	chordsModelImage: {Name: "made-up"},
	brokenModelImage: {Name: "own-1", Failure: "model.json: format is missing"},
}

func (m chordsModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != modelStatePath {
		http.NotFound(w, r)
		return
	}
	line, _ := json.Marshal(m)
	sendLines(w, r, func() ([]byte, <-chan struct{}) { return append(line, '\n'), nil })
}
