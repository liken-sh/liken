package main

// The body of a tap on its way from the capture server to the client.

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// errClientGone marks a write error in copyFlushing: the client stopped
// reading the response, which is a normal end of a tap.
var errClientGone = errors.New("the client stopped reading")

// copyFlushing writes a 200 with the content type, then copies from to w
// and flushes after each block, so the client receives the audio as it
// arrives and not when a buffer fills. It calls onFirst once, after the
// first block is written.
//
// The headers are sent and flushed before any audio. A tap with a begin
// sends no audio until then, and the client would have no status or
// headers to show.
// X-Content-Type-Options: nosniff stops a browser from guessing another
// type for the audio bytes.
//
// A write error is wrapped in errClientGone. A read error is returned
// unchanged.
func copyFlushing(w http.ResponseWriter, contentType string, from io.Reader,
	onFirst func()) (int64, error) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if err := flush(w); err != nil {
		fmt.Fprintf(os.Stderr, "flushing the tap's headers: %v\n", err)
	}
	block := make([]byte, 32*1024)
	var sent int64
	for {
		read, err := from.Read(block)
		if read > 0 {
			written, writeErr := w.Write(block[:read])
			if sent == 0 && written > 0 && onFirst != nil {
				onFirst()
				onFirst = nil
			}
			sent += int64(written)
			_ = flush(w)
			if writeErr != nil {
				return sent, fmt.Errorf("%w: %w", errClientGone, writeErr)
			}
		}
		if err != nil {
			if err == io.EOF {
				return sent, nil
			}
			return sent, err
		}
	}
}

// flush uses http.ResponseController and not a type assertion to
// http.Flusher, because the assertion fails on a ResponseWriter that
// wraps another one, and the headers and the first block would then stay
// in a buffer. The controller unwraps the writers and returns an error
// when none of them can flush.
func flush(w http.ResponseWriter) error {
	return http.NewResponseController(w).Flush()
}
