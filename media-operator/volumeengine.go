package main

// The volume engine turns volume key presses, and messages on a Player's
// volume/commands topic, into a VolumeAsk for each device that sets the
// Player's level. The operator sends the request to a Sink or to the
// provider through PlayerControl. Each pass reads the reported levels and
// gives them to the engine (volumedevices.go). The engine is the only
// writer of the Player's volume topic. It publishes the target each time
// a press moves it, and each change that a person makes at the device.
//
// A held remote key sends a press about every 42 ms. The new level may
// arrive several presses later because a request and the device's
// response both travel through the API server.
// If each press stepped from the reported level, several presses in a
// row would compute the same target, and the device would move one step
// for all of them. So a press steps from the pending target, and from
// the reported level only when no target is pending.
//
// While a volume-down key is held, the device reports each earlier
// request after later presses have moved the target lower, so a screen
// that drew those reports would show the level going up. So the engine
// publishes no report while a target is pending. The target stops being
// pending when the device reports it, or after volumeSettleWait.

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VolumeAsk uses the selected device's scale.
type VolumeAsk struct {
	Level float64 `json:"level"`
	Mute  bool    `json:"mute"`
	At    string  `json:"at"`
}

// askTimeLayout is RFC 3339 with milliseconds, so two requests within
// one second have different at values.
const askTimeLayout = "2006-01-02T15:04:05.000Z07:00"

// nextAskTime returns the at value for a new request. When the time
// equals previous, as for two requests in one millisecond, it returns
// previous plus one millisecond, so audio-operator does not ignore
// the second request as a repeat.
func nextAskTime(previous string, now time.Time) string {
	at := now.UTC().Format(askTimeLayout)
	if at != previous {
		return at
	}
	before, err := time.Parse(askTimeLayout, previous)
	if err != nil {
		return at
	}
	return before.Add(time.Millisecond).UTC().Format(askTimeLayout)
}

// volumePacing is the shortest time between two requests for one
// device. Sonos tells a controller to send at most one volume command
// every 100 ms (docs.sonos.com/docs/volume), and a held key repeats
// faster than that. The first request is written at once. A press inside
// the interval moves the target and writes nothing, and the write at the
// end of the interval sends the latest target.
const volumePacing = 100 * time.Millisecond

// volumeSettleWait is how long a target stays pending while the device
// has not reported it. Some devices never report the target: a receiver
// whose own limit is below it, or one whose provider restarted
// and skipped the request in its first pass. After this wait the engine
// publishes the level that the device reports, and the next press steps
// from that level.
const volumeSettleWait = time.Second

const (
	deviceProvider = "provider"
	deviceSink     = "sink"
)

// volumeDevice is one device that sets a Player's level, as the last pass
// read it. max, step, and level are in the device's own units. reported
// is false until the device reports a level, and until then a press has
// no level to step from.
type volumeDevice struct {
	session   string
	term      providerTerm
	min       float64
	kind      string
	name      string
	max       float64
	step      float64
	level     float64
	mute      bool
	reported  bool
	matchedAt string
	// indicator is the indicator field of the topic payload for this
	// device. It is empty when the Player's screens draw the volume bar,
	// and relayIndicatorReceiver for a device that draws its own
	// overlay.
	indicator string
}

func (d volumeDevice) key() string {
	if d.session != "" {
		return d.session + "/" + d.kind + "/" + d.name
	}
	return d.kind + "/" + d.name
}

func (d volumeDevice) sameRoute(other volumeDevice) bool {
	return d.key() == other.key() && d.min == other.min && d.max == other.max && d.step == other.step
}

func (d volumeDevice) expired() bool {
	return d.term.known && !d.term.live(time.Now())
}

func (d volumeDevice) sameReport(other volumeDevice) bool {
	return d.sameRoute(other) && d.reported == other.reported && d.level == other.level && d.mute == other.mute
}

// volumeChange is the change that one press or one message makes to a
// Player: a step up or down, or a change of the mute.
type volumeChange struct {
	step int
	mute muteChange
}

