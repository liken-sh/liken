// Package chordnet runs a small neural net that hears chords in a song. The net needs some
// seconds of what comes after a chord, so it only helps where people hear the song later.
//
// The weights come from outside, as files in a directory. Read trusts nothing in them.
//
// It's plain Go without goroutines, a network, or a clock, and it makes no garbage after New.
package chordnet

import (
	"bytes"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	// The description and the weights can't be larger than this. The weights of a net of the
	// largest size are 2 MB.
	mostDescription = 64 << 10
	mostWeights     = 8 << 20
	mostHeader      = 256 << 10

	// largest is the largest weight that counts as one. A net that learned well has weights
	// around 1, and the arithmetic has to stay far from the end of float32.
	largest = 1000

	// DescriptionFile names the weights, and Format is the one that they have.
	DescriptionFile = "model.json"
	Format          = "safetensors"

	// With normLayers, each layer measures its planes against what they were in the last
	// seconds. With normInput, only the frames that come in are measured like that, and the
	// weights have the rest in them.
	normLayers = "layers"
	normInput  = "input"
)

// Model is a net that Read has checked.
type Model struct {
	// Name is what the description calls it.
	Name string

	hop    int  // samples between two frames
	norms  bool // of the layers
	mix    Mix
	sure   Sure
	sounds float64

	convolutions   [layers]convolution
	ahead, back    memory
	answers        int
	fromAhead      []float32 // answers rows of cells numbers
	fromBack       []float32
	answerConstant []float32
}

// Description is model.json.
type Description struct {
	Name       string `json:"name"`
	Format     string `json:"format"`
	Kind       string `json:"kind"`
	File       string `json:"file"`
	SampleRate int    `json:"sampleRate"`
	Hop        int    `json:"hop"`
	Norm       string `json:"norm"`
	Mix        Mix    `json:"mix"`
	Sure       Sure   `json:"sure,omitzero"`

	// Sounds is how likely the likeliest root has to be for the net, from 0 to 1. Below that, no
	// chord sounds, as in drums or speech. 0 is no limit.
	Sounds float64 `json:"sounds,omitempty"`
}

// Sure says what has to be true before a person may rely on a chord. A net that is more certain than
// it's right needs higher limits. A limit that is 0 is the usual one of chordear.
type Sure struct {
	Root   float64   `json:"root,omitempty"`   // how likely the root of a chord is, from 0 to 1
	Third  float64   `json:"third,omitempty"`  // the same for major or minor, when the root is right
	Lately float64   `json:"lately,omitempty"` // the same for the roots of the last seconds together
	Longer float64   `json:"longer,omitempty"` // the same for the roots of the last minute, or 0 for none
	Next   *SureNext `json:"next,omitempty"`   // the next chord, which has the limits above without it
}

// SureNext is for the next chord. A Root that is 0 is the one of Sure, and another limit that is 0
// doesn't count.
type SureNext struct {
	Root    float64 `json:"root,omitempty"`    // how likely its root is, from 0 to 1
	Present float64 `json:"present,omitempty"` // the same for the chord that a person hears now
	Lately  float64 `json:"lately,omitempty"`  // the same for the roots of the last seconds together
	Longer  float64 `json:"longer,omitempty"`  // the same for the roots of the last minute
	Heard   float64 `json:"heard,omitempty"`   // how many seconds it lasts at least, as far as it was heard
	Changes float64 `json:"changes,omitempty"` // how many chords a minute began lately, at most
}

func (s Sure) valid() bool {
	limits := []float64{s.Root, s.Third, s.Lately, s.Longer}
	if s.Next != nil {
		if s.Next.Heard < 0 || s.Next.Changes < 0 {
			return false
		}
		limits = append(limits, s.Next.Root, s.Next.Present, s.Next.Lately, s.Next.Longer)
	}
	return !slices.ContainsFunc(limits, func(limit float64) bool { return limit < 0 || limit > 1 })
}

