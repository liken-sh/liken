package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"testing"
)

// waveHeader returns the header that audio-api sends.
func waveHeader(rate, channels, bits int) []byte {
	const unknown = 0xFFFFFFFF
	out := append([]byte("RIFF"), 0xFF, 0xFF, 0xFF, 0xFF)
	out = append(out, "WAVEfmt "...)
	out = binary.LittleEndian.AppendUint32(out, 16)
	out = binary.LittleEndian.AppendUint16(out, wavePCM)
	out = binary.LittleEndian.AppendUint16(out, uint16(channels))
	out = binary.LittleEndian.AppendUint32(out, uint32(rate))
	out = binary.LittleEndian.AppendUint32(out, uint32(rate*channels*bits/8))
	out = binary.LittleEndian.AppendUint16(out, uint16(channels*bits/8))
	out = binary.LittleEndian.AppendUint16(out, uint16(bits))
	return binary.LittleEndian.AppendUint32(append(out, "data"...), unknown)
}

func TestTheWaveHeader(t *testing.T) {
	t.Parallel()
	plain := waveHeader(48000, 18, 16)
	odd := slices.Concat(plain[:12], []byte("LIST\x03\x00\x00\x00abc\x00"), plain[12:])
	cases := []struct {
		name   string
		header []byte
		want   waveFormat
		fails  string
	}{
		{"as audio-api sends it", plain, waveFormat{48000, 18}, ""},
		{"with another chunk of an odd length", odd, waveFormat{48000, 18}, ""},
		{"another format", []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00"), waveFormat{}, "want a RIFF WAVE header"},
		{"24-bit samples", waveHeader(48000, 2, 24), waveFormat{}, "want 16-bit PCM"},
		{"no channels", waveHeader(48000, 0, 16), waveFormat{}, "0 channels"},
		{"no rate", waveHeader(0, 2, 16), waveFormat{}, "at 0 Hz"},
		{"no fmt chunk", slices.Concat(plain[:12], plain[36:]), waveFormat{}, "no fmt chunk"},
		{"a short fmt chunk", slices.Concat(plain[:12], []byte("fmt \x02\x00\x00\x00ab")), waveFormat{}, "2 bytes"},
		{"a chunk that never ends", slices.Concat(plain[:12], []byte("LIST\xFF\xFF\xFF\x7F")), waveFormat{}, "want at most"},
		{"a stream that ends at once", nil, waveFormat{}, "EOF"},
		{"a stream that ends before the samples", plain[:20], waveFormat{}, "EOF"},
		{"a stream that ends between two chunks", plain[:36], waveFormat{}, "EOF"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stream := bytes.NewReader(append(slices.Clone(c.header), "samples"...))
			if strings.HasPrefix(c.name, "a stream") {
				stream = bytes.NewReader(c.header)
			}
			got, err := readWaveHeader(stream)
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) {
					t.Errorf("the error is %v, want one with %q", err, c.fails)
				}
				return
			}
			rest, _ := io.ReadAll(stream)
			if err != nil || got != c.want || string(rest) != "samples" {
				t.Errorf("got %+v, %v, and %q is left, want %+v and the samples", got, err, rest, c.want)
			}
		})
	}
}