type muteChange int

const (
	muteKeep muteChange = iota
	muteToggle
	muteOn
	muteOff
)

// relayLevel is the payload of the Player's volume topic: the level as
// a fraction of the device's range, the mute, and which component draws
// the indicator. Without an indicator, the screens draw the bar.
type relayLevel struct {
	Available *bool   `json:"available,omitempty"`
	Level     float64 `json:"level"`
	Muted     bool    `json:"muted"`
	Indicator string  `json:"indicator,omitempty"`
}

// relayIndicatorReceiver marks a level that the receiver draws on the TV
// itself. The screens track the level and draw no bar for it, so the TV
// shows one indicator.
const relayIndicatorReceiver = "receiver"

// volumeTarget is the target level for one device, and the state of the
// writes that send it to the device's object.
type volumeTarget struct {
	device  volumeDevice
	unit    string
	level   float64
	mute    bool
	pending bool

	// Each move increments generation and restarts expiry. Stopping a
	// timer does not stop a callback that has already started, so the
	// callback compares the generation it captured with this one and
	// does nothing when they differ.
	generation int
	expiry     *time.Timer

	// Write pacing. scheduled is true while a write waits for its
	// interval. writing is true until the API server responds to a write.
	// A press during a write sets again, and flush then schedules one
	// more write.
	lastWrite time.Time
	// A sink can report an earlier write while a hold keeps moving
	// the target. Remember a settle window of writes by timestamp.
	// Other clients' clocks need not agree with this machine's.
	sentAt    [volumeSettleWait/volumePacing + 1]string
	scheduled bool
	writing   bool
	again     bool
}

// volumeUnit is the engine's state for one Player: its devices, the key of
// the device whose level the topic carries, and whether the engine has
// published the Player's level in this broker session.
type volumeUnit struct {
	// After changing routes, ignore repeats until a fresh press.
	waitForPress bool
	devices      []volumeDevice
	relayed      string
	announced    bool
}

// volumeEngine holds every Player's devices and every device's target.
// The pass, the bus reader, and the timers all call it, so one mutex
// guards it. Writes to the API server run with the mutex released.
type volumeEngine struct {
	// A route change must drain in-flight sends before acknowledging
	// the handoff. Writes can run together and leave the engine mutex
	// free to accept repeats while the API server responds.
	writes  sync.RWMutex
	mutex   sync.Mutex
	units   map[string]*volumeUnit
	targets map[string]*volumeTarget
	// brokerPayload is the last payload on each Player's topic, from the
	// operator's own subscription or its own publish.
	brokerPayload map[string]string

	write   func(unit string, device volumeDevice, ask VolumeAsk) error
	publish func(unit string, payload []byte)
	log     io.Writer
}

func newVolumeEngine(write func(string, volumeDevice, VolumeAsk) error, publish func(string, []byte), log io.Writer) *volumeEngine {
	return &volumeEngine{
		units:         map[string]*volumeUnit{},
		targets:       map[string]*volumeTarget{},
		brokerPayload: map[string]string{},
		write:         write,
		publish:       publish,
		log:           log,
	}
}

// A volume press that woke the room has already done its job. Its
// repeats must wait for the person to release the key and press again.
func (e *volumeEngine) consumePress(unit string) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if state := e.units[unit]; state != nil {
		state.waitForPress = true
	}
}

// press moves the target of each of the Player's devices and schedules the
// writes. A quiet press is a repeat of a held key. It does the same work
// and writes no log line, because the first press wrote one.
func (e *volumeEngine) press(unit string, change volumeChange, trigger string, quiet bool) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	state := e.units[unit]
	if state == nil || len(state.devices) == 0 {
		if !quiet {
			logLine(e.log, "%s, set no level, because the unit has no volume devices", trigger)
		}
		return
	}
	if quiet && state.waitForPress {
		return
	}
	state.waitForPress = false
	var moves []string
	for index, device := range state.devices {
		moves = append(moves, e.move(unit, device, change, index == 0))
	}
	if !quiet {
		logLine(e.log, "%s, %s", trigger, joinMoves(moves))
	}
}

