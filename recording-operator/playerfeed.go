package main

// The connections of control to the player of a song's layers
// (recorder/PLAYER.md): its state, the song and the mix that it has, and the
// commands. The loop of control only says what it wants, and never waits.
//
// The song, the mix, and the commands go out beside one another, so a song that
// the player takes slowly holds back no mute and no stop. A command that starts
// something waits for the song and the mix that were there when somebody
// pressed the key. A stop waits for nothing.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	// playerSilence is how long the player can say nothing before control
	// connects again. It sends a line at least each second.
	playerSilence = 3 * time.Second

	// playerTimeout limits one PUT of the song or the mix, and playerRetry is
	// the wait after one that failed. Nothing tells a client when it works again.
	playerTimeout = 5 * time.Second
	playerRetry   = time.Second

	// commandLimit is how long a command can take from the key to its answer. A
	// take that starts later would surprise people.
	commandLimit = 3 * time.Second

	// keptRuns is how many runs have their last line kept. The place of a take
	// comes from the line of its run, also when another run has begun.
	keptRuns = 8
)

// playerOutcome is what became of a command.
type playerOutcome string

const (
	playerAccepted playerOutcome = "accepted"
	// playerRefused means that the command, or the song or the mix that it
	// needs, is wrong.
	playerRefused playerOutcome = "refused"
	playerNotNow  playerOutcome = "notNow"
	playerNoSink  playerOutcome = "noSink"
	// playerGone means that the player didn't answer.
	playerGone playerOutcome = "gone"
	// playerSlow means that the player hadn't taken the song in time, so the
	// command never went out.
	playerSlow playerOutcome = "slow"
	// playerWithdrawn means that a stop came before the command went out.
	playerWithdrawn playerOutcome = "withdrawn"
)

type playerAnswer struct {
	command playerCommand
	outcome playerOutcome
	// message is what the player said about a refusal.
	message string
}

// playerHearing is what control knows about the player.
type playerHearing struct {
	// state is the last line, also of a connection that ended. It is nil before
	// the first one. heardAt is when it came.
	state     *playerState
	heardAt   time.Time
	connected bool
	// problem is why the player refused the song or the mix that it was sent
	// last.
	problem string
	// answers has the commands that got an answer since the last call of take,
	// in the order of the answers.
	answers []playerAnswer
}

// playerBody is the newest song or the newest mix that control wants.
type playerBody struct {
	path string
	// ask wakes the goroutine that sends it.
	asked <-chan struct{}
	ask   func()

	// body is nil before anybody wanted one, and number counts the bodies.
	body   []byte
	number int
	// answered is the number of the last body that this connection's player
	// answered, and problem is why it refused that one.
	answered int
	problem  string
}

// waitingCommand is a listen, a jump, or a take that hasn't gone out.
type waitingCommand struct {
	playerCommand
	connection int
	until      time.Time
	// song and mix are the numbers of the bodies that it needs.
	song, mix int
}

// playerFeed follows the player of one Recorder, also when it moves to another
// address.
type playerFeed struct {
	ctx       context.Context
	running   *sync.WaitGroup
	transport http.RoundTripper
	changed   func()
	log       func(string)

	mu      sync.Mutex
	address string
	leave   context.CancelFunc
	// connection counts the connections that ended. requests ends with the
	// connection, and with it everything that was sent to its player.
	connection  int
	connected   bool
	requests    context.Context
	endRequests context.CancelFunc

	state   *playerState
	heardAt time.Time
	// runs has the last line of each run, the newest at the end.
	runs    []playerState
	answers []playerAnswer

	song, mix playerBody

	// waiting are the commands that start something. sending is the one that is
	// under way, stops counts the stops that are, and stopAgain is the stop that
	// came while its own run was being sent.
	waiting   []waitingCommand
	sending   *playerCommand
	stops     int
	stopAgain *playerCommand
	// moved is closed when something changes that a waiting command waits for.
	moved chan struct{}

	logged map[string]string
}

// newPlayerFeed starts the feed without an address. It runs until ctx ends.
func newPlayerFeed(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, changed func(), log func(string)) *playerFeed {
	f := &playerFeed{ctx: ctx, running: running, transport: transport, changed: changed, log: log, moved: make(chan struct{}), logged: map[string]string{}}
	f.requests, f.endRequests = context.WithCancel(ctx)
	for wish, path := range map[*playerBody]string{&f.song: "/load", &f.mix: "/mix"} {
		wish.path = path
		wish.asked, wish.ask = wakeups()
		running.Go(func() { f.keepSending(wish) })
	}
	running.Go(f.sendCommands)
	return f
}

