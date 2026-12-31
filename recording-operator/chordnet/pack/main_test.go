package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// numpyFile writes the small net of chordnet's tests as NumPy would. change can edit the header
// of an array.
func numpyFile(t *testing.T, change func(name, header string) string) string {
	t.Helper()
	body, err := os.ReadFile("../testdata/chords.safetensors")
	if err != nil {
		t.Fatal(err)
	}
	length := binary.LittleEndian.Uint64(body)
	var header map[string]struct {
		Shape   []int  `json:"shape"`
		Offsets [2]int `json:"data_offsets"`
	}
	if err := json.Unmarshal(body[8:8+length], &header); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "weights.npz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	add := func(name string, shape []int, numbers []byte) {
		entry, err := archive.Create(name + ".npy")
		if err != nil {
			t.Fatal(err)
		}
		sizes := strings.ReplaceAll(strings.Trim(fmt.Sprint(shape), "[]"), " ", ", ")
		if len(shape) == 1 {
			sizes += ","
		}
		text := change(name, fmt.Sprintf("{'descr': '<f4', 'fortran_order': False, 'shape': (%s), }\n", sizes))
		_, _ = entry.Write(binary.LittleEndian.AppendUint16([]byte("\x93NUMPY\x01\x00"), uint16(len(text))))
		_, _ = entry.Write(append([]byte(text), numbers...))
	}
	for name, each := range header {
		numbers := body[8+int(length)+each.Offsets[0] : 8+int(length)+each.Offsets[1]]
		switch {
		case strings.HasPrefix(name, "conv"):
			name = "audio_feature_block." + name
		case strings.HasPrefix(name, "final_fc1."):
			// The net of the paper has more answers than the chord finder uses.
			numbers = append(bytes.Clone(numbers), numbers[:27*len(numbers)/each.Shape[0]]...)
			each.Shape[0] += 27
		}
		add(name, each.Shape, numbers)
	}
	add("condition_linear.bias", []int{1}, make([]byte, 4))
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func unchanged(_, header string) string { return header }

func TestItPacksWhatTheChordFinderReads(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "image")
	var said bytes.Buffer
	if err := run([]string{"-name", "made-up", "-sure", `{"root": 0.8}`, "-license", "main.go", "-notice", "main_test.go", numpyFile(t, unchanged), out}, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "has the model made-up") {
		t.Errorf("it says %q", said.String())
	}
	model, err := chordnet.Read(out)
	if err != nil || model.Name != "made-up" {
		t.Fatalf("the chord finder reads %+v, %v", model, err)
	}
	if about, _ := os.ReadFile(filepath.Join(out, "model.json")); !strings.Contains(string(about), `"root": 0.8`) {
		t.Errorf("model.json has no limit for the root: %s", about)
	}
	want, _ := os.ReadFile("../testdata/chords.safetensors")
	got, _ := os.ReadFile(filepath.Join(out, "chords.safetensors"))
	if !bytes.Equal(got[8+binary.LittleEndian.Uint64(got):], want[8+binary.LittleEndian.Uint64(want):]) {
		t.Error("the numbers aren't those of the weights")
	}
	for name, from := range map[string]string{"LICENSE": "main.go", "NOTICE": "main_test.go"} {
		got, _ := os.ReadFile(filepath.Join(out, name))
		if want, _ := os.ReadFile(from); !bytes.Equal(got, want) {
			t.Errorf("%s isn't the one that somebody gave", name)
		}
	}
}

func TestItRefusesWhatTheChordFinderCannotUse(t *testing.T) {
	t.Parallel()
	replaced := func(array, from, to string) func(string, string) string {
		return func(name, header string) string {
			if strings.HasSuffix(name, array) {
				return strings.Replace(header, from, to, 1)
			}
			return header
		}
	}
	good := []string{"-name", "a", "-license", "main.go", "-notice", "main.go"}
	for name, test := range map[string]struct {
		flags  []string
		change func(string, string) string
		want   string
	}{
		"no license":           {[]string{"-name", "a", "-notice", "main.go"}, unchanged, "want -license"},
		"no name":              {[]string{"-license", "main.go", "-notice", "main.go"}, unchanged, "can't use the result: model.json: name is empty"},
		"a flag it lacks":      {[]string{"-other"}, unchanged, "-other"},
		"a notice that's gone": {[]string{"-name", "a", "-license", "main.go", "-notice", "gone"}, unchanged, "no such file"},
		"doubles":              {good, replaced("conv1a.bias", "<f4", "<f8"), "conv1a.bias.npy: has the header"},
		"another size":         {good, replaced("conv1a.bias", "(2,)", "(3,)"), "has 8 bytes of numbers, want 12"},
		"another net":          {good, replaced("conv1a.weight", "(2, 1, 3, 3)", "(1, 2, 3, 3)"), "can't use the result: chords.safetensors: conv1a.weight has the shape"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := run(append(test.flags, numpyFile(t, test.change), t.TempDir()), &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got the error %v, want one with %q", err, test.want)
			}
		})
	}
	if err := run(append(good, "main.go", t.TempDir()), &bytes.Buffer{}); err == nil {
		t.Error("a file that is no archive works, want an error")
	}
}

func TestAnArrayOfHalves(t *testing.T) {
	t.Parallel()
	const header = "{'descr': '<f2', 'fortran_order': False, 'shape': (2, 1), }\n"
	one, err := readArray([]byte("\x93NUMPY\x01\x00" + string(rune(len(header))) + "\x00" + header + "\x00\x3c\x00\x40"))
	if err != nil || one.kind != "F16" || len(one.numbers) != 4 {
		t.Errorf("it is %+v, %v, want 2 numbers of the type F16", one, err)
	}
}

func TestAnArrayThatIsCutOff(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"", "\x93NUMPY\x02\x00\x00\x00", "\x93NUMPY\x01\x00\xff\x00{"} {
		if one, err := readArray([]byte(body)); err == nil {
			t.Errorf("%q gives %+v, want an error", body, one)
		}
	}
}
