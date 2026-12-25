package peers

import (
	"bytes"
	"encoding/binary"
	"io"
	"strconv"
	"testing"
)

func TestFrame(t *testing.T) {
	for _, n := range []int{0, 1, 64 << 10, MaxBody} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			b := bytes.Repeat([]byte{42}, n)
			var wire bytes.Buffer
			check(t, writeFrame(&wire, data, b))
			kind, body, err := readFrame(&wire)
			check(t, err)
			equal(t, kind, data)
			equal(t, body, b)
		})
	}
}

func FuzzReadFrame(f *testing.F) {
	f.Add([]byte{0, 0, 0, 2, 2, 0})
	f.Add([]byte{255, 255, 255, 255, 0})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, raw []byte) {
		r := bytes.NewReader(raw)
		kind, body, err := readFrame(r)
		if err != nil {
			return
		}
		if len(body) > MaxBody || int(binary.BigEndian.Uint32(raw)) != 1+len(body) {
			t.Fatal("invalid frame length")
		}
		var wire bytes.Buffer
		check(t, writeFrame(&wire, kind, body))
		equal(t, wire.Bytes(), raw[:len(raw)-r.Len()])
	})
}

func TestTruncatedBody(t *testing.T) {
	_, _, err := readFrame(bytes.NewReader([]byte{0, 0, 0, 4, byte(data), 1}))
	equal(t, err, io.ErrUnexpectedEOF)
}
