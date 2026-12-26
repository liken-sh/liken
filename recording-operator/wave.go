package main

// The start of a RIFF WAVE stream. audio-api sends the sound of a Source in
// one that never ends, so the sizes in its header mean nothing.

import (
	"encoding/binary"
	"fmt"
	"io"
)

// waveFormat is a stream of interleaved 16-bit samples.
type waveFormat struct{ rate, channels int }

// bytesOf returns the size of a number of frames.
func (f waveFormat) bytesOf(frames int) int { return frames * f.channels * 2 }

const (
	wavePCM        = 1
	waveExtensible = 0xFFFE

	// longestChunk bounds what is read before the samples. A chunk there has
	// some text about the file at most.
	longestChunk = 64 * 1024
)

// readWaveHeader reads up to the first sample.
func readWaveHeader(stream io.Reader) (waveFormat, error) {
	var riff [12]byte
	if _, err := io.ReadFull(stream, riff[:]); err != nil {
		return waveFormat{}, fmt.Errorf("reading the WAVE header: %w", err)
	}
	if string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return waveFormat{}, fmt.Errorf("the stream starts with %q, want a RIFF WAVE header", riff[:])
	}
	var format waveFormat
	for {
		var head [8]byte
		if _, err := io.ReadFull(stream, head[:]); err != nil {
			return waveFormat{}, fmt.Errorf("reading a chunk of the WAVE header: %w", err)
		}
		name, size := string(head[:4]), int64(binary.LittleEndian.Uint32(head[4:]))
		if name == "data" {
			if format.channels == 0 {
				return waveFormat{}, fmt.Errorf("the WAVE header has no fmt chunk")
			}
			return format, nil
		}
		if size > longestChunk {
			return waveFormat{}, fmt.Errorf("the WAVE header has a %q chunk of %d bytes, want at most %d", name, size, longestChunk)
		}
		// A chunk has an even length, and size leaves out the last byte.
		body := make([]byte, size+size%2)
		if _, err := io.ReadFull(stream, body); err != nil {
			return waveFormat{}, fmt.Errorf("reading the %q chunk of the WAVE header: %w", name, err)
		}
		if name == "fmt " {
			var err error
			if format, err = readFormat(body); err != nil {
				return waveFormat{}, err
			}
		}
	}
}

func readFormat(body []byte) (waveFormat, error) {
	if len(body) < 16 {
		return waveFormat{}, fmt.Errorf("the fmt chunk has %d bytes, want at least 16", len(body))
	}
	coding, bits := binary.LittleEndian.Uint16(body), binary.LittleEndian.Uint16(body[14:])
	format := waveFormat{channels: int(binary.LittleEndian.Uint16(body[2:])), rate: int(binary.LittleEndian.Uint32(body[4:]))}
	switch {
	case coding != wavePCM && coding != waveExtensible || bits != 16:
		return waveFormat{}, fmt.Errorf("the samples have the coding %d and %d bits, want 16-bit PCM", coding, bits)
	case format.channels < 1 || format.channels > 1024 || format.rate < pitchRate || format.rate > 768000:
		return waveFormat{}, fmt.Errorf("the stream has %d channels at %d Hz, want 1 to 1024 at 8000 to 768000 Hz", format.channels, format.rate)
	}
	return format, nil
}