// move steps one device's target and returns the log text for it. When
// first is true, move publishes the new target on the Player's topic. It
// publishes even when a press at the end of the scale changes nothing,
// so the screens draw the indicator as feedback for the press.
func (e *volumeEngine) move(unit string, device volumeDevice, change volumeChange, first bool) string {
	if device.expired() {
		return "ignored a press after the provider Lease expired"
	}
	if device.max <= device.min {
		return fmt.Sprintf("changed nothing on %s %s, because volume maximum %g must exceed minimum %g", device.kind, device.name, device.max, device.min)
	}
	target := e.targets[device.key()]
	level, mute := device.level, device.mute
	switch {
	case target != nil && target.pending:
		level, mute = target.level, target.mute
	case !device.reported:
		return fmt.Sprintf("changed nothing on %s %s, because it has reported no level", device.kind, device.name)
	}
	nextLevel := level + float64(change.step)*device.step
	if device.kind != deviceProvider {
		nextLevel = roundLevel(nextLevel)
	}
	nextLevel = min(max(nextLevel, device.min), device.max)
	nextMute := changeMute(mute, change.mute)
	if first {
		e.relay(unit, device, nextLevel, nextMute)
	}
	if nextLevel == level && nextMute == mute {
		return fmt.Sprintf("left %s %s at %s", device.kind, device.name, describeLevel(level, mute))
	}
	if target == nil {
		target = &volumeTarget{}
		e.targets[device.key()] = target
	}
	target.device, target.unit = device, unit
	target.level, target.mute = nextLevel, nextMute
	e.startSettleWait(device.key(), target)
	e.schedule(device.key(), target)
	return fmt.Sprintf("moved %s %s from %s to %s", device.kind, device.name,
		describeLevel(level, mute), describeLevel(nextLevel, nextMute))
}

// startSettleWait marks the target pending and restarts its
// volumeSettleWait timer, so the wait runs from the latest move.
func (e *volumeEngine) startSettleWait(key string, target *volumeTarget) {
	if target.expiry != nil {
		target.expiry.Stop()
	}
	target.generation++
	generation := target.generation
	target.pending = true
	target.expiry = time.AfterFunc(volumeSettleWait, func() { e.publishUnsettled(key, target, generation) })
}

// schedule makes sure the target gets written. A write that waits for
// its interval reads the target when it runs, so it needs nothing more.
// When a write is in flight, schedule sets again, so flush schedules one
// more write when the API server responds.
func (e *volumeEngine) schedule(key string, target *volumeTarget) {
	switch {
	case target.writing:
		target.again = true
		return
	case target.scheduled:
		return
	}
	target.scheduled = true
	wait := time.Until(target.lastWrite.Add(volumePacing))
	if wait <= 0 {
		go e.flush(key, target)
		return
	}
	time.AfterFunc(wait, func() { e.flush(key, target) })
}

// flush writes the target as it is when flush runs. It writes nothing
// when the target is no longer pending, because the device has reported
// it or the settle wait has ended.
func (e *volumeEngine) flush(key string, scheduled *volumeTarget) {
	e.writes.RLock()
	defer e.writes.RUnlock()
	e.mutex.Lock()
	target := e.targets[key]
	if target != scheduled {
		e.mutex.Unlock()
		return
	}
	target.scheduled = false
	if !target.pending || target.device.expired() {
		e.mutex.Unlock()
		return
	}
	now := time.Now()
	ask := VolumeAsk{Level: target.level, Mute: target.mute, At: nextAskTime(target.sentAt[0], now)}
	copy(target.sentAt[1:], target.sentAt[:])
	target.sentAt[0], target.lastWrite, target.writing = ask.At, now, true
	unit, device := target.unit, target.device
	e.mutex.Unlock()

	err := e.write(unit, device, ask)

	e.mutex.Lock()
	defer e.mutex.Unlock()
	target.writing = false
	if err != nil {
		fmt.Fprintf(os.Stderr, "player %s: writing volumeAsk %s on %s %s: %v\n",
			unit, describeLevel(ask.Level, ask.Mute), device.kind, device.name, err)
	}
	if target.again {
		target.again = false
		e.schedule(key, target)
	}
}