// Mix is how much each side counts where both know something about a sound.
type Mix struct {
	Arithmetic float64 `json:"arithmetic"`
	Net        float64 `json:"net"`
}

// mostMix is far more than a sensible one.
const mostMix = 10

//go:embed own/model.json own/*.safetensors
var ownFiles embed.FS

// Own returns the net that is part of the program. train/ has the scripts that made it.
func Own() (*Model, error) {
	files, err := fs.Sub(ownFiles, "own")
	if err != nil {
		return nil, err
	}
	return read(files)
}

// Read reads model.json and the weights that it names from a directory.
func Read(directory string) (*Model, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	model, err := read(root.FS())
	if err != nil {
		return nil, errors.New(readable(err.Error()))
	}
	return model, nil
}

// readable cuts a text that can have a piece of somebody's file in it, because it goes into the
// log and into a condition.
func readable(text string) string {
	const most = 300
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, text)
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most]) + "..."
	}
	return text
}

func read(files fs.FS) (*Model, error) {
	body, err := readFile(files, DescriptionFile, mostDescription)
	if err != nil {
		return nil, err
	}
	var about Description
	if err := json.Unmarshal(body, &about); err != nil {
		return nil, fmt.Errorf("%s: %w", DescriptionFile, err)
	}
	switch {
	case strings.ContainsFunc(about.Name, func(r rune) bool { return !unicode.IsPrint(r) }):
		return nil, fmt.Errorf("%s: name has a character that nobody can read", DescriptionFile)
	case about.Name == "" || len(about.Name) > 100:
		return nil, fmt.Errorf("%s: name is empty or longer than 100 characters", DescriptionFile)
	case about.Format != Format:
		return nil, fmt.Errorf("%s: format is %.40q, want %q", DescriptionFile, about.Format, Format)
	case about.Kind != Kind:
		return nil, fmt.Errorf("%s: kind is %.40q, want %q", DescriptionFile, about.Kind, Kind)
	case about.SampleRate != Rate:
		return nil, fmt.Errorf("%s: sampleRate is %d, want %d", DescriptionFile, about.SampleRate, Rate)
	case about.Hop != 512 && about.Hop != 1024:
		return nil, fmt.Errorf("%s: hop is %d, want 512 or 1024", DescriptionFile, about.Hop)
	case about.Norm != normLayers && about.Norm != normInput:
		return nil, fmt.Errorf("%s: norm is %.40q, want %q or %q", DescriptionFile, about.Norm, normLayers, normInput)
	case !(about.Mix.Net > 0 && about.Mix.Net <= mostMix && about.Mix.Arithmetic >= 0 && about.Mix.Arithmetic <= mostMix):
		return nil, fmt.Errorf("%s: mix is %+v, want net above 0 and arithmetic from 0 on, both up to %d", DescriptionFile, about.Mix, mostMix)
	case about.Sounds < 0 || about.Sounds > 1:
		return nil, fmt.Errorf("%s: sounds is %v, want a number from 0 to 1", DescriptionFile, about.Sounds)
	case !about.Sure.valid():
		return nil, fmt.Errorf("%s: sure has a limit below 0, or a likelihood above 1", DescriptionFile)
	case about.File == "" || filepath.Base(about.File) != about.File:
		return nil, fmt.Errorf("%s: file is %.100q, want the name of a file beside it", DescriptionFile, about.File)
	}
	// A misspelled limit would else be the same as none.
	strict := json.NewDecoder(bytes.NewReader(body))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&about); err != nil {
		return nil, fmt.Errorf("%s: %w", DescriptionFile, err)
	}
	if body, err = readFile(files, about.File, mostWeights); err != nil {
		return nil, err
	}
	model, err := parse(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", about.File, err)
	}
	model.sounds = about.Sounds
	model.Name, model.hop, model.norms, model.mix, model.sure = about.Name, about.Hop, about.Norm == normLayers, about.Mix, about.Sure
	return model, nil
}

