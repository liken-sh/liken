package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/recording-operator/chordear"
)

// plainEar hears a chord in the height of a constant sound, and knows it at once. So the
// tests here are about times and connections, and chordear has its own about chords.
type plainEar struct {
	rate   int
	heard  int
	chords []chordear.Heard
	// sounds is false for a silence between them.
	sounds []bool
	// expects is the chord that it predicts a second after what it heard.
	expects *chordear.Chord
	// later says whether people hear the sound after a delay.
	later bool
	ended bool
}

func (e *plainEar) End() { e.ended = true }

// chordOf is the sound of a major chord, and noChord is none.
const noChord = -1

func chordOf(root int) float64 {
	if root == noChord {
		return 0
	}
	return float64(root+1) / 100
}

func (e *plainEar) Hear(samples []float32) bool {
	for _, sample := range samples {
		root := int(math.Round(float64(sample)*100)) - 1
		if last := len(e.chords) - 1; last < 0 || e.sounds[last] != (root >= 0) || root >= 0 && e.chords[last].Chord.Root != root {
			if last >= 0 {
				e.chords[last].To = e.Heard()
			}
			e.chords = append(e.chords, chordear.Heard{Chord: chordear.Chord{Root: max(root, 0), Third: chordear.Major}, From: e.Heard(), Sure: true})
			e.sounds = append(e.sounds, root >= 0)
		}
		e.heard++
	}
	return true
}

func (e *plainEar) Heard() time.Duration {
	return time.Duration(float64(e.heard) / float64(e.rate) * float64(time.Second))
}

func (e *plainEar) Silent() time.Duration { return 0 }

func (e *plainEar) Later(on bool) { e.later = on }

func (e *plainEar) Restart() { e.heard, e.chords, e.sounds = 0, nil, nil }

func (e *plainEar) At(place time.Duration, s *chordear.State) {
	*s = chordear.State{}
	for index, each := range e.chords {
		switch {
		case each.From > place && e.sounds[index]:
			if !s.HasNext {
				s.HasNext, s.Next = true, each
			}
		case each.From > place || !e.sounds[index]:
		case each.To == 0 || each.To > place:
			s.Sounds, s.Now = true, each
		default:
			s.Past = append(s.Past, each)
		}
	}
	if s.Past = s.Past[max(0, len(s.Past)-chordear.MostHeard):]; !s.HasNext && e.expects != nil {
		s.HasNext, s.Next = true, chordear.Heard{Chord: *e.expects, From: e.Heard() + time.Second}
	}
}

const (
	splitterAddress = "192.0.2.10:8080"
	phoneLeft       = 11
	phoneRight      = 12
	guitarChannel   = 9
)

// chordRoom has a phone, a splitter, and the finder.
type chordRoom struct {
	t        *testing.T
	audio    *fakeAudio
	splitter *fakeSplitter
	program  *chordsProgram
	expects  *chordear.Chord

	mu           sync.Mutex
	song, guitar []songPart
	ears         int
	logs         []string
}

// songPart is a chord from a time on, as the phone sends it.
type songPart struct {
	from time.Time
	root int
}

func newChordRoom(t *testing.T) *chordRoom {
	t.Helper()
	r := &chordRoom{t: t, audio: newFakeAudio(t), splitter: newFakeSplitter(t)}
	of := func(played *[]songPart) *tone {
		return &tone{at: func(float64) float64 {
			r.mu.Lock()
			defer r.mu.Unlock()
			root := noChord
			for _, part := range *played {
				if !part.from.After(time.Now()) {
					root = part.root
				}
			}
			return chordOf(root)
		}}
	}
	r.audio.played[phoneLeft], r.audio.played[phoneRight], r.audio.played[guitarChannel] = of(&r.song), of(&r.song), of(&r.guitar)
	r.program = newChordsProgram(t.Context(), tunerWish{source: sourceName, inputs: []chordsInput{{"phone", []int{phoneLeft, phoneRight}, true}, {"guitar", []int{guitarChannel}, false}}},
		r.audio.access(), apiservertest.Start(t, r.splitter), func(line string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.logs = append(r.logs, line)
		})
	r.logs = nil // The first line names the model.
	for _, input := range r.program.inputs {
		input.sound.newEar = func(rate int) (songEar, error) {
			r.ears++
			return &plainEar{rate: rate, expects: r.expects}, nil
		}
	}
	return r
}

