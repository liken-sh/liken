package store

import (
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// A frame with one other word is a damaged one, wherever the word is.
func TestOneChangedWordIsDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	r := rand.New(rand.NewPCG(1, 2))
	before := logSum{r.Uint32(), r.Uint32()}
	frame := make([]byte, testFrame)
	for i := range frame {
		frame[i] = byte(r.Uint32())
	}
	sum := before
	sum.frame(frame)
	sum.put(frame[16:])
	for at := 0; at < testFrame; at += 4 {
		if at >= 8 && at < frameHeader {
			continue // the salts and the sum itself
		}
		word := binary.LittleEndian.Uint32(frame[at:])
		for _, changed := range []uint32{word ^ 1, word ^ 1<<31, r.Uint32()} {
			binary.LittleEndian.PutUint32(frame[at:], changed)
			if isLeftover(before, frame) {
				t.Errorf("the word at %d makes the frame one of another commit", at)
			}
		}
		binary.LittleEndian.PutUint32(frame[at:], word)
	}
	for range 1000 {
		if other := (logSum{r.Uint32(), r.Uint32()}); !isLeftover(other, frame) {
			t.Errorf("a whole frame that follows %v looks like a damaged one that follows %v", before, other)
		}
	}
}