// readFile reads a plain file that isn't too big. It looks before it opens the file, because
// opening a pipe waits for somebody to write.
func readFile(files fs.FS, name string, most int64) ([]byte, error) {
	info, err := fs.Stat(files, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a file", name)
	}
	file, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > most {
		return nil, fmt.Errorf("%s has more than %d bytes", name, most)
	}
	return body, nil
}

// tensors are the arrays of a safetensors file: 8 bytes with the length of a header, the
// header in JSON, and the numbers.
type tensors struct {
	header map[string]json.RawMessage
	data   []byte
}

func openTensors(body []byte) (*tensors, error) {
	if len(body) < 8 {
		return nil, errors.New("too short for a safetensors file")
	}
	length := binary.LittleEndian.Uint64(body)
	if length > mostHeader || length > uint64(len(body)-8) {
		return nil, fmt.Errorf("the header has %d bytes, more than the file or than %d", length, mostHeader)
	}
	t := &tensors{data: body[8+length:]}
	if err := json.Unmarshal(body[8:8+length], &t.header); err != nil {
		return nil, fmt.Errorf("the header: %w", err)
	}
	return t, nil
}

// array returns the numbers of one tensor. Its shape can't be other than the one asked for.
func (t *tensors) array(name string, shape ...int) ([]float32, error) {
	about, err := t.about(name)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(about.Shape, shape) {
		return nil, fmt.Errorf("%s has the shape %v, want %v", name, about.Shape, shape)
	}
	count, wide := 1, int64(4)
	if about.Type == half {
		wide = 2
	}
	for _, size := range shape {
		count *= size
	}
	from, to := about.Offsets[0], about.Offsets[1]
	if from < 0 || to > int64(len(t.data)) || to-from != wide*int64(count) {
		return nil, fmt.Errorf("%s has the offsets %d to %d, want %d bytes of the file's %d", name, from, to, wide*int64(count), len(t.data))
	}
	numbers := make([]float32, count)
	for i := range numbers {
		var value float32
		if at := t.data[from+wide*int64(i):]; wide == 2 {
			value = ofHalf(binary.LittleEndian.Uint16(at))
		} else {
			value = math.Float32frombits(binary.LittleEndian.Uint32(at))
		}
		if !(value >= -largest && value <= largest) { // also when it isn't a number
			return nil, fmt.Errorf("%s has the number %v at %d, want one between -%d and %d", name, value, i, largest, largest)
		}
		numbers[i] = value
	}
	return numbers, nil
}

// half and single are the types of numbers in a safetensors file that the net can have. A half has
// 11 bits of precision, enough for a net, and makes a file half as large.
const (
	half   = "F16"
	single = "F32"
)

func ofHalf(bits uint16) float32 {
	sign, exponent, rest := uint32(bits>>15)<<31, uint32(bits>>10&31), uint32(bits&1023)
	switch exponent {
	case 0: // too small for a leading 1
		return math.Float32frombits(sign | math.Float32bits(float32(rest)/(1<<24)))
	case 31: // infinite, or no number
		return math.Float32frombits(sign | 255<<23 | rest<<13)
	}
	return math.Float32frombits(sign | (exponent+127-15)<<23 | rest<<13)
}

type tensorAbout struct {
	Type    string   `json:"dtype"`
	Shape   []int    `json:"shape"`
	Offsets [2]int64 `json:"data_offsets"`
}

func (t *tensors) about(name string) (tensorAbout, error) {
	var about tensorAbout
	raw, ok := t.header[name]
	if !ok {
		return about, fmt.Errorf("%s is missing", name)
	}
	if err := json.Unmarshal(raw, &about); err != nil {
		return about, fmt.Errorf("%s: %w", name, err)
	}
	if about.Type != single && about.Type != half {
		return about, fmt.Errorf("%s has numbers of the type %.20q, want %s or %s", name, about.Type, single, half)
	}
	if len(about.Shape) > 4 {
		return about, fmt.Errorf("%s has %d dimensions, want at most 4", name, len(about.Shape))
	}
	return about, nil
}