// plays lets the phone play from now on, with two seconds for each chord. The last one goes
// on, so a song ends with noChord.
func (r *chordRoom) plays(roots ...int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.song = partsOf(roots)
}

// strums is the same for a guitar, which people hear at once.
func (r *chordRoom) strums(roots ...int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.guitar = partsOf(roots)
}

func partsOf(roots []int) (parts []songPart) {
	for index, root := range roots {
		parts = append(parts, songPart{time.Now().Add(time.Duration(index) * 2 * second), root})
	}
	return parts
}

// chordReader is control, as far as the finder knows it.
type chordReader struct {
	t     *testing.T
	leave func()

	mu    sync.Mutex
	lines []chordsLine
}

func (r *chordRoom) read(splitter string) *chordReader {
	r.t.Helper()
	listener := newPipeListener()
	server := &http.Server{Handler: r.program}
	go func() { _ = server.Serve(listener) }()
	client := &http.Client{Transport: &http.Transport{DialContext: listener.dial, DisableKeepAlives: true}}
	ctx, cancel := context.WithCancel(r.t.Context())
	reader := &chordReader{t: r.t, leave: func() { cancel(); _ = server.Close(); wait(time.Millisecond) }}
	r.t.Cleanup(reader.leave)
	address := "http://chords/state"
	if splitter != "" {
		address += "?splitter=" + url.QueryEscape(splitter)
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	response, err := client.Do(request)
	if err != nil {
		r.t.Fatalf("asking the finder: %v", err)
	}
	go func() {
		defer func() { _ = response.Body.Close() }()
		for scanner := bufio.NewScanner(response.Body); scanner.Scan(); {
			var line chordsLine
			if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
				r.t.Errorf("decoding %s: %v", scanner.Text(), err)
			}
			reader.mu.Lock()
			reader.lines = append(reader.lines, line)
			reader.mu.Unlock()
		}
	}()
	wait(0)
	return reader
}

// last is what the finder said last about the phone, and of about another input.
func (r *chordReader) last() chordsOfInput { return r.of("phone") }

func (r *chordReader) of(name string) chordsOfInput {
	line := r.line()
	at := slices.IndexFunc(line.Inputs, func(i chordsOfInput) bool { return i.Name == name })
	if at < 0 {
		r.t.Fatalf("the line %+v has no %s", line, name)
	}
	return line.Inputs[at]
}

func (r *chordReader) line() chordsLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == 0 {
		r.t.Fatal("the finder sent no line")
	}
	return r.lines[len(r.lines)-1]
}

func (r *chordReader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.lines)
}

// says writes a line as people read it: the past, the chord that sounds in brackets with how
// long it has, and the next one with the time until then, in tenths of a second.
func (l chordsOfInput) says() string {
	var words []string
	now := time.Now().UnixNano()
	seconds := func(from, to int64) float64 { return float64(to-from) / 1e9 }
	for _, each := range l.Heard {
		words = append(words, each.Name)
	}
	if l.Now != nil {
		words = append(words, fmt.Sprintf("[%s %.1f]", l.Now.Name, seconds(l.Now.From, now)))
	}
	if l.Next != nil {
		words = append(words, fmt.Sprintf("%s in %.1f", l.Next.Name, seconds(now, l.Next.At)))
	}
	return strings.Join(words, " ")
}

func (r *chordReader) expect(want string) {
	r.t.Helper()
	synctest.Wait()
	if got := r.last().says(); got != want {
		r.t.Errorf("the finder says %q, want %q", got, want)
	}
}

const (
	inC = 0
	inD = 2
	inF = 5
	inG = 7
	inA = 9
)

// step is a time and what a player hears then.
type chordStep struct {
	wait time.Duration
	act  func(*chordRoom)
	want string
}

