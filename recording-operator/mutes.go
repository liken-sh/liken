package main

// The mutes of inputs, as commands to studio-operator in status.commands.mute
// of a Mixer (studio-operator/mutecommand.go). The screen shows what the mixer
// says about its mutes. What is here is only what became of a key.
//
// No log line says which input it was, because somebody can type a password on
// this keyboard, and the digits mute inputs.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// muteLimit is how long a mute can take from the key to its result.
// studio-operator waits less than that for the mixer.
const muteLimit = 3 * time.Second

// muteFault is a key press that muted nothing, or not for sure.
type muteFault struct {
	mixer  string
	inputs []string
	// message is a sentence for the screen.
	message string
}

// mutePress is one key press until it has a result. A row can have several
// inputs, such as the microphones of a drum kit.
type mutePress struct {
	mixer string
	muted bool
	at    time.Time
	// commands has the ID of the command of each input that has no result yet.
	commands map[string]string
	sent     bool
	// answered means that the API server has the commands for sure. Without an
	// answer, it can have them too.
	answered bool
	// arrived has the inputs whose command the watch has shown.
	arrived map[string]bool
}

// mutes sends the commands and waits for their results.
type mutes struct {
	client  *apiclient.Client
	changed func()
	log     func(string)
	ask     func()

	mu      sync.Mutex
	presses []*mutePress
	faults  []muteFault
}

// newMutes starts the goroutine that sends the commands. It runs until ctx
// ends.
func newMutes(ctx context.Context, running *sync.WaitGroup, client *apiclient.Client, changed func(), log func(string)) *mutes {
	asked, ask := wakeups()
	m := &mutes{client: client, changed: changed, log: log, ask: ask}
	running.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-asked:
			}
			for m.sendNext(ctx) {
			}
		}
	})
	return m
}

// press mutes inputs of a Mixer, or ends their mute. An input is a key of
// studio.MixerCommands. press returns at once.
func (m *mutes) press(mixer string, inputs []string, muted bool) {
	next := &mutePress{mixer: mixer, muted: muted, at: time.Now(), commands: map[string]string{}, arrived: map[string]bool{}}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, input := range inputs {
		next.commands[input] = rand.Text()
		for _, earlier := range m.presses {
			if earlier.mixer == mixer {
				delete(earlier.commands, input)
			}
		}
	}
	m.presses = append(m.presses, next)
	m.forgetSettled()
	time.AfterFunc(muteLimit, m.changed)
	m.ask()
}

// wanted returns what the last press wants of an input, and false when no press
// waits for its result. The next press on it is then the opposite of this, and
// not of what the mixer says.
func (m *mutes) wanted(mixer, input string) (muted, waits bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, each := range m.presses {
		if each.mixer == mixer && each.commands[input] != "" {
			return each.muted, true
		}
	}
	return false, false
}

// take returns the faults since the last call.
func (m *mutes) take() []muteFault {
	m.mu.Lock()
	defer m.mu.Unlock()
	faults := m.faults
	m.faults = nil
	return faults
}

// look finds the results in what the watch shows.
func (m *mutes) look(mixers []studio.Mixer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, each := range m.presses {
		var status studio.MixerStatus
		if at := slices.IndexFunc(mixers, func(held studio.Mixer) bool { return held.Metadata.Name == each.mixer }); at >= 0 {
			status = mixers[at].Status
		}
		failed := map[string][]string{}
		causes := map[string]bool{}
		for input, id := range each.commands {
			outcome, cause := each.outcome(status, input, id)
			if outcome != muteWaits {
				delete(each.commands, input)
			}
			if outcome != muteWaits && outcome != "" {
				failed[outcome] = append(failed[outcome], input)
				causes[cause] = true
			}
		}
		// The screen has only what to do. The log has the cause, and never the
		// input, because that would say which key somebody pressed.
		for _, cause := range slices.Sorted(maps.Keys(causes)) {
			m.log(fmt.Sprintf("muting at the Mixer %s: %s", each.mixer, cause))
		}
		for _, message := range slices.Sorted(maps.Keys(failed)) {
			m.fail(each.mixer, failed[message], message)
		}
	}
	m.forgetSettled()
}

// muteWaits is the outcome of a command without a result.
const muteWaits = "waits"

// outcome returns what the screen says about one command, and the cause for the
// log. Both are empty when the mixer did what it says or somebody else gave a
// newer one.
func (p *mutePress) outcome(status studio.MixerStatus, input, id string) (message, cause string) {
	if status.Commands != nil {
		held := status.Commands.Mute[input].ID
		if held == id {
			p.arrived[input] = true
		} else if p.arrived[input] {
			return "", ""
		}
	}
	if status.Results != nil {
		if result := status.Results.Mute[input]; result.ID == id {
			if result.Result == studio.ResultConfirmed {
				return "", ""
			}
			return failedMute(result.Reason), fmt.Sprintf("studio-operator says %q", result.Reason)
		}
	}
	switch {
	case time.Since(p.at) < muteLimit:
		return muteWaits, ""
	case mutedAt(status, input) == p.muted && p.arrived[input]:
		// The result got lost, and the mute didn't.
		return "", ""
	case !p.answered && !p.arrived[input]:
		return noAnswer, "the API server didn't answer"
	}
	return "Not sure that worked. Check the mixer", "studio-operator didn't answer"
}