// size returns the length of a tensor with one dimension, from 1 to most.
func (t *tensors) size(name string, most int) (int, error) {
	about, err := t.about(name)
	if err != nil {
		return 0, err
	}
	if len(about.Shape) != 1 || about.Shape[0] < 1 || about.Shape[0] > most {
		return 0, fmt.Errorf("%s has the shape %v, want one size from 1 to %d", name, about.Shape, most)
	}
	return about.Shape[0], nil
}

// parse builds the net from its weights, with the names that PyTorch gave them.
func parse(body []byte) (*Model, error) {
	t, err := openTensors(body)
	if err != nil {
		return nil, err
	}
	model := &Model{}
	planes := 1
	for i, name := range layerNames {
		c := convolution{from: planes}
		if c.to, err = t.size(name+".bias", mostPlanes[i]); err != nil {
			return nil, err
		}
		if c.constant, err = t.array(name+".bias", c.to); err != nil {
			return nil, err
		}
		weights, err := t.array(name+".weight", c.to, c.from, 3, 3)
		if err != nil {
			return nil, err
		}
		c.weights = make([][9]float32, c.to*c.from)
		for j := range c.weights {
			c.weights[j] = [9]float32(weights[9*j:])
		}
		model.convolutions[i], planes = c, c.to
	}
	if model.ahead, err = readMemory(t, planes*lastBins, ""); err != nil {
		return nil, err
	}
	if model.back, err = readMemory(t, planes*lastBins, "_reverse"); err != nil {
		return nil, err
	}
	if model.back.cells != model.ahead.cells {
		return nil, fmt.Errorf("the LSTM has %d cells one way and %d the other", model.ahead.cells, model.back.cells)
	}
	if model.answers, err = t.size("final_fc1.bias", mostAnswers); err != nil {
		return nil, err
	}
	if model.answers != mostAnswers && model.answers != fewAnswers {
		return nil, fmt.Errorf("final_fc1.bias has the length %d, want %d or %d", model.answers, fewAnswers, mostAnswers)
	}
	weights, err := t.array("final_fc1.weight", model.answers, 2*model.ahead.cells)
	if err != nil {
		return nil, err
	}
	for row := range slices.Chunk(weights, 2*model.ahead.cells) {
		model.fromAhead = append(model.fromAhead, row[:model.ahead.cells]...)
		model.fromBack = append(model.fromBack, row[model.ahead.cells:]...)
	}
	model.answerConstant, err = t.array("final_fc1.bias", model.answers)
	return model, err
}

// readMemory reads one direction of the LSTM. PyTorch has two constants for each gate, which only
// ever count together.
func readMemory(t *tensors, inputs int, direction string) (memory, error) {
	gates, err := t.size("lstm1.bias_ih_l0"+direction, 4*mostCells)
	if err != nil {
		return memory{}, err
	}
	if gates%4 != 0 {
		return memory{}, fmt.Errorf("lstm1.bias_ih_l0%s has the length %d, want a multiple of 4", direction, gates)
	}
	m := memory{inputs: inputs, cells: gates / 4}
	var other []float32
	for _, each := range []struct {
		name  string
		to    *[]float32
		shape []int
	}{
		{"weight_ih", &m.fromInput, []int{gates, inputs}}, {"weight_hh", &m.fromLast, []int{gates, m.cells}},
		{"bias_ih", &m.constant, []int{gates}}, {"bias_hh", &other, []int{gates}},
	} {
		if *each.to, err = t.array("lstm1."+each.name+"_l0"+direction, each.shape...); err != nil {
			return memory{}, err
		}
	}
	for i, value := range other {
		m.constant[i] += value
	}
	return m, nil
}