// The finder takes 80 ms off for audio-api, which the fake doesn't need, and hears blocks of
// 50 ms. So a chord is up to 130 ms early here.
func TestTheChordsThatAPlayerHears(t *testing.T) {
	t.Parallel()
	const tenth = second / 10
	says := func(line int) func(*chordRoom) { return func(r *chordRoom) { r.splitter.says(line) } }
	plays := func(roots ...int) func(*chordRoom) { return func(r *chordRoom) { r.plays(roots...) } }
	later := func(delay float64) func(*chordRoom) {
		return func(r *chordRoom) {
			r.splitter.change(func() {
				r.splitter.current = strings.Replace(r.splitter.lines[backingLinePlaying], `"delay":6.5`, fmt.Sprintf(`"delay":%g`, delay), 1)
			})
		}
	}
	both := func(acts ...func(*chordRoom)) func(*chordRoom) {
		return func(r *chordRoom) {
			for _, act := range acts {
				act(r)
			}
		}
	}
	cases := []struct {
		name  string
		steps []chordStep
	}{
		{"the phone itself", []chordStep{
			{second, both(says(backingLineDirect), plays(inC, inF, inG)), "[C 1.0]"},
			{2 * second, nil, "C [F 1.1]"},
			{2 * second, nil, "C F [G 1.1]"},
			{5 * second, nil, "C F [G 6.1]"},
		}},
		{"the split song, whose next chord is known", []chordStep{
			{second, both(says(backingLineStarting), plays(inC, inF, inG, noChord)), "C in 5.4"},
			{65 * tenth, says(backingLinePlaying), "[C 1.1] F in 0.9"},
			{2 * second, nil, "C [F 1.1] G in 0.9"},
			{2 * second, nil, "C F [G 1.1]"},
			{2 * second, says(backingLineSilent), ""},
		}},
		{"a song that nobody knows the delay of", []chordStep{
			{second, plays(inC, inF, inG), ""},
			{4 * second, nil, ""},
		}},
		{"a step of the splitter that is too slow", []chordStep{
			{95 * tenth, both(says(backingLinePlaying), plays(inC, inF, inG, inA, inC, inF)), "C [F 1.1] G in 0.9"},
			{2 * second, says(backingLineLate), ""},
			{tenth, later(8.5), "C [F 0.1] G in 0.8"},
			{2 * second, nil, "C F [G 1.2] A in 0.8"},
		}},
		{"from the split song to the phone", []chordStep{
			{75 * tenth, both(says(backingLinePlaying), plays(inC, inF, inG, inA, inC, inF)), "[C 1.1] F in 0.9"},
			{2 * tenth, says(backingLineDirect), "C [A 0.2]"},
			{13 * tenth, nil, "C A [C 1.1]"},
		}},
		{"from the phone to the split song", []chordStep{
			{5 * second, both(says(backingLineDirect), plays(inC, inF, inG, inA, inC, inF)), "C F [G 1.1]"},
			{tenth, says(backingLineStarting), "G in 6.4"},
			{66 * tenth, says(backingLinePlaying), "C F [G 0.2] A in 0.7"},
		}},
		{"a splitter that loads its model while people hear the phone", []chordStep{
			{second, both(says(backingLineDirect), plays(inC, inF, inG)), "[C 1.0]"},
			{2 * second, says(backingLineLoading), "C [F 1.1]"},
			{2 * second, says(backingLineFailed), "C F [G 1.1]"},
		}},
		{"a splitter that fails while it plays", []chordStep{
			{75 * tenth, both(says(backingLinePlaying), plays(inC, inF, inG)), "[C 1.1] F in 0.9"},
			{tenth, says(backingLineFailed), ""},
		}},
		{"a splitter that restarts in the middle of a song", []chordStep{
			{125 * tenth, both(says(backingLinePlaying), plays(inC, inF, inG, inA, inC, inF, inG, inA, inC)), "C F G [A 0.1] C in 1.9"},
			{tenth, says(backingLineLoading), ""},
			{2*second + 9*tenth, nil, ""},
			// It heard nothing before it started, and nobody hears the song for 6.5 seconds.
			{second / 2, says(backingLineStarting), "A in 5.0"},
			{4 * second, nil, "A in 1.0"},
			// The splitter knows better than the delay that nobody hears it yet.
			{3 * second / 2, nil, "C F G A A in -0.5"},
			// It takes longer than the splitter said, so nobody knows when A comes.
			{3 * tenth, nil, "C F G A"},
			{12 * tenth, says(backingLinePlaying), "C F G A A [C 0.6]"},
		}},
		{"a phone that is paused for a moment", []chordStep{
			{second, both(says(backingLineDirect), plays(inC, noChord)), "[C 1.0]"},
			{3 * second, nil, "C"},
			{second, plays(inF), "C [F 1.1]"},
		}},
		{"another song after a silence", []chordStep{
			{second, both(says(backingLineDirect), plays(inC, noChord)), "[C 1.0]"},
			{10 * second, nil, ""},
			{second, plays(inF), "[F 1.1]"},
			{2 * second, plays(noChord), "F"},
			{10 * second, nil, ""},
			{second, plays(inG), "[G 1.1]"},
		}},
		{"another song while the last one still plays", []chordStep{
			{62 * tenth, both(says(backingLinePlaying), plays(inC, noChord)), "C in 0.2"},
			{13 * tenth, plays(inF, inG), "[C 1.1]"},
			{2 * second, nil, "C F in 3.1"},
			{37 * tenth, nil, "[F 0.6] G in 1.4"},
			{2 * second, nil, "F [G 0.6]"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newChordRoom(t)
				reader := r.read(splitterAddress)
				wait(second)
				for index, step := range c.steps {
					orNothing(step.act)(r)
					wait(step.wait)
					synctest.Wait()
					if got := reader.last().says(); got != step.want {
						t.Errorf("step %d: the finder says %q, want %q", index+1, got, step.want)
					}
				}
				if r.ears > songsHeard {
					t.Errorf("%d ears for the songs of one phone, want at most %d", r.ears, songsHeard)
				}
			})
		})
	}
}