// publishUnsettled runs when the device has not reported its target
// within volumeSettleWait. It ends the wait and, when the device is the
// Player's first device, publishes the level that the device last
// reported.
func (e *volumeEngine) publishUnsettled(key string, scheduled *volumeTarget, generation int) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	target := e.targets[key]
	if target != scheduled || !target.pending || target.generation != generation {
		return
	}
	target.pending = false
	state := e.units[target.unit]
	if state == nil || len(state.devices) == 0 || state.devices[0].key() != key {
		return
	}
	device := state.devices[0]
	if !device.reported {
		return
	}
	logLine(e.log, "player %s: %s %s did not report %s within %s, published its report of %s",
		target.unit, device.kind, device.name, describeLevel(target.level, target.mute), volumeSettleWait,
		describeLevel(device.level, device.mute))
	e.relay(target.unit, device, device.level, device.mute)
}

// observe records one pass's read of a Player's devices. A report that
// equals the pending target ends the wait. When no target is pending, a
// changed report is a change that a person made at the device, such as a
// turn of a receiver's knob. observe publishes the first device's level
// when its report changed, when the first device is a different device,
// or when its indicator differs from the topic's.
//
// announce is true once the broker's retained messages have had time to
// arrive. Until then observe publishes nothing. After that it publishes
// the Player's level once in each broker session, unless the topic already
// has that payload.
func (e *volumeEngine) observe(unit string, devices []volumeDevice, announce bool) {
	e.observeRoute(unit, devices, announce, false)
}

func (e *volumeEngine) unavailable(unit string, announce bool) {
	e.observeRoute(unit, nil, announce, true)
}

func (e *volumeEngine) observeRoute(unit string, devices []volumeDevice, announce, disabled bool) {
	e.writes.Lock()
	defer e.writes.Unlock()
	e.mutex.Lock()
	defer e.mutex.Unlock()
	state := e.units[unit]
	if state == nil {
		state = &volumeUnit{}
		e.units[unit] = state
	}
	previous := map[string]volumeDevice{}
	for _, device := range state.devices {
		previous[device.key()] = device
		if target := e.targets[device.key()]; target != nil && target.unit == unit {
			e.updateTarget(target, devices)
		}
	}
	// A repeat moves every sink. Even when the first route stays put,
	// a second speaker could now take a much larger step.
	if disabled || len(state.devices) > 0 && !slices.EqualFunc(state.devices, devices, volumeDevice.sameRoute) {
		state.waitForPress = true
	}
	state.devices = devices
	if disabled {
		state.announced = false
		if announce {
			last, _ := parseRelayLevel([]byte(e.brokerPayload[unit]))
			if last.Available == nil || *last.Available {
				last.Available = new(bool)
				payload, _ := json.Marshal(last)
				e.brokerPayload[unit] = string(payload)
				e.publish(unit, payload)
			}
		}
		return
	}
	for index, device := range devices {
		target := e.targets[device.key()]
		before, seen := previous[device.key()]
		if target != nil && target.pending {
			superseded := device.matchedAt != "" && device.matchedAt != before.matchedAt &&
				!slices.Contains(target.sentAt[:], device.matchedAt)
			if !superseded && (!device.reported || device.level != target.level || device.mute != target.mute) {
				continue
			}
			// A scheduled flush must see no pending level unless a
			// fresh press moves it again. Keep the pacing interval.
			target.pending = false
			target.expiry.Stop()
			if !superseded {
				continue
			}
			e.units[target.unit].waitForPress = true
			seen = false
		}
		if index != 0 || !device.reported || device.max <= device.min {
			continue
		}
		switch {
		case !state.announced && announce:
			state.announced, state.relayed = true, device.key()
			if e.brokerPayload[unit] != string(relayPayload(device, device.level, device.mute)) {
				e.relay(unit, device, device.level, device.mute)
			}
		case !state.announced:
		case state.relayed != device.key(), !seen || !before.sameReport(device),
			e.brokerIndicator(unit) != device.indicator:
			state.relayed = device.key()
			e.relay(unit, device, device.level, device.mute)
		}
	}
}

