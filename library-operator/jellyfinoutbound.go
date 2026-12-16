package main

// The progress role publishes the position it stored for a Play. Join
// that with the audience, which names the work and the people to update.
// A Play from an older player still uses its status and final directly.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// How often a position that moved is written. A variable, so a test drives
// the loop in milliseconds.
var jellyfinWriteInterval = 10 * time.Second

// What the role holds for one Play: what the status says, what the audience
// says, and where the last write left it.
type jellyfinPlay struct {
	uid      string
	attempt  int64
	joined   bool
	revision uint64
	item     int
	position int
	duration int
	people   []string
	aliases  map[string]string
	season   int
	episode  int
	// The credits marks of the work's file, in seconds, which move the line
	// the watched rule draws.
	credits  []creditsSpan
	version  string
	final    bool
	released bool
	// An audience alone carries no position, even at the start of a Play.
	pending bool
}

// The outbound half of the role: the server it writes, the index it resolves
// a work and a person through, the positions it wrote, and the Plays it
// holds.
type jellyfinOutbound struct {
	api    *jellyfinAPI
	index  *jellyfinIndex
	echoes *jellyfinEchoes
	now    func() time.Time
	log    io.Writer

	clock      progressclock.Clock
	deliveries map[string]*jellyfinDelivery
	mutex      sync.Mutex
	plays      map[string]*jellyfinPlay
}

func newJellyfinOutbound(api *jellyfinAPI, index *jellyfinIndex, now func() time.Time, log io.Writer) *jellyfinOutbound {
	return &jellyfinOutbound{
		api:        api,
		index:      index,
		echoes:     newJellyfinEchoes(now),
		now:        now,
		log:        log,
		plays:      map[string]*jellyfinPlay{},
		deliveries: map[string]*jellyfinDelivery{},
	}
}

// The sidecar clears its status before the operator can send the
// final. Keep the audience until the operator releases the Play.
func (o *jellyfinOutbound) status(name string, payload []byte) {
	if len(payload) == 0 {
		o.mutex.Lock()
		if held := o.plays[name]; held != nil && held.version == "" && !held.final {
			held.pending = false
		}
		o.mutex.Unlock()
		return
	}
	status := mediaPlayStatus{}
	if err := json.Unmarshal(payload, &status); err != nil {
		o.logf("the status of %s reads as no report: %v", o.named(name), err)
		return
	}
	if status.PositionVersion != "" || status.Attempt != 0 {
		return
	}
	o.report(name, playRecorded{Item: status.Item, Position: status.Position, Duration: status.Duration})
}

// The recorder can close a Play while keeping a better position than
// the final carried. Only its answer names the observation to export.
func (o *jellyfinOutbound) recorded(ctx context.Context, name string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	var record playRecorded
	if json.Unmarshal(payload, &record) != nil || !progressclock.Acceptable(record.PositionVersion, o.now()) {
		return
	}
	o.clock.Observe(record.PositionVersion)
	if o.report(name, record) && record.Ended {
		o.write(ctx, name)
	}
}

func (o *jellyfinOutbound) report(name string, record playRecorded) bool {
	if record.Position == "" {
		return false
	}
	seconds, length := o.seconds(name, record.Position), o.seconds(name, record.Duration)
	o.mutex.Lock()
	defer o.mutex.Unlock()
	held := o.entry(name)
	if held.joined && (held.uid != record.PlayUID || held.attempt != record.Attempt) {
		return false
	}
	version := record.PositionVersion
	if version < held.version {
		return false
	}
	if version != "" && version == held.version {
		// A final can close a Play without changing its last observation.
		held.final = held.final || record.Ended
		return held.pending && record.Ended
	}
	if version == "" && !record.Ended && held.revision != 0 && held.position == seconds && held.item == record.Item {
		return false
	}
	held.uid, held.attempt = record.PlayUID, record.Attempt
	held.item, held.position, held.duration = record.Item, seconds, length
	held.version, held.final, held.pending = version, record.Ended, true
	held.revision++
	return true
}

// audience folds what the operator knows about a Play: who watched and which
// work it is. It answers whether a final was waiting for the audience.
func (o *jellyfinOutbound) audience(name string, payload []byte) bool {
	if len(payload) == 0 {
		o.forget(name)
		return false
	}
	audience := playAudience{}
	if err := json.Unmarshal(payload, &audience); err != nil {
		o.logf("the audience of %s reads as no audience: %v", o.named(name), err)
		return false
	}

	o.mutex.Lock()
	defer o.mutex.Unlock()
	held := o.entry(name)
	if held.uid == audience.PlayUID && held.attempt > audience.Attempt {
		return false
	}
	if held.uid != audience.PlayUID || held.attempt != audience.Attempt {
		held = &jellyfinPlay{uid: audience.PlayUID, attempt: audience.Attempt}
		o.plays[name] = held
	}
	flush := !held.joined && held.final && held.pending
	held.joined = true
	held.people, held.aliases = audience.People, audience.Aliases
	held.season, held.episode = audience.Season, audience.Episode
	held.credits = audience.Credits
	return flush
}