// A prediction is all that there is without a delay, and it isn't a fact.
func TestThePredictionOfAnEar(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.expects = &chordear.Chord{Root: inD, Third: chordear.Minor}
		r.splitter.says(backingLineDirect)
		r.plays(inC)
		reader := r.read(splitterAddress)
		wait(2 * second)
		reader.expect("[C 2.0] Dm in 0.9")
		if next := reader.last().Next; next.Sure {
			t.Errorf("the next chord is %+v, want one that isn't sure", next)
		}
	})
}

// A splitter that restarts takes the song with it. The phone goes on without it.
func TestASplitterThatIsGone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		line        int
		soon, later string
	}{
		"while it plays":              {backingLinePlaying, "[C 10.6]", ""},
		"while people hear the phone": {backingLineDirect, "[C 17.0]", "[C 22.0]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newChordRoom(t)
				r.splitter.says(c.line)
				r.plays(inC)
				reader := r.read(splitterAddress)
				wait(14 * second)
				r.splitter.change(func() { r.splitter.down = true })
				wait(3 * second)
				reader.expect(c.soon)
				wait(5 * second)
				reader.expect(c.later)
			})
		})
	}
}

// Nobody hears why a finder has no chords. A NetworkPolicy that keeps it from the splitter is
// one cause, and only the log can say so.
func TestASplitterThatDoesntAnswerIsInTheLog(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.change(func() { r.splitter.down = true })
		r.read(splitterAddress)
		wait(10 * time.Minute)
		if len(r.logs) != 1 || !strings.Contains(r.logs[0], splitterAddress) {
			t.Fatalf("the log is %q, want one line that names the splitter", r.logs)
		}
		r.splitter.change(func() { r.splitter.down = false })
		wait(10 * time.Minute)
		if len(r.logs) != 2 || !strings.Contains(r.logs[1], "answers") {
			t.Fatalf("the log is %q, want one more line, that it answers", r.logs)
		}
		r.splitter.change(func() { r.splitter.down = true })
		wait(time.Minute)
		if len(r.logs) != 3 {
			t.Errorf("the log is %q, want a line for the next failure", r.logs)
		}
	})
}

