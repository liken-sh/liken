// Command pack writes the files of an image with a model for the chord finder. The weights come
// from a .npz file of NumPy, with the names that PyTorch gave them. chordnet/README.md has the
// format.
//
//	go run ./chordnet/pack -name small-1 -hop 1024 -norm input -arithmetic 0.2 -net 0.3 \
//		-license LICENSE -notice NOTICE weights.npz out
package main

import (
	"archive/zip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

const (
	weightsFile = "chords.safetensors"

	// answers is how many outputs of the last layer the net uses. The others are about more kinds
	// of chords than chordnet knows.
	answers = 73
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "pack: %v\n", err)
		os.Exit(1)
	}
}

func run(arguments []string, out io.Writer) error {
	flags := flag.NewFlagSet("pack", flag.ContinueOnError)
	about := chordnet.Description{Format: chordnet.Format, Kind: chordnet.Kind, File: weightsFile, SampleRate: chordnet.Rate}
	flags.StringVar(&about.Name, "name", "", "the name of the model, which ChordsReady shows")
	flags.IntVar(&about.Hop, "hop", 512, "how many samples lie between two frames, 512 or 1024")
	flags.StringVar(&about.Norm, "norm", "layers", "layers, or input when only what comes in has a norm")
	flags.Float64Var(&about.Mix.Arithmetic, "arithmetic", 0.2, "how much the arithmetic counts")
	flags.Float64Var(&about.Mix.Net, "net", 0.3, "how much the net counts")
	flags.Float64Var(&about.Sounds, "sounds", 0, "how likely the likeliest root has to be, so that a chord sounds at all, or 0")
	flags.Func("sure", "the limits for what is sure, in JSON, if they aren't the usual ones", func(text string) error {
		return json.Unmarshal([]byte(text), &about.Sure)
	})
	license := flags.String("license", "", "the file with the license of the weights")
	notice := flags.String("notice", "", "the file that says where the weights came from")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 2 || *license == "" || *notice == "" {
		return errors.New("want -license, -notice, a .npz file, and a directory to write to")
	}
	arrays, err := readArrays(flags.Arg(0))
	if err != nil {
		return err
	}
	description, err := json.MarshalIndent(about, "", "  ")
	if err != nil {
		return err
	}
	files := map[string][]byte{chordnet.DescriptionFile: append(description, '\n'), weightsFile: safetensors(arrays)}
	for name, from := range map[string]string{"LICENSE": *license, "NOTICE": *notice} {
		if files[name], err = os.ReadFile(from); err != nil {
			return err
		}
	}
	directory := flags.Arg(1)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(directory, name), body, 0o644); err != nil {
			return err
		}
	}
	// The program that reads it knows best whether it's right.
	if _, err := chordnet.Read(directory); err != nil {
		return fmt.Errorf("the chord finder can't use the result: %w", err)
	}
	fmt.Fprintf(out, "%s has the model %s, %d bytes\n", directory, about.Name, len(files[weightsFile]))
	return nil
}

// array is one array of float32 or float16, as the file has it.
type array struct {
	kind    string
	shape   []int
	numbers []byte
}

// readArrays reads the arrays that the net uses.
func readArrays(path string) (map[string]array, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	arrays := map[string]array{}
	for _, file := range archive.File {
		name := strings.TrimPrefix(strings.TrimSuffix(file.Name, ".npy"), "audio_feature_block.")
		if !strings.HasPrefix(name, "conv") && !strings.HasPrefix(name, "lstm1.") && !strings.HasPrefix(name, "final_fc1.") {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(reader)
		if err = errors.Join(err, reader.Close()); err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		one, err := readArray(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		if strings.HasPrefix(name, "final_fc1.") && one.shape[0] > answers {
			one.numbers = one.numbers[:len(one.numbers)/one.shape[0]*answers]
			one.shape[0] = answers
		}
		arrays[name] = one
	}
	return arrays, nil
}

// numpyHeader is the text before the numbers, a dictionary of Python.
var numpyHeader = regexp.MustCompile(`^\{'descr': '<f([24])', 'fortran_order': False, 'shape': \(([0-9]+(?:, [0-9]+)*),?\), \}\s*$`)

func readArray(body []byte) (array, error) {
	const magic = "\x93NUMPY\x01\x00"
	if len(body) < len(magic)+2 || string(body[:len(magic)]) != magic {
		return array{}, errors.New("isn't a NumPy array of the version 1.0")
	}
	body = body[len(magic):]
	length := int(binary.LittleEndian.Uint16(body))
	if body = body[2:]; length > len(body) {
		return array{}, errors.New("ends in its header")
	}
	header := numpyHeader.FindSubmatch(body[:length])
	if header == nil {
		return array{}, fmt.Errorf("has the header %q, want float32 or float16 with the last dimension together", body[:length])
	}
	one, size := array{kind: "F32", numbers: body[length:]}, 4
	if string(header[1]) == "2" {
		one.kind, size = "F16", 2
	}
	for _, text := range strings.Split(string(header[2]), ", ") {
		number, err := strconv.Atoi(text)
		if err != nil {
			return array{}, err
		}
		one.shape = append(one.shape, number)
		size *= number
	}
	if size != len(one.numbers) {
		return array{}, fmt.Errorf("has %d bytes of numbers, want %d for the shape %v", len(one.numbers), size, one.shape)
	}
	return one, nil
}

func safetensors(arrays map[string]array) []byte {
	type about struct {
		Type    string `json:"dtype"`
		Shape   []int  `json:"shape"`
		Offsets [2]int `json:"data_offsets"`
	}
	header, data := map[string]about{}, []byte{}
	for _, name := range slices.Sorted(maps.Keys(arrays)) {
		one := arrays[name]
		header[name] = about{one.kind, one.shape, [2]int{len(data), len(data) + len(one.numbers)}}
		data = append(data, one.numbers...)
	}
	text, _ := json.Marshal(header)
	for len(text)%8 != 0 {
		text = append(text, ' ') // The numbers begin at a multiple of 8.
	}
	return slices.Concat(binary.LittleEndian.AppendUint64(nil, uint64(len(text))), text, data)
}
