package main

// follow-clock for the tests of the operator and of the screen, so that they run
// together with a conductor. The program is in Rust (control/src/follow_clock), and this
// is the one in Go that it replaced. Both have to give the same answers, which
// TestTheFakeFollowClockAnswersAsTheProgram checks.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The reasons of status.clock that the program gives, beside the conductor's own in
// recorder/CONDUCTOR.md.
const (
	reasonStartExpired       = "StartExpired"
	reasonStartTooEarly      = "StartTooEarly"
	reasonStartRefused       = "StartRefused"
	reasonConductorRestarted = "ConductorRestarted"
)

const (
	// startWindow is how far a startAt can be from the present, in both
	// directions. A start needs a second or two to get here. The rest is for
	// clocks that differ, because a phone or a laptop can write the time.
	startWindow = 10 * time.Second

	// The conductor repeats its state every 10 seconds, so a connection without a
	// line for conductorSilence is one to a program that hangs.
	conductorSilence = 25 * time.Second

	// conductorRetry is the time between two attempts to connect. Nothing tells a
	// client when a program listens on a Unix socket.
	conductorRetry = time.Second

	// conductorWrite is how long a command can take. The socket's buffer has room
	// for hundreds of them.
	conductorWrite = time.Second

	// maxConductorLine has room for the 1,000 changes of the conductor.
	maxConductorLine = 1 << 20
)

// mostChangesTold is how many changes follow-clock tells the operator, which reads
// each one as it comes. A line there has at most maxLine bytes, and the 1,000 of the
// conductor don't fit.
const mostChangesTold = 200

// conductorCommand is a line for the conductor.
type conductorCommand struct {
	Do  string `json:"do"`
	Run string `json:"run,omitempty"`
	*recording.Tempo
	Now bool `json:"now,omitempty"`

	// These are for a loop. loopCommand makes them.
	Bars   []loopChords `json:"bars,omitempty"`
	Begins *loopRun     `json:"begins,omitempty"`
	Learn  *loopLearn   `json:"learn,omitempty"`
}

type clockFollower struct {
	dial func(context.Context) (net.Conn, error)
	log  func(string)

	mu      sync.Mutex
	changed chan struct{}

	// isRead is true once the API server answered, and wanted is nil when the
	// Recorder or its spec.clock doesn't exist.
	isRead bool
	wanted *recording.Clock
	// lastStart is what the operator wrote about the last start, also of an earlier
	// pod. An older operator writes none.
	lastStart recording.LastStart

	// conn is nil while there is no connection, and said is nil until the
	// conductor's first line on it.
	conn net.Conn
	said *conductorState
	// last is the newest line of all connections.
	last conductorState

	// taken is the last startAt that this program acted on or refused, and asked
	// the tempo that it sent last.
	taken string
	asked recording.Tempo
	// loop is the loop command that this connection had last, and empty while nobody
	// knows which loop the conductor has. unreadable is why the last one had no chords.
	loop, unreadable string
	// isWaiting is true while the start of taken waits for the end of the bar in
	// which the clock stops, and isHeard once the conductor named it.
	isWaiting, isHeard bool
	// refusal says why the clock doesn't run with taken. The conductor doesn't
	// know that.
	refusal *waiting
}

func newClockFollower(dial func(context.Context) (net.Conn, error), log func(string)) *clockFollower {
	return &clockFollower{dial: dial, log: log, changed: make(chan struct{})}
}

// run follows both sides, and serves GET /state, until the context ends. It sends
// no stop then, because the conductor goes on without this program, and sends Stop
// itself when the pod ends.
func (f *clockFollower) run(ctx context.Context, client dynamic.Interface, namespace, name string, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := informer.WatchOne(ctx, client, informer.One{
		Resource: recordersResource, Namespace: namespace, Name: name, What: fmt.Sprintf("the Recorder %s/%s", namespace, name),
	}, f.hearRecorder, nil)
	connected := make(chan struct{})
	go func() {
		defer close(connected)
		f.follow(ctx)
	}()

	server := &http.Server{Handler: f, ReadHeaderTimeout: stuckReader}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	err := server.Serve(listener)
	cancel()
	<-connected
	<-watch.Done()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("serving the state of the clock: %w", err)
}