// The kubelet asks this. A state that nobody can read any more is why it restarts the pod.
func TestTheHealthOfAFinder(t *testing.T) {
	t.Parallel()
	p := newChordsProgram(t.Context(), tunerWish{}, audioAccess{}, nil, func(string) {})
	ask := func() <-chan int {
		code := make(chan int, 1)
		go func() {
			answer := httptest.NewRecorder()
			p.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			code <- answer.Code
		}()
		return code
	}
	if got := <-ask(); got != http.StatusOK {
		t.Errorf("the answer is %d, want 200", got)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case got := <-ask():
		t.Errorf("the finder is stuck, and the answer is %d", got)
	case <-time.After(50 * time.Millisecond):
	}
}

// When the network loses sound, all that follows comes later than its place in the stream says.
func TestTheClockOfAStreamAfterLostSound(t *testing.T) {
	t.Parallel()
	clock := streamClock{began: at(0), remoteClock: remoteClock{window: streamWindow}}
	early := func(arrival, place time.Duration) time.Duration {
		clock.hear(place, arrival, at(0).Add(arrival))
		return arrival - soundLatency - clock.sent(place).Sub(at(0))
	}
	last := time.Duration(0)
	for arrival := time.Duration(0); arrival < 2*time.Minute; arrival += second / 20 {
		place := arrival
		if arrival > 25*second {
			place -= 2 * second
		}
		if off := early(arrival, place); off > 0 {
			last = arrival
		}
	}
	if last > 32*second {
		t.Errorf("2 seconds were lost at 25 s, and the times are wrong until %v, want at most 6 seconds", last)
	}
}

// control connects again when the splitter has another pod, and when it restarts itself.
func TestAReaderThatComesBackFindsTheSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLineDirect)
		r.plays(inC, inF, inG, inA)
		first := r.read(splitterAddress)
		wait(3 * second)
		first.leave()
		wait(4 * second)
		r.read("192.0.2.11:8080").expect("C F G [A 1.1]")
		r.read("").expect("C F G [A 1.1]")
		if r.program.splitter != "192.0.2.11:8080" {
			t.Errorf("the finder follows the splitter %q, want the last one that a reader named", r.program.splitter)
		}
		if open, asked := r.audio.streams(); open != 1 || asked != 1 {
			t.Errorf("%d streams are open after %d requests, want the first one", open, asked)
		}
	})
}

// Each connection to audio-api takes one of the few taps of the machine.
func TestAFinderWithoutAReaderRests(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLineDirect)
		r.plays(inC)
		wait(time.Minute)
		if _, asked := r.audio.streams(); asked != 0 {
			t.Errorf("%d requests before the first reader, want none", asked)
		}
		reader := r.read(splitterAddress)
		wait(5 * second)
		reader.leave()
		wait(chordsPatience + second)
		if open, _ := r.audio.streams(); open != 0 {
			t.Errorf("%d streams are open after the last reader, want none", open)
		}
		again := r.read(splitterAddress)
		wait(second)
		again.expect("[C 1.0]")
	})
}

func TestAStreamOfAudioAPIThatEnds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLineDirect)
		r.plays(inC)
		reader := r.read(splitterAddress)
		wait(5 * second)
		r.audio.change(func(f *fakeAudio) { f.cut = true })
		wait(second)
		reader.expect("")
		r.audio.change(func(f *fakeAudio) { f.cut = false })
		wait(8 * second)
		if now := reader.last().Now; now == nil || now.Name != "C" {
			t.Errorf("after the stream came back, the finder says %q, want C", reader.last().says())
		}
		if len(r.logs) != 1 {
			t.Errorf("the log is %q, want one line for the fault", r.logs)
		}
	})
}

