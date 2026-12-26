package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const rack = "rack"

func (w *world) declareRack(out *connectionEnd) {
	w.api.put(synthesizersPath, rack, synthesizerObject{
		Metadata: metadata{Name: rack}, Spec: synthesizerSpec{MidiIn: connectionEnd{synthSelector}, MidiOut: out},
	})
}

func (w *world) rack(t *testing.T) synthesizerStatus {
	t.Helper()
	return stored[synthesizerObject](t, w.api, synthesizersPath, rack).Status
}

func (w *world) reachable(t *testing.T, status conditions.Status, reason string) synthesizerStatus {
	t.Helper()
	s := w.rack(t)
	got, ok := conditions.Find(s.Conditions, conditionReachable)
	if !ok || got.Status != status || got.Reason != reason {
		t.Fatalf("Reachable is %+v, want %s with %s", s, status, reason)
	}
	return s
}

// jv2080 replies from the temporary areas of a JV-2080. Tests edit the
// blocks as the front panel would. Every response has its own checksum.
type jv2080 struct {
	w            *world
	blocks       map[string][]byte
	sent         [][]byte
	times        []time.Time
	ignoreWrites bool
	silent       atomic.Bool
}

func rackWorld(t *testing.T, mode byte) *jv2080 {
	t.Helper()
	raw, err := os.ReadFile("roland/testdata/jv-2080.txt")
	must(t, err)
	j := &jv2080{w: newWorld(t), blocks: map[string][]byte{}}
	for line := range strings.Lines(string(raw)) {
		key, data, _ := strings.Cut(strings.TrimSpace(line), " ")
		j.blocks[key], err = hex.DecodeString(data)
		must(t, err)
	}
	j.blocks["system"][9] = mode
	j.w.router.instrument = j
	j.w.declareRack(&connectionEnd{synthSelector})
	return j
}

func (j *jv2080) start(t *testing.T) func() {
	j.w.startMatcher(t)
	stop := j.w.startNode(t, stage, j.w.router)
	settle()
	return stop
}

var rackAddress = sequencer.Address{Client: clientOf(2)}

func (j *jv2080) reply(data []byte) {
	j.w.router.messages <- sequencer.Message{From: rackAddress, Data: data}
}

func packet(data []byte) []byte {
	body := slices.Clone(data)
	var sum byte
	for _, v := range body[5:] {
		sum += v
	}
	return append(body, -sum&127, 0xf7)
}

func (j *jv2080) edit(block string, offset int, data ...byte) {
	b := j.blocks[block]
	copy(b[9+offset:], data)
	header := slices.Clone(b[:9])
	header[8] = byte(offset)
	j.reply(packet(append(header, data...)))
	synctest.Wait()
}

func (j *jv2080) answer(msg []byte) {
	j.sent = append(j.sent, slices.Clone(msg))
	j.times = append(j.times, time.Now())
	if j.silent.Load() {
		return
	}
	if msg[1] == 0x7e {
		j.reply(slices.Clone(j.blocks["identity"]))
		return
	}
	part := int(msg[7]) - 15
	key := []string{"system", "performance", fmt.Sprintf("name%d", msg[6]+1), "patch"}[msg[5]]
	if part > 0 {
		key = fmt.Sprintf("part%d", part)
	}
	if msg[4] == 0x12 {
		if !j.ignoreWrites {
			copy(j.blocks[key][9+msg[8]:], msg[9:len(msg)-2])
		}
		return
	}
	if msg[11] == 15 {
		for i := 1; i <= 16; i++ {
			j.block(fmt.Sprintf("part%d", i), 26)
		}
		return
	}
	j.block(key, int(msg[12]))
}

func (j *jv2080) block(key string, size int) {
	if body := j.blocks[key]; body != nil {
		j.reply(packet(body[:9+size]))
	}
}