// connect follows the player at an address, and none when it is empty.
func (f *playerFeed) connect(address string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if address == f.address {
		return
	}
	if f.leave != nil {
		f.leave()
		f.leave = nil
	}
	f.address = address
	f.disconnect()
	if address == "" {
		return
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.leave = cancel
	// The last lines of the stream before this one can still arrive.
	own := func() bool { return ctx.Err() == nil }
	stream := lineStream{program: "player", transport: f.transport, address: address, path: "/state", silence: playerSilence, ended: func() {
		f.mu.Lock()
		if own() {
			f.disconnect()
		}
		f.mu.Unlock()
		f.changed()
	}}
	f.running.Go(func() {
		defer cancel()
		keepFollowing(ctx, stream, func(line []byte) error {
			state, err := readPlayerState(line)
			if err != nil {
				return err
			}
			f.mu.Lock()
			if own() {
				f.hear(state)
			}
			f.mu.Unlock()
			f.changed()
			return nil
		})
	})
}

// disconnect forgets what the player had. The last line stays, because the
// place of a take comes from it. The caller holds the lock.
func (f *playerFeed) disconnect() {
	f.connection++
	f.connected = false
	f.endRequests()
	f.requests, f.endRequests = context.WithCancel(f.ctx)
	f.song.answered, f.mix.answered = 0, 0
	f.move()
}

func (f *playerFeed) hear(state playerState) {
	f.state, f.heardAt = &state, time.Now()
	if state.Run != "" {
		f.runs = slices.DeleteFunc(f.runs, func(s playerState) bool { return s.Run == state.Run })
		f.runs = append(f.runs, state)
		f.runs = f.runs[max(len(f.runs)-keptRuns, 0):]
	}
	if !f.connected {
		f.connected = true
		f.song.ask()
		f.mix.ask()
	}
}

// move wakes the commands that wait. The caller holds the lock.
func (f *playerFeed) move() {
	close(f.moved)
	f.moved = make(chan struct{})
}

// take returns what the player said last, and the answers since the last call.
func (f *playerFeed) take() playerHearing {
	f.mu.Lock()
	defer f.mu.Unlock()
	heard := playerHearing{state: f.state, heardAt: f.heardAt, connected: f.connected, problem: f.song.problem, answers: f.answers}
	if heard.problem == "" {
		heard.problem = f.mix.problem
	}
	f.answers = nil
	return heard
}

// ofRun returns the last line about a run, or nil. It stays after the player is
// gone.
func (f *playerFeed) ofRun(run string) *playerState {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, state := range f.runs {
		if state.Run == run {
			return &state
		}
	}
	return nil
}

// load says which song the player has to have, and mixes what people hear. Both
// return at once.
func (f *playerFeed) load(song playerLoad) { f.want(&f.song, song) }

func (f *playerFeed) mixes(mix playerMix) { f.want(&f.mix, mix) }

func (f *playerFeed) want(wish *playerBody, value any) {
	body, _ := json.Marshal(value)
	f.mu.Lock()
	defer f.mu.Unlock()
	if bytes.Equal(body, wish.body) {
		return
	}
	wish.body = body
	wish.number++
	wish.ask()
}

// play sends a command. It returns at once, and take has the answer later. A
// command is never sent twice, except for a stop that overtook its own run.
func (f *playerFeed) play(command playerCommand) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if command.Do == playStop {
		f.stop(command)
		return
	}
	if !f.connected {
		f.answer(command, playerGone, "")
		return
	}
	next := waitingCommand{playerCommand: command, connection: f.connection, until: time.Now().Add(commandLimit)}
	if command.Do != playJump {
		next.song, next.mix = f.song.number, f.mix.number
	} else if last := len(f.waiting) - 1; last >= 0 && f.waiting[last].Do == playJump && f.waiting[last].Run == command.Run {
		// Only the newest place matters while somebody holds an arrow key.
		f.waiting[last] = next
		return
	}
	f.waiting = append(f.waiting, next)
	f.move()
}

// stop sends a stop beside everything else. The caller holds the lock.
func (f *playerFeed) stop(command playerCommand) {
	withdrawn := false
	f.waiting = slices.DeleteFunc(f.waiting, func(held waitingCommand) bool {
		if held.Run != command.Run {
			return false
		}
		withdrawn = withdrawn || held.Do != playJump
		f.answer(held.playerCommand, playerWithdrawn, "")
		return true
	})
	if withdrawn {
		// The player never heard of this run.
		f.answer(command, playerAccepted, "")
		return
	}
	if f.sending != nil && f.sending.Run == command.Run {
		f.stopAgain = &command
	}
	f.stops++
	address := f.address
	f.running.Go(func() {
		outcome, message := f.send(f.ctx, address, command, commandLimit)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stops--
		f.answer(command, outcome, message)
		f.move()
	})
}

// answer keeps the answer of a command for take. The caller holds the lock.
func (f *playerFeed) answer(command playerCommand, outcome playerOutcome, message string) {
	f.answers = append(f.answers, playerAnswer{command, outcome, message})
	f.changed()
}

// send sends a command once.
func (f *playerFeed) send(ctx context.Context, address string, command playerCommand, limit time.Duration) (playerOutcome, string) {
	if address == "" {
		return playerGone, ""
	}
	body, _ := json.Marshal(command)
	status, said, err := putPlayer(ctx, f.transport, address, "/play", body, limit)
	f.note("/play", said, status, err)
	switch {
	case err != nil:
		return playerGone, ""
	case status/100 == 2:
		return playerAccepted, ""
	case status == http.StatusConflict:
		return playerNotNow, said
	case status == http.StatusServiceUnavailable:
		return playerNoSink, said
	default:
		return playerRefused, said
	}
}