func (f *clockFollower) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if asksForState(w, r) {
		sendLines(w, r, f.line)
	}
}

// hearRecorder takes a version of the Recorder, or nil when there is none.
func (f *clockFollower) hearRecorder(r *recording.Recorder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.isRead, f.wanted, f.lastStart = true, nil, recording.LastStart{}
	if r != nil {
		f.wanted = r.Spec.SendsClock()
		if r.Status.LastStart != nil {
			f.lastStart = *r.Status.LastStart
		}
	}
	f.step()
}

// follow keeps a connection to the conductor.
func (f *clockFollower) follow(ctx context.Context) {
	last := ""
	for ctx.Err() == nil {
		err := f.connect(ctx)
		if text := fmt.Sprint(err); ctx.Err() == nil && text != last {
			f.log("No connection to the conductor: " + text)
			last = text
		}
		select {
		case <-ctx.Done():
		case <-time.After(conductorRetry):
		}
	}
}

// connect reads one connection until it ends, and returns why it ended.
func (f *clockFollower) connect(ctx context.Context) error {
	conn, err := f.dial(ctx)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer func() {
		_ = conn.Close()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.conn, f.said = nil, nil
		f.tell()
	}()
	f.mu.Lock()
	f.conn = conn
	f.mu.Unlock()

	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, maxConductorLine)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(conductorSilence))
		if !lines.Scan() {
			break
		}
		if err := f.hearConductor(lines.Bytes()); err != nil {
			return err
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return errors.New("the conductor closed the connection")
}