// final folds the last status of a Play and writes at once, because the
// position a person resumes from is the one the Play ended on.
func (o *jellyfinOutbound) final(ctx context.Context, name string, payload []byte) {
	if len(payload) == 0 {
		o.forget(name)
		return
	}
	final := playFinal{}
	if err := json.Unmarshal(payload, &final); err != nil {
		o.logf("the final status of %s reads as no status: %v", o.named(name), err)
		return
	}
	if final.PositionVersion == "" && final.Attempt == 0 && o.report(name, playRecorded{Item: final.Item, Position: final.Position, Duration: final.Duration, Ended: true}) {
		o.write(ctx, name)
	}
}

// tick writes every Play whose position moved since its last write. A Play
// that stands still writes nothing, so a paused film is one message on the
// bus and no request to Jellyfin.
func (o *jellyfinOutbound) tick(ctx context.Context) {
	for _, name := range o.moved() {
		o.write(ctx, name)
	}
}

// The Plays a tick writes, in name order, so a pass makes its requests in one
// order.
func (o *jellyfinOutbound) moved() []string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	names := []string{}
	for name, held := range o.plays {
		if held.pending && len(held.people) > 0 {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// write puts one Play's position into Jellyfin, once per person. A Play
// nobody claimed writes nothing, because a user-data write names a user.
// A work or a person Jellyfin does not hold leaves a line in the pod log and
// no write. The index has already asked the server again by the time this
// answers.
//
// A final write is the end of a Play a person stopped or watched through,
// so each person's write leaves a line. A tick's write moves a position
// that plays on, and leaves a line only where it fails.
func (o *jellyfinOutbound) write(ctx context.Context, name string) {
	o.mutex.Lock()
	live, standing := o.plays[name]
	if !standing || !live.pending || len(live.people) == 0 {
		o.mutex.Unlock()
		return
	}
	held := *live
	o.mutex.Unlock()

	item, found := o.index.itemFor(ctx, held.aliases, held.season, held.episode)
	if !found {
		o.logf("jellyfin holds no item for %s", described(held))
		o.sent(name, live, held.revision)
		return
	}
	at := o.now().UTC()
	if held.version != "" {
		at = progressclock.Time(held.version)
	}
	data := jellyfinUserDataUpdate{
		PlaybackPositionTicks: jellyfinTicks(held.position),
		LastPlayedDate:        at.Format(time.RFC3339Nano),
	}
	// A play sets the played state only when it crosses the finished line,
	// and never clears it. A replay starts below the line, and a write of
	// Played false would unmark a film the person already finished. Only a
	// cleared mark writes Played false.
	finished := watched(held.position, held.duration, held.credits)
	if finished {
		data.Played = &finished
	}
	state := "played left as it was"
	if finished {
		state = "played true"
	}
	done := true
	for _, person := range held.people {
		user, known := o.index.userFor(ctx, person)
		if !known {
			o.logf("jellyfin holds no user named %s", person)
			continue
		}
		wrote, err := o.writeOne(ctx, name, user, item, live, held, data)
		if err != nil {
			o.logf("could not write the progress of %s in jellyfin: %v", person, err)
			done = false
			continue
		}
		if wrote && held.final {
			o.logf("wrote the final position %s of %s to jellyfin for person %s: item %s, user %s, %s",
				positionText(held.position), described(held), person, item, user, state)
		}
	}

	if done {
		o.sent(name, live, held.revision)
	}
}

// A send can finish while the bus reader is handling a newer sample.
func (o *jellyfinOutbound) sent(name string, live *jellyfinPlay, revision uint64) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if live == o.plays[name] && live.revision == revision {
		live.pending = false
		if live.released {
			delete(o.plays, name)
		}
	}
}

func (o *jellyfinOutbound) writeOne(ctx context.Context, name, user, item string, live *jellyfinPlay, held jellyfinPlay, data jellyfinUserDataUpdate) (bool, error) {
	d := o.delivery(user, item)
	select {
	case d.send <- struct{}{}:
		defer func() { <-d.send }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	// A slow index lookup can let a final finish before this tick
	// even asks to send. A legacy report has no other ordering proof.
	o.mutex.Lock()
	stale := live != o.plays[name] || live.revision != held.revision || !live.pending
	o.mutex.Unlock()
	if stale || !d.pending(held.version) {
		return false, nil
	}
	if held.version != "" && d.checkedPlay != name {
		remote, err := o.api.userData(ctx, item, user)
		if err != nil {
			return false, err
		}
		if d.superseded(remote.LastPlayedDate, held.version) {
			d.confirm(held.version)
			return false, nil
		}
		if !d.pending(held.version) {
			return false, nil
		}
	}
	if err := d.post(ctx, o, user, item, held.version, held.position, data); err != nil {
		return false, err
	}
	if !held.final && held.version != "" {
		d.checkedPlay = name
	}
	return true, nil
}

// named is one Play as a line names it: by its work, where its audience has
// arrived. The name on the topic is minted from the title, so no line
// carries it.
func (o *jellyfinOutbound) named(name string) string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	held, standing := o.plays[name]
	if !standing {
		return "a Play with no audience yet"
	}
	return described(*held)
}

// described is a Play the role holds, named by its work.
func described(held jellyfinPlay) string {
	if len(held.aliases) == 0 {
		return "a Play with no audience yet"
	}
	return "the Play of " + workNamed(held.aliases, held.season, held.episode)
}

// positionText is a position in seconds in the H:MM:SS form the Play's
// status carries, so a line reads the way the Play does.
func positionText(seconds int) string {
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

// forget drops one Play. The operator clears a Play's topics once it releases
// the Play, and the clear is what says the join is over.
func (o *jellyfinOutbound) forget(name string) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if held := o.plays[name]; held != nil && held.final && held.pending && len(held.people) > 0 {
		held.released = true
		return
	}
	delete(o.plays, name)
}

// The Play one message belongs to, created on the first message of either
// topic. The caller holds the mutex.
func (o *jellyfinOutbound) entry(name string) *jellyfinPlay {
	held, standing := o.plays[name]
	if !standing {
		held = &jellyfinPlay{}
		o.plays[name] = held
	}
	return held
}

// One H:MM:SS value as seconds. A value of another shape records zero and
// leaves a line, the rule the progress role follows.
func (o *jellyfinOutbound) seconds(name, value string) int {
	seconds, ok := parsePosition(value)
	if !ok {
		o.logf("the position %q of %s reads as no time", value, o.named(name))
	}
	return seconds
}

func (o *jellyfinOutbound) logf(format string, args ...any) {
	if o.log == nil {
		return
	}
	fmt.Fprintf(o.log, "library.liken.sh: "+format+"\n", args...)
}

// The positions this role last wrote, one per user and item. A webhook that
// carries a position this role wrote a moment ago is that write coming back,
// and the drop is what keeps it out of the store.
// Each entry records the time of its write. So a pod holds only the writes
// it made within jellyfinEchoLife.
type jellyfinEchoes struct {
	mutex   sync.Mutex
	now     func() time.Time
	written map[string]jellyfinEcho
}

// One write this role made: the position it wrote, and when.
type jellyfinEcho struct {
	position int
	at       time.Time
}

// How near a written position an inbound position must be to read as the echo
// of it, in seconds.
const jellyfinEchoWindow = 1

// How long the role keeps a write to drop its echo. Jellyfin posts the
// event of a write at once. So a write older than this has no echo still
// to come, and the role drops its entry.
const jellyfinEchoLife = 5 * time.Minute

func newJellyfinEchoes(now func() time.Time) *jellyfinEchoes {
	return &jellyfinEchoes{now: now, written: map[string]jellyfinEcho{}}
}

func jellyfinEchoKey(user, item string) string {
	return user + "/" + item
}

// remember records one write and drops every write older than
// jellyfinEchoLife. So the map holds no entry for a Play that ended long
// ago.
func (e *jellyfinEchoes) remember(user, item string, position int) {
	at := e.now()
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for key, written := range e.written {
		if at.Sub(written.at) > jellyfinEchoLife {
			delete(e.written, key)
		}
	}
	e.written[jellyfinEchoKey(user, item)] = jellyfinEcho{position: position, at: at}
}

// Whether this user, item, and position is the last write of this role coming
// back.
func (e *jellyfinEchoes) echoed(user, item string, position int) bool {
	at := e.now()
	e.mutex.Lock()
	defer e.mutex.Unlock()
	written, held := e.written[jellyfinEchoKey(user, item)]
	if !held || at.Sub(written.at) > jellyfinEchoLife {
		return false
	}
	gap := written.position - position
	if gap < 0 {
		gap = -gap
	}
	return gap <= jellyfinEchoWindow
}