func failedMute(reason string) string {
	switch reason {
	case studio.ReasonUnreachable:
		return "The mixer isn't responding"
	case studio.ReasonNotConfirmed:
		return "Not sure that worked. Check the mixer"
	case studio.ReasonUnknownInput:
		return "The mixer doesn't have that input"
	case studio.ReasonExpired:
		return noAnswer
	}
	return "That didn't work: studio-operator says " + strconv.Quote(reason)
}

// mutedAt reports whether the mixer says that an input is muted.
func mutedAt(status studio.MixerStatus, input string) bool {
	if input == studio.AuxInputKey {
		return status.Behringer != nil && status.Behringer.Aux != nil && status.Behringer.Aux.Muted != nil && *status.Behringer.Aux.Muted
	}
	return slices.ContainsFunc(status.Inputs, func(i studio.MixerInput) bool {
		return strconv.Itoa(i.Number) == input && i.Muted != nil && *i.Muted
	})
}

// fail and forgetSettled need the lock.
func (m *mutes) fail(mixer string, inputs []string, message string) {
	slices.Sort(inputs)
	m.faults = append(m.faults, muteFault{mixer, inputs, message})
}

func (m *mutes) forgetSettled() {
	m.presses = slices.DeleteFunc(m.presses, func(p *mutePress) bool { return len(p.commands) == 0 })
}

// sendNext sends every press on one Mixer that waits, and returns false when
// there is none. A press that is too old is never sent.
func (m *mutes) sendNext(ctx context.Context) bool {
	mixer := ""
	commands := map[string]studio.MuteCommand{}
	var until time.Time
	m.mu.Lock()
	for _, each := range m.presses {
		if each.sent || time.Since(each.at) >= muteLimit || mixer != "" && each.mixer != mixer {
			continue
		}
		mixer, each.sent, until = each.mixer, true, each.at.Add(muteLimit)
		for input, id := range each.commands {
			commands[input] = studio.MuteCommand{ID: id, At: each.at.UTC(), Muted: each.muted}
		}
	}
	m.mu.Unlock()
	if mixer == "" {
		return false
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	refused, answered := m.send(ctx, mixer, commands)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settle(mixer, commands, refused, answered)
	m.changed()
	return true
}

// settle notes the answer of the API server for the presses that were sent.
func (m *mutes) settle(mixer string, commands map[string]studio.MuteCommand, refused string, answered bool) {
	for _, each := range m.presses {
		if each.mixer != mixer || !each.sent {
			continue
		}
		var failed []string
		for input, id := range each.commands {
			if commands[input].ID != id {
				continue
			}
			each.answered = answered
			if refused != "" {
				failed = append(failed, input)
				delete(each.commands, input)
			}
		}
		if len(failed) > 0 {
			m.fail(mixer, failed, refused)
		}
	}
	m.forgetSettled()
}

// send returns what the screen says when the Mixer has the commands for sure
// not, and whether the API server answered.
func (m *mutes) send(ctx context.Context, mixer string, commands map[string]studio.MuteCommand) (refused string, answered bool) {
	body, _ := json.Marshal(map[string]any{"status": map[string]any{"commands": studio.MixerCommands{Mute: commands}}})
	status := 0
	var written studio.Mixer
	err := m.client.WithContext(ctx).WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		Request(http.MethodPatch, studio.MixerPath(mixer)+"/status?fieldManager="+partsFieldManager, "application/merge-patch+json", body, &written)
	switch {
	case status == http.StatusNotFound:
		m.log(fmt.Sprintf("muting at the Mixer %s: the cluster has no such Mixer", mixer))
		return "There's no Mixer named " + mixer, true
	case err != nil && refuses(status):
		// The API server's message can have the input in it.
		m.log(fmt.Sprintf("muting at the Mixer %s: the API server refused it with %d", mixer, status))
		return complain(err), true
	case err != nil:
		if status == 0 {
			m.log(fmt.Sprintf("muting at the Mixer %s: %v", mixer, err))
		} else {
			m.log(fmt.Sprintf("muting at the Mixer %s: the API server answered with %d", mixer, status))
		}
		return "", false
	case written.Status.Commands == nil:
		// The API server drops a field that the CRD doesn't have.
		m.log(fmt.Sprintf("muting at the Mixer %s: its CRD has no status.commands. Apply the manifests of studio-operator again", mixer))
		return "Update studio-operator to mute from here", true
	}
	return "", true
}