// hearConductor takes a line of the conductor.
func (f *clockFollower) hearConductor(line []byte) error {
	var answer struct {
		Refused string `json:"refused"`
		Do      string `json:"do"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return fmt.Errorf("decoding a line of the conductor: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if answer.Refused != "" {
		f.log("The conductor refused a command: " + answer.Refused)
		// The clock runs without a refused loop. An older conductor doesn't say what it
		// refused.
		if !f.isHeard && (answer.Do == "start" || answer.Do == "") {
			f.refuse(reasonStartRefused, "The conductor refused the start: "+answer.Refused)
		}
		f.tell()
		return nil
	}
	said, err := readConductorState(line)
	if err != nil {
		return err
	}
	if f.said == nil {
		f.greet(said)
	}
	f.said, f.last = &said, said
	if said.Run != "" && said.Run == f.taken {
		f.isHeard = true
	}
	f.step()
	return nil
}

const conductorRestarted = "The conductor started again while the clock ran, and the clock doesn't go on by itself. Start it again with a new startAt"

// greet compares the first line of a connection with what this program knows. A
// conductor that started again has forgotten the last start, and names none.
func (f *clockFollower) greet(said conductorState) {
	f.asked = said.Tempo
	f.loop = noLoopLine
	if said.Loop {
		f.loop = "" // The conductor compares the next one with its own.
	}
	switch {
	case f.isWaiting && said.Run == "":
		// The clock that it waited for is gone, and nobody knows for how long. The next
		// step looks at the time once more.
		f.taken, f.isWaiting = "", false
	case f.taken == "" || f.refusal != nil || f.isWaiting:
	case !f.isHeard && said.Run != f.taken:
		// It never got the start. The next step looks at the time once more.
		f.taken = ""
	case said.Run != "":
	case f.last.isBusy():
		f.refuse(reasonConductorRestarted, conductorRestarted)
	case f.last.Reason != "":
		f.refusal = &waiting{f.last.Reason, f.last.Message}
	}
}

// step compares what the Recorder says with what the conductor does, and sends
// what is missing. The caller holds the lock, here and below.
func (f *clockFollower) step() {
	defer f.tell()
	if !f.isRead || f.said == nil {
		return
	}
	// It comes before a start, so the first bar has its chords.
	f.passLoop()
	if f.wanted == nil || f.wanted.StartAt == "" {
		f.isWaiting = false
		now := f.wanted != nil && f.wanted.StopImmediately
		if f.said.isBusy() && (now || f.said.State != conductorStopping) {
			f.send(conductorCommand{Do: "stop", Now: now})
		}
		return
	}
	tempo := f.wanted.Or(recording.UsualTempo)
	switch startAt := f.wanted.StartAt; {
	case startAt == f.said.Run && f.taken == "":
		// This program started again, and the conductor went on.
		f.taken, f.isHeard, f.asked = startAt, true, f.said.Tempo
	case startAt == f.lastStart.StartAt && f.taken == "":
		// The program in an earlier pod took it.
		f.taken, f.isHeard = startAt, true
		switch {
		case f.lastStart.Reason != "":
			f.refuse(f.lastStart.Reason, f.lastStart.Message)
		case f.lastStart.Running:
			f.refuse(reasonConductorRestarted, conductorRestarted)
		}
	case startAt != f.taken:
		f.taken, f.isHeard, f.isWaiting, f.refusal = startAt, false, false, nil
		if f.said.isBusy() && f.said.State != conductorStopping {
			f.log("The clock runs already, so the startAt " + startAt + " changes nothing")
			f.isHeard = true
			break
		}
		if why := judgeStart(startAt, time.Now()); why != nil {
			f.refuse(why.reason, why.message)
			return
		}
		f.isWaiting = true
	}
	if f.isWaiting {
		if !f.said.isBusy() {
			f.isWaiting, f.asked = false, tempo
			f.send(conductorCommand{Do: "start", Run: f.taken, Tempo: &tempo})
		}
		return
	}
	if f.said.isBusy() && f.said.State != conductorStopping && tempo != f.asked {
		f.asked = tempo
		f.send(conductorCommand{Do: "change", Tempo: &tempo})
	}
}

// noLoopLine is the command for no loop.
const noLoopLine = `{"do":"loop"}`

// passLoop sends the loop when the conductor has another one. A loop that nobody can
// read is none, because wrong chords are worse.
func (f *clockFollower) passLoop() {
	command, err := loopCommand(f.wanted)
	why := ""
	if err != nil {
		why = "The clock runs without a chord loop: " + err.Error()
		if why != f.unreadable {
			f.log(why)
		}
	}
	f.unreadable = why
	line, _ := json.Marshal(command)
	if string(line) != f.loop {
		f.loop = string(line)
		f.send(command)
	}
}

// judgeStart returns why a new startAt can't start the clock now, or nil.
func judgeStart(startAt string, now time.Time) *waiting {
	at, err := time.Parse(time.RFC3339, startAt)
	if err != nil {
		return &waiting{reasonStartRefused, fmt.Sprintf("spec.clock.startAt is %q, which isn't an RFC 3339 time such as 2026-12-29T20:14:07Z", startAt)}
	}
	age := now.Sub(at)
	switch {
	case age > startWindow:
		return &waiting{reasonStartExpired, fmt.Sprintf("The start of %s arrived more than %.0f seconds late, so the clock didn't start. Start it again with a new startAt", startAt, startWindow.Seconds())}
	case age < -startWindow:
		return &waiting{reasonStartTooEarly, fmt.Sprintf("The start of %s was more than %.0f seconds in the future when it arrived, so the clock didn't start. Compare the clocks of the machines, and start it again with the present time", startAt, startWindow.Seconds())}
	}
	return nil
}

func (f *clockFollower) refuse(reason, message string) {
	f.log(message)
	f.refusal = &waiting{reason, message}
}

// send writes a command. When that fails, it ends the connection, and connect
// returns.
func (f *clockFollower) send(command conductorCommand) {
	line, _ := json.Marshal(command)
	f.log("To the conductor: " + string(line))
	_ = f.conn.SetWriteDeadline(time.Now().Add(conductorWrite))
	if _, err := f.conn.Write(append(line, '\n')); err != nil {
		f.log("Sending to the conductor failed: " + err.Error())
		_ = f.conn.Close()
	}
}

// tell wakes every reader of the state.
func (f *clockFollower) tell() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// line returns the state for the operator. A refused start hides what the
// conductor says about an earlier one, but not a clock that runs.
func (f *clockFollower) line() ([]byte, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := conductorState{State: conductorConnecting}
	switch {
	case !f.isRead:
		state.Message = "It hasn't read the Recorder yet"
	case f.said == nil:
		state.Message = "The program that sends the clock hasn't answered yet"
	case f.refusal != nil && !f.said.isBusy():
		state = conductorState{State: conductorStopped, Run: f.taken, Reason: f.refusal.reason, Message: f.refusal.message}
	default:
		state = *f.said
		state.Changes = state.Changes[max(0, len(state.Changes)-mostChangesTold):]
	}
	line, _ := json.Marshal(state)
	return append(line, '\n'), f.changed
}

type loopRun struct {
	Run string `json:"run"`
	Bar int    `json:"bar"`
}

type loopLearn struct {
	loopRun
	Length int          `json:"length"`
	Heard  []loopChords `json:"heard,omitempty"`
}

// loopChords are the chords of one bar. Each has its root, its bass, its third, its
// fifth, and its seventh, as the message to the Sequencers does. Words would make the
// longest loop longer than a line can be.
type loopChords [][5]int

// loopCommand returns what the conductor has to know about a loop. Without bars and
// without learn, there is none. The API server
// refuses a name that this can't read, so an error is about an object from an older
// or a newer schema.
func loopCommand(clock *recording.Clock) (conductorCommand, error) {
	none := conductorCommand{Do: "loop"}
	if clock == nil || clock.Loop == nil {
		return none, nil
	}
	loop := clock.Loop
	bars, err := chordsOf("bars", loop.Bars)
	if err != nil {
		return none, err
	}
	if loop.Off {
		// Somebody can teach a new loop while the old one is off.
		bars = nil
	}
	command := conductorCommand{Do: "loop", Bars: bars}
	if loop.Begins != nil && len(bars) > 0 {
		command.Begins = &loopRun{loop.Begins.StartAt, loop.Begins.Bar}
	}
	if loop.Learn != nil {
		heard, err := chordsOf("learn.heard", loop.Learn.Heard)
		if err != nil {
			return none, err
		}
		command.Learn = &loopLearn{loopRun{loop.Learn.StartAt, loop.Learn.Bar}, loop.Learn.Length, heard}
	}
	return command, nil
}

func chordsOf(field string, bars []string) ([]loopChords, error) {
	var all []loopChords
	for i, bar := range bars {
		chords := loopChords{} // An empty bar is [] for the conductor, and not null.
		for _, name := range strings.Fields(bar) {
			chord, err := readChord(name)
			if err != nil {
				return nil, fmt.Errorf("reading spec.clock.loop.%s[%d]: %w", field, i, err)
			}
			chords = append(chords, chord)
		}
		all = append(all, chords)
	}
	return all, nil
}

// readChord reads a name as midi-operator/chord does. The examples of that crate have
// each name on every root, and the names over a bass only for some of them.
func readChord(name string) (chord [5]int, err error) {
	names := namesOfChords()
	above, bass, over := strings.Cut(name, "/")
	chord, known := names[above]
	if over {
		low, isNote := names[bass]
		known = known && isNote && len(strings.TrimRight(bass, "#b")) == 1
		chord[1] = low[0]
	}
	if !known {
		return chord, fmt.Errorf("%q isn't a chord: want a letter from A to G, # or b after it if it needs one, and what kind of chord it is, as in Am, F#m7, C/E, or A5", name)
	}
	return chord, nil
}

var namesOfChords = sync.OnceValue(func() map[string][5]int {
	raw, err := os.ReadFile("../midi-operator/chord/testdata/typed.txt")
	if err != nil {
		panic(err)
	}
	names := map[string][5]int{}
	for line := range strings.Lines(string(raw)) {
		// A name, its chord, how the crate writes it, and what can follow.
		if fields := strings.Split(line, "\t"); len(fields) == 4 && fields[1] != "." {
			var chord [5]int
			if _, err := fmt.Sscan(fields[1], &chord[0], &chord[1], &chord[2], &chord[3], &chord[4]); err != nil {
				panic(err)
			}
			names[fields[0]] = chord
		}
	}
	return names
})
