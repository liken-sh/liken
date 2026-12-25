package peers

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxBody caps both the allocation a peer can request and the amount of
// bulk data that can pass an edit in one turn. It holds a row of 1 MiB, the
// largest message of replica, and the envelope of the agent.
const MaxBody = 1<<20 + 128<<10

// The big-endian length counts the type byte and the body.
const (
	greeting byte = 1
	data     byte = 2
	pulse    byte = 3
	header        = 5
)

var invalidFrame = errors.New("invalid peer frame")

func readFrame(r io.Reader) (byte, []byte, error) {
	var h [header]byte
	if _, err := io.ReadFull(r, h[:4]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[:4])
	if n < 1 || n > MaxBody+1 {
		return 0, nil, fmt.Errorf("%w: length %d outside 1..%d", invalidFrame, n, MaxBody+1)
	}
	if _, err := io.ReadFull(r, h[4:]); err != nil {
		return 0, nil, err
	}
	kind := h[4]
	if kind < greeting || kind > pulse || kind == pulse && n != 1 {
		return 0, nil, invalidFrame
	}
	body := make([]byte, n-1)
	_, err := io.ReadFull(r, body)
	return kind, body, err
}

func writeFrame(w io.Writer, kind byte, b []byte) error {
	if len(b) > MaxBody {
		return fmt.Errorf("%w: body has %d bytes, limit %d", invalidFrame, len(b), MaxBody)
	}
	// One TLS write keeps the header and a small payload in one record.
	raw := make([]byte, header+len(b))
	binary.BigEndian.PutUint32(raw, uint32(len(b)+1))
	raw[4] = kind
	copy(raw[header:], b)
	_, err := w.Write(raw)
	return err
}
