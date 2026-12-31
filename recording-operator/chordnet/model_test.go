package chordnet

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unicode"
)

const goodDescription = `{"name": "made-up", "format": "safetensors", "kind": "chords-cqt-1", "file": "chords.safetensors", "sampleRate": 22050, "hop": 512, "norm": "layers", "mix": {"arithmetic": 0.25, "net": 0.2}}`

func goodWeights(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "chords.safetensors"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func directoryWith(t *testing.T, description string, weights []byte) string {
	t.Helper()
	directory := t.TempDir()
	for name, body := range map[string][]byte{"model.json": []byte(description), "chords.safetensors": weights} {
		if err := os.WriteFile(filepath.Join(directory, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func refuses(t *testing.T, directory, want string) {
	t.Helper()
	model, err := Read(directory)
	if err == nil {
		t.Fatalf("got the model %q, want an error with %q", model.Name, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("got the error %q, want one with %q", err, want)
	}
	// It goes into the log and into a condition.
	if text := err.Error(); len(text) > 400 || strings.ContainsFunc(text, unicode.IsControl) {
		t.Errorf("the error has %d bytes, or characters that nobody can read", len(text))
	}
}

func TestADescriptionThatIsWrong(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ from, to, want string }{
		"no JSON":             {"{", "[", "model.json: "},
		"no name":             {`"made-up"`, `""`, "model.json: name is empty"},
		"another format":      {`"safetensors"`, `"onnx"`, `model.json: format is "onnx", want "safetensors"`},
		"another kind":        {`"chords-cqt-1"`, `"drums"`, `model.json: kind is "drums", want "chords-cqt-1"`},
		"another rate":        {"22050", "44100", "model.json: sampleRate is 44100, want 22050"},
		"another hop":         {"512", "0", "model.json: hop is 0, want 512 or 1024"},
		"another norm":        {`"layers"`, `"batch"`, `model.json: norm is "batch", want "layers" or "input"`},
		"no mix":              {`"net": 0.2`, `"other": 0.2`, "model.json: mix is {Arithmetic:0.25 Net:0}"},
		"no net in the mix":   {`"net": 0.2`, `"net": 0`, "model.json: mix is {Arithmetic:0.25 Net:0}"},
		"a misspelled limit":  {`"norm"`, `"sure": {"rot": 0.99}, "norm"`, `model.json: json: unknown field "rot"`},
		"more after the end":  {`0.2}}`, `0.2}} {}`, "model.json: invalid character '{' after top-level value"},
		"a name with lines":   {`"made-up"`, `"made\nup"`, "model.json: name has a character that nobody can read"},
		"a huge number":       {`"hop": 512`, `"hop": 1` + strings.Repeat("0", 60000), "model.json: json: cannot unmarshal number 1000"},
		"a huge mix":          {"0.25", "1e300", "model.json: mix is"},
		"a huge sounds":       {`"norm"`, `"sounds": 2, "norm"`, "model.json: sounds is 2"},
		"a limit above 1":     {`"norm"`, `"sure": {"next": {"present": 1.5}}, "norm"`, "model.json: sure has"},
		"a limit below 0":     {`"norm"`, `"sure": {"root": -1}, "norm"`, "model.json: sure has"},
		"less than no chords": {`"norm"`, `"sure": {"next": {"changes": -1}}, "norm"`, "model.json: sure has"},
		"no file":             {`"chords.safetensors"`, `""`, "model.json: file is"},
		"a file elsewhere":    {`"chords.safetensors"`, `"../chords.safetensors"`, "model.json: file is"},
		"a file that's gone":  {`"chords.safetensors"`, `"other.safetensors"`, "no such file"},
		"the directory again": {`"chords.safetensors"`, `"."`, "isn't a file"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			description := strings.Replace(goodDescription, test.from, test.to, 1)
			if description == goodDescription {
				t.Fatalf("%q isn't in the description", test.from)
			}
			refuses(t, directoryWith(t, description, goodWeights(t)), test.want)
		})
	}
}

// edited changes the header of the good weights, and leaves the numbers.
func edited(t *testing.T, change func(header map[string]map[string]any)) []byte {
	t.Helper()
	body := goodWeights(t)
	length := binary.LittleEndian.Uint64(body)
	var header map[string]map[string]any
	if err := json.Unmarshal(body[8:8+length], &header); err != nil {
		t.Fatal(err)
	}
	change(header)
	text, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Join([][]byte{binary.LittleEndian.AppendUint64(nil, uint64(len(text))), text, body[8+length:]}, nil)
}

func TestWeightsThatAreWrong(t *testing.T) {
	t.Parallel()
	good := goodWeights(t)
	header := 8 + int(binary.LittleEndian.Uint64(good))
	number := func(value float32) []byte {
		body := bytes.Clone(good)
		binary.LittleEndian.PutUint32(body[header+400:], math.Float32bits(value))
		return body
	}
	set := func(tensor, field string, value any) []byte {
		return edited(t, func(header map[string]map[string]any) { header[tensor][field] = value })
	}
	for name, test := range map[string]struct {
		weights []byte
		want    string
	}{
		"empty":                     {nil, "too short"},
		"too big":                   {make([]byte, mostWeights+1), "has more than"},
		"a header longer than that": {binary.LittleEndian.AppendUint64(nil, 1<<63), "the header has"},
		"a header without JSON":     {append(binary.LittleEndian.AppendUint64(nil, 4), "abcd"...), "the header: "},
		"an end that's missing":     {good[:len(good)-1], "has the offsets"},
		"not a number":              {number(float32(math.NaN())), "has the number NaN"},
		"infinite":                  {number(float32(math.Inf(1))), "has the number +Inf"},
		"a huge number":             {number(1e9), "has the number 1e+09"},
		"a tensor less":             {edited(t, func(h map[string]map[string]any) { delete(h, "conv3b.weight") }), "conv3b.weight is missing"},
		"doubles":                   {set("conv1a.bias", "dtype", "F64"), `conv1a.bias has numbers of the type "F64"`},
		"halves of another size":    {set("conv1a.bias", "dtype", "F16"), "conv1a.bias has the offsets"},
		"another shape":             {set("conv2a.weight", "shape", []int{2, 3, 3, 3}), "conv2a.weight has the shape [2 3 3 3], want [3 2 3 3]"},
		"too many planes":           {set("conv1a.bias", "shape", []int{17}), "conv1a.bias has the shape [17], want one size from 1 to 16"},
		"many dimensions":           {set("conv1a.bias", "shape", make([]int, 1000)), "conv1a.bias has 1000 dimensions"},
		"no planes":                 {set("conv1a.bias", "shape", []int{0}), "conv1a.bias has the shape [0]"},
		"a negative offset":         {set("conv1a.bias", "data_offsets", []int{-8, 0}), "conv1a.bias has the offsets -8 to 0"},
		"offsets that wrap":         {set("conv1a.bias", "data_offsets", []int64{math.MinInt64, math.MaxInt64}), "conv1a.bias has the offsets"},
		"other answers":             {set("final_fc1.bias", "shape", []int{72}), "final_fc1.bias has the length 72, want 24 or 73"},
		"gates that don't divide":   {set("lstm1.bias_ih_l0", "shape", []int{23}), "want a multiple of 4"},
		"directions that differ":    {edited(t, shorterBack), "6 cells one way and 1 the other"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			refuses(t, directoryWith(t, goodDescription, test.weights), test.want)
		})
	}
}

func shorterBack(header map[string]map[string]any) {
	for name, shape := range map[string][]int{"bias_ih": {4}, "bias_hh": {4}, "weight_ih": {4, 15}, "weight_hh": {4, 1}} {
		size := 4
		for _, each := range shape {
			size *= each
		}
		header["lstm1."+name+"_l0_reverse"] = map[string]any{"dtype": "F32", "shape": shape, "data_offsets": []int{0, size}}
	}
}

// Opening a pipe would wait until somebody writes to it.
func TestAPipeInPlaceOfTheWeights(t *testing.T) {
	t.Parallel()
	directory := directoryWith(t, goodDescription, nil)
	path := filepath.Join(directory, "chords.safetensors")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	refuses(t, directory, "isn't a file")
}

func TestADirectoryWithoutAModel(t *testing.T) {
	t.Parallel()
	refuses(t, t.TempDir(), "model.json")
	refuses(t, filepath.Join(t.TempDir(), "gone"), "no such file")
}

func TestAHalfFloat(t *testing.T) {
	t.Parallel()
	for bits, want := range map[uint16]float32{
		0x3c00: 1, 0xc000: -2, 0x3555: 0.333251953125, 0x7bff: 65504, 0x0400: 1.0 / (1 << 14), 0: 0,
		0x0001: 1.0 / (1 << 24), 0x83ff: -1023.0 / (1 << 24), 0x7c00: float32(math.Inf(1)), 0xfc00: float32(math.Inf(-1)),
	} {
		if got := ofHalf(bits); got != want {
			t.Errorf("%#04x is %v, want %v", bits, got, want)
		}
	}
	if got := ofHalf(0x7e00); got == got {
		t.Errorf("0x7e00 is %v, want no number", got)
	}
}

func TestTheNetOfTheProgram(t *testing.T) {
	t.Parallel()
	model, err := Own()
	if err != nil {
		t.Fatal(err)
	}
	if model.Name == "" || model.hop != 1024 || model.norms {
		t.Errorf("it is %q with a hop of %d and norms in its layers: %t", model.Name, model.hop, model.norms)
	}
}