// A chord that sounds on is no news, so the page isn't drawn again for it.
func TestAFinderSaysOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	for name, roots := range map[string][]int{"silence": {noChord}, "a long chord": {inC}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newChordRoom(t)
				r.splitter.says(backingLineDirect)
				r.plays(roots...)
				reader := r.read(splitterAddress)
				wait(5 * second)
				before := reader.count()
				wait(20 * second)
				if got := reader.count() - before; got < 20 || got > 22 {
					t.Errorf("%d lines in 20 seconds, want one each second", got)
				}
			})
		})
	}
}

// The lines are what the page's side reads, so their names and the example don't change alone.
func TestALineOfTheFinder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLinePlaying)
		r.plays(inC, inF, inG)
		reader := r.read(splitterAddress)
		wait(9*second + second/2)
		line := reader.line()
		if off := time.Now().UnixNano() - line.Time; off < 0 || off > int64(second) {
			t.Errorf("the line has the time %d, which is %v ago", line.Time, time.Duration(off))
		}
		phone := line.Inputs[0]
		start := phone.Now.From
		phone.Now.From, phone.Next.At, phone.Heard[0].From, phone.Heard[0].To = 0, phone.Next.At-start, phone.Heard[0].From-start, phone.Heard[0].To-start
		got := string(line.withoutTime())
		want := `{"inputs":[{"name":"phone","beat":0,"now":{"name":"F","from":0,"sure":true},"next":{"name":"G","at":2000000000,"sure":true},` +
			`"heard":[{"name":"C","from":-2000000000,"to":0,"sure":true}]},{"name":"guitar","beat":0}]}`
		if got != want {
			t.Errorf("the line is\n%s, want\n%s", got, want)
		}
	})
}

// The splitter delays the phone alone. A guitar beside it is heard at once, also while nobody
// knows anything about a splitter.
func TestEachInputHasItsOwnChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLinePlaying)
		r.plays(inC, inF, inG)
		r.strums(inD, inA)
		reader := r.read(splitterAddress)
		expect := func(phone, guitar string) {
			t.Helper()
			synctest.Wait()
			if got := []string{reader.of("phone").says(), reader.of("guitar").says()}; !slices.Equal(got, []string{phone, guitar}) {
				t.Errorf("the finder says %q, want %q and %q", got, phone, guitar)
			}
		}
		wait(3 * second)
		expect("C in 3.4", "D [A 1.1]")
		wait(6*second + second/2)
		expect("C [F 1.1] G in 0.9", "D [A 7.6]")
		phone, guitar := r.program.inputs[0].sound.last().ear.(*plainEar), r.program.inputs[1].sound.last().ear.(*plainEar)
		if !phone.later || guitar.later {
			t.Errorf("the ears hear what comes next: the phone's %v and the guitar's %v, want only the phone's", phone.later, guitar.later)
		}
		if open, asked := r.audio.streams(); open != 1 || asked != 1 {
			t.Errorf("%d streams are open after %d requests, want one for both", open, asked)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.strums(inD, inA)
		reader := r.read("")
		wait(3 * second)
		if got := reader.of("guitar").says(); got != "D [A 1.1]" {
			t.Errorf("without a splitter, the finder says %q, want the guitar", got)
		}
	})
}

// The finder connects to what a reader names, so it takes nothing but the port of a splitter.
func TestAReaderCantSendTheFinderAnywhere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		asks := func(method, target string) int {
			answer := httptest.NewRecorder()
			r.program.ServeHTTP(answer, httptest.NewRequest(method, target, nil))
			return answer.Code
		}
		for _, bad := range []string{"splitter.music.svc:8080", "192.0.2.10", "192.0.2.10:443", "127.0.0.1:8080", "169.254.169.254:8080", "0.0.0.0:8080", "192.0.2.10:8080/other", "x@192.0.2.10:8080"} {
			if got := asks(http.MethodGet, "/state?splitter="+url.QueryEscape(bad)); got != http.StatusBadRequest {
				t.Errorf("the answer to the splitter %q is %d, want 400", bad, got)
			}
		}
		if got := asks(http.MethodPost, "/state"); got != http.StatusMethodNotAllowed {
			t.Errorf("the answer to a POST is %d, want 405", got)
		}
		if got := asks(http.MethodGet, "/other"); got != http.StatusNotFound {
			t.Errorf("the answer to another path is %d, want 404", got)
		}
		if _, asked := r.audio.streams(); asked != 0 || len(r.splitter.orders()) != 0 {
			t.Error("a refused request started something")
		}
		if !slices.Contains([]string{"[2001:db8::7]:8080"}, must(splitterIn(url.Values{"splitter": {"[2001:db8::7]:8080"}}))) {
			t.Error("an IPv6 address isn't accepted")
		}
	})
}