// sendCommands sends the commands that start something, one after the other.
func (f *playerFeed) sendCommands() {
	for {
		next, connection, address, ready := f.nextCommand()
		if !ready {
			return
		}
		outcome, message := f.send(connection, address, next.playerCommand, time.Until(next.until))
		f.mu.Lock()
		if outcome == playerGone && f.plays(next.Run) {
			// Only the answer got lost.
			outcome = playerAccepted
		}
		f.answer(next.playerCommand, outcome, message)
		f.sending = nil
		again := f.stopAgain
		f.stopAgain = nil
		f.mu.Unlock()
		if again != nil {
			// The stop can have arrived before the command that it was for.
			f.send(f.ctx, address, *again, commandLimit)
		}
	}
}

func (f *playerFeed) plays(run string) bool {
	return f.state != nil && f.state.Run == run && f.state.State != playerStopped && f.state.State != playerFailed
}

// nextCommand waits for a command that can go out. It answers the ones that
// never can, and returns false when the feed ends.
func (f *playerFeed) nextCommand() (waitingCommand, context.Context, string, bool) {
	for {
		f.mu.Lock()
		var late <-chan time.Time
		if len(f.waiting) > 0 {
			next := f.waiting[0]
			outcome, message := f.hinders(next)
			if outcome != playerWaits {
				f.waiting = f.waiting[1:]
			}
			if outcome == "" {
				f.sending = &next.playerCommand
				connection, address := f.requests, f.address
				f.mu.Unlock()
				return next, connection, address, true
			}
			if outcome != playerWaits {
				f.answer(next.playerCommand, outcome, message)
				f.mu.Unlock()
				continue
			}
			late = time.After(time.Until(next.until))
		}
		moved := f.moved
		f.mu.Unlock()
		select {
		case <-moved:
		case <-late:
		case <-f.ctx.Done():
			return waitingCommand{}, nil, "", false
		}
	}
}

// playerWaits is only for hinders.
const playerWaits playerOutcome = "waits"

// hinders returns why a command can't go out, and an empty outcome when it can.
// The caller holds the lock.
func (f *playerFeed) hinders(next waitingCommand) (playerOutcome, string) {
	switch {
	case next.connection != f.connection:
		return playerGone, ""
	case !time.Now().Before(next.until):
		return playerSlow, ""
	case f.stops > 0:
		// A listen that arrives before the stop of a take is refused.
		return playerWaits, ""
	}
	for wish, needs := range map[*playerBody]int{&f.song: next.song, &f.mix: next.mix} {
		if wish.answered < needs {
			return playerWaits, ""
		}
		if needs > 0 && wish.problem != "" {
			// The player would play the song that it had before.
			return playerRefused, wish.problem
		}
	}
	return "", ""
}

// keepSending sends the song or the mix once for each connection, and whenever
// it changes. A body that a newer one replaced before it went out never does.
func (f *playerFeed) keepSending(wish *playerBody) {
	for f.ctx.Err() == nil {
		f.mu.Lock()
		body, number, connection, requests, address := wish.body, wish.number, f.connection, f.requests, f.address
		idle := !f.connected || wish.answered == number
		f.mu.Unlock()
		var again <-chan time.Time
		if !idle {
			status, said, err := putPlayer(requests, f.transport, address, wish.path, body, playerTimeout)
			f.note(wish.path, said, status, err)
			if err == nil && (status/100 == 2 || status == http.StatusBadRequest) {
				f.mu.Lock()
				if f.connection == connection {
					wish.answered, wish.problem = number, said
					f.move()
				}
				f.mu.Unlock()
				f.changed()
				continue
			}
			again = time.After(playerRetry)
		}
		select {
		case <-f.ctx.Done():
		case <-wish.asked:
		case <-again:
		}
	}
}

// note logs a failure once, until the same path works again or fails in another
// way.
func (f *playerFeed) note(path, said string, status int, err error) {
	text := ""
	switch {
	case err != nil && f.ctx.Err() == nil:
		text = fmt.Sprintf("sending PUT %s to the player: %v", path, err)
	case err == nil && status/100 != 2:
		text = fmt.Sprintf("the player answered PUT %s with %d: %s", path, status, said)
	}
	f.mu.Lock()
	last := f.logged[path]
	f.logged[path] = text
	f.mu.Unlock()
	if text != "" && text != last {
		f.log(text)
	}
}

// putPlayer returns the status and, for a refusal, what the player said.
func putPlayer(ctx context.Context, transport http.RoundTripper, address, path string, body []byte, limit time.Duration) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+address+path, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.RoundTrip(request)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode/100 == 2 {
		return response.StatusCode, "", nil
	}
	said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
	text := string(bytes.TrimSpace(said))
	if text == "" {
		text = http.StatusText(response.StatusCode)
	}
	return response.StatusCode, text, nil
}