// Renewing a Lease extends a queued write. Changing the route or
// scale invalidates it, even if a device of that name comes back
// before the timer fires.
func (e *volumeEngine) updateTarget(target *volumeTarget, devices []volumeDevice) {
	for _, next := range devices {
		if next.sameRoute(target.device) {
			target.device = next
			return
		}
	}
	target.expiry.Stop()
	delete(e.targets, target.device.key())
}

// brokerIndicator returns the indicator of the last payload on a Player's
// topic. observe compares the device's indicator with it, and not with
// the previous pass, so an indicator change that arrives while a target
// is pending is published after the wait ends.
func (e *volumeEngine) brokerIndicator(unit string) string {
	level, _ := parseRelayLevel([]byte(e.brokerPayload[unit]))
	return level.Indicator
}

// lastLevel records a payload that the operator's subscription received
// on a Player's topic.
func (e *volumeEngine) recordBrokerPayload(unit string, payload []byte) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.brokerPayload[unit] = string(payload)
}

// newSession clears the recorded topic payloads and the announced flags,
// so the next pass publishes each Player's level again. The bus calls it
// on each connect, because a broker that restarted has no retained
// messages.
func (e *volumeEngine) newSession() {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.brokerPayload = map[string]string{}
	for _, state := range e.units {
		state.announced = false
	}
}

// retain deletes the Players that are not in live, and the targets whose
// device is on no remaining Player and that have nothing pending, scheduled,
// or in flight.
func (e *volumeEngine) retain(live map[string]bool) {
	e.writes.Lock()
	defer e.writes.Unlock()
	e.mutex.Lock()
	defer e.mutex.Unlock()
	named := map[string]bool{}
	for unit, state := range e.units {
		if !live[unit] {
			delete(e.units, unit)
			delete(e.brokerPayload, unit)
			continue
		}
		for _, device := range state.devices {
			named[device.key()] = true
		}
	}
	for key, target := range e.targets {
		if !live[target.unit] || !named[key] {
			target.expiry.Stop()
			delete(e.targets, key)
		}
	}
}

// relay publishes a level of a device on the Player's topic. The caller
// holds the mutex, so publishes for one Player go out in the order the
// engine made them.
func (e *volumeEngine) relay(unit string, device volumeDevice, level float64, mute bool) {
	payload := relayPayload(device, level, mute)
	e.brokerPayload[unit] = string(payload)
	e.publish(unit, payload)
}

// relayPayload returns the topic payload for a level in a device's
// units, as a fraction of the device's max, with the device's indicator.
func relayPayload(device volumeDevice, level float64, mute bool) []byte {
	fraction := 0.0
	if device.max > device.min {
		fraction = math.Round((level-device.min)/(device.max-device.min)*10000) / 10000
	}
	fraction = math.Min(math.Max(fraction, 0), 1)
	payload, err := json.Marshal(relayLevel{Level: fraction, Muted: mute, Indicator: device.indicator})
	if err != nil {
		return nil
	}
	return payload
}

// roundLevel rounds a level to a thousandth. Adding a step such as 0.1
// many times in floating point drifts from the receiver's own steps.
func roundLevel(level float64) float64 {
	return math.Round(level*1000) / 1000
}

func changeMute(mute bool, change muteChange) bool {
	switch change {
	case muteToggle:
		return !mute
	case muteOn:
		return true
	case muteOff:
		return false
	}
	return mute
}

func describeLevel(level float64, mute bool) string {
	text := strconv.FormatFloat(level, 'f', -1, 64)
	if mute {
		return text + ", muted"
	}
	return text
}

func joinMoves(moves []string) string {
	return strings.Join(moves, ", and ")
}