func must(text string, err error) string {
	if err != nil {
		return err.Error()
	}
	return text
}

// The other tests have a plain ear. This one has the real one, with chords that leave no doubt.
func TestTheFinderWithItsOwnEar(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.program.inputs[0].sound.newEar = newSongEar
		began := time.Now()
		chords := [][]float64{{130.8, 164.8, 196}, {174.6, 220, 261.6}, {98, 123.5, 146.8}}
		r.audio.played[phoneLeft] = &tone{at: func(seconds float64) float64 {
			sum := 0.0
			for _, note := range chords[int(time.Since(began)/(4*second))%len(chords)] {
				sum += sine(note, -26).at(seconds) + sine(2*note, -32).at(seconds)
			}
			return sum
		}}
		r.audio.played[phoneRight] = r.audio.played[phoneLeft]
		r.splitter.says(backingLinePlaying)
		reader := r.read(splitterAddress)
		// The player hears what the phone sent 6.5 seconds ago, in the middle of F.
		wait(12*second + second/2)
		line := reader.last()
		if line.Now == nil || line.Now.Name != "F" || line.Next == nil || line.Next.Name != "G" {
			t.Fatalf("the finder says %q, want F and then G", line.says())
		}
		if until := time.Duration(line.Next.At - time.Now().UnixNano()); until < 3*second/2 || until > 5*second/2 {
			t.Errorf("G comes in %v, want about 2 seconds", until)
		}
	})
}

// BenchmarkChordsProgram takes the sound of some inputs as the program does, with the real
// arithmetic, its own net for the first one, a splitter, and a line for each block. b.N is
// seconds of sound.
func BenchmarkChordsProgram(b *testing.B) {
	for _, inputs := range []int{1, 4, 5} {
		b.Run(fmt.Sprintf("%d inputs", inputs), func(b *testing.B) { benchmarkInputs(b, inputs) })
	}
}

func benchmarkInputs(b *testing.B, inputs int) {
	const rate, blocks = 48000, 20
	wish := tunerWish{}
	for index := range inputs {
		wish.inputs = append(wish.inputs, chordsInput{fmt.Sprintf("input-%d", index), []int{1, 2}, index == 0})
	}
	p := newChordsProgram(b.Context(), wish, audioAccess{}, nil, func(string) {})
	now := time.Unix(1_000_000, 0)
	p.later.take(splitDelay, now)
	p.atOnce.take(0, now)
	p.delays(true)
	for _, input := range p.inputs {
		input.sound.open(waveFormat{rate, 2}, input.numbers, now)
	}
	sound := make([][]byte, 0, 8*blocks)
	for block := range cap(sound) {
		var tones []*tone
		for _, note := range [][]float64{{110, 220, 277.2, 329.6}, {146.8, 220, 293.7, 370}, {164.8, 207.7, 246.9, 329.6}, {110, 220, 261.6, 329.6}}[block/(2*blocks)] {
			tones = append(tones, sine(note, -26), sine(2*note, -32))
		}
		mono := renderAt(rate, rate/blocks, float64(block)/blocks, tones...)
		stereo := make([]byte, 0, 4*len(mono))
		for _, sample := range mono {
			stereo = binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(stereo, uint16(sample)), uint16(sample))
		}
		sound = append(sound, stereo)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for index := range b.N * blocks {
		now = now.Add(second / blocks)
		for _, input := range p.inputs {
			if err := input.sound.hear(sound[index%len(sound)], now); err != nil {
				b.Fatal(err)
			}
		}
		p.said = p.state(now).withoutTime()
	}
	b.StopTimer()
	b.Logf("%d seconds: %s", b.N, p.said)
}
