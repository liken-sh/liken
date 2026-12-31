package main

// The tuner, a program that finds the pitch of what people play. It runs in a
// pod of its own (tunerpod.go), because whoever has its token can hear the
// room, and the program that reads the keyboard has no need for that.
//
// It hears the sound only while somebody reads its state, which control does
// all the time. A new reader after a while without any starts a new
// connection to audio-api at once. So control decides when it's worth to try
// again, and a mixer that comes back is heard in a moment.
//
// It keeps the last quarter of a second of the sound in memory (tunerear.go),
// and writes nothing.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const tunerCommand = "tuner"

// soundArguments are the arguments of the tuner or the chord finder for a sound, and
// readSoundArguments reads the ones after the command.
func soundArguments(command string, wish tunerWish) []string {
	arguments := []string{command, "--source", wish.source}
	for _, each := range wish.channels {
		arguments = append(arguments, "--channel", fmt.Sprintf("%d=%s", each.Number, each.Name))
	}
	if wish.model != "" {
		arguments = append(arguments, "--model", wish.model)
	}
	return arguments
}

func readSoundArguments(command string, arguments []string) (tunerWish, error) {
	var wish tunerWish
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&wish.source, "source", "", "the name of the Source")
	flags.Func("channel", "a channel of the Source, such as 4=trumpet", func(text string) error {
		number, name, _ := strings.Cut(text, "=")
		place, err := strconv.Atoi(number)
		if err != nil || place < 1 || name == "" {
			return errors.New("want a number from 1 on, an equals sign, and a name, such as 4=trumpet")
		}
		wish.channels = append(wish.channels, tunerInput{place, name})
		return nil
	})
	if command == chordsCommand {
		flags.StringVar(&wish.model, "model", "", "the directory of a net")
	}
	if err := flags.Parse(arguments); err != nil {
		return tunerWish{}, fmt.Errorf("reading the arguments of %s: %w", command, err)
	}
	if wish.source == "" || len(wish.channels) == 0 || flags.NArg() > 0 {
		return tunerWish{}, fmt.Errorf("the arguments of %s are %q, want --source once and --channel for each channel", command, arguments)
	}
	return wish, nil
}

// tunerProgram serves GET /state.
type tunerProgram struct {
	wish   tunerWish
	access audioAccess
	log    func(string)

	// ctx ends the sound, and running waits for that.
	ctx     context.Context
	running sync.WaitGroup

	mu      sync.Mutex
	changed chan struct{}
	// sound is nil while nobody reads the state.
	sound   *tunerSound
	readers int
}

func newTunerProgram(ctx context.Context, wish tunerWish, access audioAccess, log func(string)) *tunerProgram {
	return &tunerProgram{ctx: ctx, wish: wish, access: access, log: log, changed: make(chan struct{})}
}

// serve answers until the program's context ends.
func (p *tunerProgram) serve(listener net.Listener) error {
	server := &http.Server{Handler: p, ReadHeaderTimeout: stuckReader}
	stop := context.AfterFunc(p.ctx, func() { _ = server.Close() })
	defer stop()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	p.running.Wait()
	return nil
}

// tell wakes every reader.
func (p *tunerProgram) tell() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.changed)
	p.changed = make(chan struct{})
}

// join starts the sound for the first reader. All readers share it, because
// each connection to audio-api takes a tap.
func (p *tunerProgram) join() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.readers++
	if p.sound == nil {
		p.sound = startSound(p.ctx, &p.running, p.access, p.wish, p.tell, p.log)
	}
}

// leave stops it after the last one.
func (p *tunerProgram) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readers--; p.readers == 0 {
		p.sound.stop()
		p.sound = nil
	}
}

// line returns the state now, and a channel that closes after the next change.
func (p *tunerProgram) line() ([]byte, <-chan struct{}) {
	p.mu.Lock()
	heard, changed := p.sound.take(), p.changed
	p.mu.Unlock()
	fresh := time.Since(heard.at) <= pitchContact
	state := tunerState{Source: p.wish.source, State: heard.state, Message: heard.message, Plays: heard.plays && fresh}
	for index, each := range p.wish.channels {
		input := tunedInput{tunerInput: each}
		if fresh && index < len(heard.pitches) {
			input.Hertz = heard.pitches[index]
		}
		state.Channels = append(state.Channels, input)
	}
	line, _ := json.Marshal(state)
	return append(line, '\n'), changed
}

func (p *tunerProgram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !asksForState(w, r) {
		return
	}
	p.join()
	defer p.leave()
	sendLines(w, r, p.line)
}
