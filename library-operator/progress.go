package main

// The progress role is the container beside the standing progress
// agent. It is the one process in the namespace that writes the
// progress store: it subscribes to each Play's position and audience,
// writes the rows, and publishes what it recorded.
//
// It holds no Kubernetes credential and it answers on no port. The
// operator is the only API client, so everything the role learns about
// a Play arrives on the bus, on the topics progressbus.go names, and
// everything the operator learns back goes out the same way.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// The argument that selects this role, the way reportMode selects the
// reporter. The operator writes it over the image's entrypoint.
const progressMode = "progress"

// progressWriteTimeout bounds one message's writes and reads, so an
// agent that stops answering cannot hold the bus reader forever.
const progressWriteTimeout = 30 * time.Second

// How long the role holds the bus open after it publishes the closing
// offline, so the writer goroutine sends it before the process exits.
const progressFlushGrace = 500 * time.Millisecond

// One progress role: the namespace it records, the two topic trees it
// reads, the store it writes, and the bus it publishes on.
type progress struct {
	attempts          map[string]playbackAttempt
	waiting           map[string]map[playbackAttempt]mediaPlayStatus
	namespace         string
	topicBase         string
	mediaBase         string
	availabilityTopic string
	store             *progressStore
	bus               *Bus
	log               io.Writer
	// copies is how many durable copies the progress store has. A store of
	// one copy has no peer that keeps a row, so the role clears a mark
	// without waiting for one.
	copies int

	// heldMessages names each mark and each recommendation the role keeps
	// while no peer is alive, so it logs each one once.
	heldMutex    sync.Mutex
	heldMessages map[string]bool

	// The rows of every table of this copy, which the screens compare their
	// own copies with.
	totals *copyTotals

	// The Database that has the store, and nil for the store in Corrosion
	// (progressdatabase.go). recording is false while the recorder waits for the
	// rows, and it then takes no message and is not online.
	database  *progressDatabase
	recording atomic.Bool
}

// progressCopiesVariable names how many durable copies the progress store
// has, which the operator sets on the progress role.
const progressCopiesVariable = "LIBRARY_PROGRESS_COPIES"

// runProgress is the role's whole program: read the environment,
// record until the kubelet stops the container, and mark the role
// offline on the way out.
func runProgress() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	role := newProgress(os.Stdout)
	if role.database != nil {
		role.serveDatabase(stopped)
		return
	}
	role.subscribe()
	role.serve(stopped)
}

// newProgress reads the namespace, the two topic trees, the broker, and
// the agent's address out of the container's environment, the only
// place a pod with no API credential learns them.
func newProgress(log io.Writer) *progress {
	namespace := os.Getenv(libraryNamespaceVariable)
	base := os.Getenv(topicBaseVariable)
	if base == "" {
		base = defaultTopicBase
	}
	api := progressAPIOf(os.Getenv(progressAPIVariable))

	role := newProgressOn(namespace, base, mediaTopicBaseOf(os.Getenv(mediaTopicBaseVariable)),
		// No client timeout, because every request bounds itself with a
		// context instead.
		newProgressStore(api, defaultProgressClient()), log)
	// A missing or unreadable count is a store of one copy, which clears
	// each mark when its retention runs out.
	role.copies, _ = strconv.Atoi(os.Getenv(progressCopiesVariable))
	if role.database = newProgressDatabase(); role.database != nil {
		role.recording.Store(false)
		fmt.Fprintf(log, "library.liken.sh: recording the progress of %s to the Database %s\n", namespace, role.database.name)
	} else {
		fmt.Fprintf(log, "library.liken.sh: recording the progress of %s to %s\n", namespace, api)
	}

	role.totals.verdict = os.Getenv(catchupReadyVariable)

	role.bus = newBus(os.Getenv(busAddressVariable), busClientID(progressMode, namespace, os.Getenv(catalogNameVariable)),
		&busWill{Topic: role.availabilityTopic, Payload: []byte(availabilityOffline), Retained: true},
		role.onConnect, role.onMessage)
	return role
}

// newProgressOn builds the role around a store a caller already has, so
// a test drives the whole handler with no environment and no pod.
func newProgressOn(namespace, base, mediaBase string, store *progressStore, log io.Writer) *progress {
	role := &progress{
		attempts: map[string]playbackAttempt{}, waiting: map[string]map[playbackAttempt]mediaPlayStatus{},
		namespace:         namespace,
		topicBase:         base,
		mediaBase:         mediaBase,
		availabilityTopic: progressAvailabilityTopic(base, namespace),
		store:             store,
		log:               log,
		heldMessages:      map[string]bool{},
	}
	role.recording.Store(true)
	role.totals = &copyTotals{
		topic:         progressTotalsTopic(base, namespace),
		tables:        progressTables,
		agent:         &Catalog{copy: store.copy},
		verdictClient: &http.Client{Timeout: verdictReadTimeout},
		publish: func(ctx context.Context, topic string, payload []byte, retained bool) error {
			return role.bus.PublishWait(ctx, topic, payload, retained)
		},
		logf:    role.logf,
		changed: make(chan struct{}, 1),
	}
	return role
}

// Subscribe names every topic the role records from. The Bus remembers
// each filter and sends it again on every reconnect, so a broker that
// restarts delivers the retained messages back.
func (p *progress) subscribe() {
	p.bus.Subscribe(mediaPlayStatusFilter(p.mediaBase, p.namespace))
	p.bus.Subscribe(mediaPlayAvailabilityFilter(p.mediaBase, p.namespace))
	p.bus.Subscribe(playAudienceFilter(p.topicBase, p.namespace))
	p.bus.Subscribe(playFinalFilter(p.topicBase, p.namespace))
	// The outside plays are the jellyfin role's, on the same tree, and
	// one namespace's role records only its own.
	p.bus.Subscribe(playOutsideFilter(p.topicBase, p.namespace))
	// The marks are the media browser's, on the same tree.
	p.bus.Subscribe(playMarkFilter(p.topicBase, p.namespace))
	// The recommendations are the media browser's too, on a tree of their
	// own, because one names no Play.
	p.bus.Subscribe(recommendationFilter(p.topicBase, p.namespace))
	// A Person is cluster-scoped, so every namespace's role answers
	// every forget request.
	p.bus.Subscribe(personForgetFilter(p.topicBase))
}

// Serve holds the bus open until the context ends, then marks this role
// offline and returns. The bus runs on a context of its own, so the
// closing publish has a live connection to go out on.
func (p *progress) serve(stopped context.Context) {
	defer p.runBus()()
	p.record(stopped)
}

// runBus answers the function that closes the bus.
func (p *progress) runBus() func() {
	running, stopBus := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.bus.Run(running)
	}()
	return func() {
		p.bus.Publish(p.availabilityTopic, []byte(availabilityOffline), true)
		time.Sleep(progressFlushGrace)
		stopBus()
		<-done
	}
}

// record counts the rows of the store until the context ends, while the bus
// brings the messages.
func (p *progress) record(stopped context.Context) {
	var totals sync.WaitGroup
	for _, table := range progressTables {
		totals.Go(func() {
			followTableChanges(stopped, p.totals.agent, table, p.totals.changed, p.logf)
		})
	}
	totals.Go(func() { p.totals.run(stopped) })

	<-stopped.Done()
	totals.Wait()
}

// onConnect marks the role online the moment a session connects,
// because a broker that restarts drops its retained messages. It
// republishes the totals too, which come from the store. Every other
// message the role publishes is derived from a message the broker holds
// retained, and the resubscribe delivers those back.
func (p *progress) onConnect(bus *Bus) {
	if p.database != nil {
		p.database.republish(bus, progressStoreTopic(p.topicBase, p.namespace))
	}
	if !p.recording.Load() {
		return
	}
	bus.Publish(p.availabilityTopic, []byte(availabilityOnline), true)
	p.totals.republish(bus)
}

// onMessage records one message. It runs on the bus reader's goroutine,
// so each write bounds itself with a context: a store that stops
// answering costs the role its reads for that long and never its
// connection.
func (p *progress) onMessage(topic string, payload []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), progressWriteTimeout)
	defer cancel()

	if namespace, play, kind, ok := parsePlayTopic(p.mediaBase, topic); ok {
		// The availability of a playback pod ends no Play. The operator
		// reads the Play's last status off the API and publishes the
		// final, which is what closes the row.
		if kind == mediaStatusKind && namespace == p.namespace {
			p.recordStatus(ctx, play, payload)
		}
		return
	}
	if namespace, play, kind, ok := parsePlayTopic(p.topicBase, topic); ok && namespace == p.namespace {
		switch kind {
		case playAudienceKind:
			p.recordAudience(ctx, play, payload)
		case playOutsideKind:
			p.recordOutside(ctx, play, payload)
		case playMarkKind:
			p.recordMark(ctx, play, payload)
		case playFinalKind:
			p.recordFinal(ctx, play, payload)
		}
		return
	}
	if namespace, name, ok := parseRecommendationTopic(p.topicBase, topic); ok && namespace == p.namespace {
		p.recordRecommendation(ctx, name, payload)
		return
	}
	if person, kind, _, ok := parsePersonTopic(p.topicBase, topic); ok && kind == personForgetKind {
		p.forget(ctx, person, payload)
	}
}

// mediaPlayStatus is the report media-operator's playback sidecar
// publishes for one Play. Only the assigned pod can advance its position.
type mediaPlayStatus struct {
	PositionVersion string `json:"positionVersion,omitempty"`
	PlayUID         string `json:"playUID,omitempty"`
	Attempt         int64  `json:"attempt,omitempty"`
	Pod             string `json:"pod,omitempty"`
	Item            int    `json:"item"`
	Position        string `json:"position"`
	Duration        string `json:"duration"`
}

// recordStatus writes where one Play reached and publishes what it
// wrote. An empty payload is a cleared topic, and it leaves the rows
// alone, because the rows are the history.
//
// An older sidecar can report after the final. Never reopen an ended
// row. Only a newer observation from the same attempt can correct it.
func (p *progress) recordStatus(ctx context.Context, play string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	status := mediaPlayStatus{}
	if err := json.Unmarshal(payload, &status); err != nil {
		p.logf("the status of %s reads as no report: %v", playNamed(p.namespace, play), err)
		return
	}
	if status.PositionVersion == "" && status.Attempt > 0 {
		return
	}
	if status.PositionVersion != "" {
		if _, ok := parsePosition(status.Position); !ok || status.Position == "" || !progressclock.Acceptable(status.PositionVersion, time.Now()) || !p.acceptReport(play, status) {
			return
		}
	}
	p.saveReport(ctx, play, status)
}

func (p *progress) saveReport(ctx context.Context, play string, status mediaPlayStatus) {
	position := p.seconds(play, status.Position)
	duration := p.seconds(play, status.Duration)

	if status.PositionVersion != "" {
		if err := p.saveVersioned(ctx, play, status, position, duration); err != nil {
			p.logf("could not save the position of %s: %v", playNamed(p.namespace, play), err)
		}
		return
	}
	wrote, err := p.store.recordPosition(ctx, play, status.Item, position, duration, time.Now().UTC())
	if err != nil {
		p.logf("could not record the position of %s: %v", playNamed(p.namespace, play), err)
		return
	}
	if !wrote {
		return
	}
	p.publishRecorded(play, playRecorded{Item: status.Item, Position: formatPosition(position)})
}

// recordAudience writes what the operator knows about a Play. An empty
// payload is the clear the operator publishes once it has released the
// Play, and the rows stay as the history of it.
func (p *progress) recordAudience(ctx context.Context, play string, payload []byte) {
	if len(payload) == 0 {
		delete(p.waiting, play)
		delete(p.attempts, play)
		return
	}
	audience := playAudience{}
	if err := json.Unmarshal(payload, &audience); err != nil {
		p.logf("the audience of %s reads as no audience: %v", playNamed(p.namespace, play), err)
		return
	}

	if current := p.attempts[play]; current.playUID == audience.PlayUID && current.number > audience.Attempt {
		return
	}
	if err := p.store.recordAudience(ctx, play, audience, time.Now().UTC()); err != nil {
		p.logf("could not record the audience of %s: %v", playNamed(p.namespace, play), err)
		return
	}
	p.confirmAttempt(ctx, play, audience)
}

// recordOutside writes one play that ran outside this cluster, whole, from
// the one message that carries it.
// It publishes nothing back, because no Play resource holds this row.
func (p *progress) recordOutside(ctx context.Context, play string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	outside := outsidePlay{}
	if err := json.Unmarshal(payload, &outside); err != nil {
		p.logf("the outside play of %s reads as no play: %v", playNamed(p.namespace, play), err)
		return
	}

	if err := p.store.recordOutside(ctx, play, outside); err != nil {
		p.logf("could not record the outside play of %s: %v", playNamed(p.namespace, play), err)
	}
}

// recordFinal writes the last status of a Play and publishes the ended
// mark. The operator holds the Play's finalizer until it reads that
// mark, so this write is what lets the Play be deleted.
func (p *progress) recordFinal(ctx context.Context, play string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	final := playFinal{}
	if err := json.Unmarshal(payload, &final); err != nil {
		p.logf("the final status of %s reads as no status: %v", playNamed(p.namespace, play), err)
		return
	}
	position := p.seconds(play, final.Position)
	duration := p.seconds(play, final.Duration)

	made, statements, err := p.store.recordFinal(ctx, play, final, position, duration, time.Now().UTC())
	if err != nil {
		p.logf("could not record the final status of %s: %v", playNamed(p.namespace, play), err)
		return
	}
	p.acknowledge(ctx, play, made, statements)
}

// forget takes one person out of this namespace's store and answers
// that they are gone. An empty request is the operator's clear, and the
// role clears its own answer with it.
func (p *progress) forget(ctx context.Context, person string, payload []byte) {
	topic := personForgottenTopic(p.topicBase, person, p.namespace)
	if len(payload) == 0 {
		p.answer(topic, nil)
		return
	}
	if err := p.store.forgetPerson(ctx, person); err != nil {
		p.logf("could not forget %s: %v", person, err)
		return
	}
	answer, _ := json.Marshal(map[string]string{"at": time.Now().UTC().Format(time.RFC3339)})
	p.answer(topic, answer)
}

// How long one answer waits for room in the bus's write queue.
const progressAnswerWait = 10 * time.Second

// answer publishes one retained message that the role publishes once: a
// recorded mark, a forgotten answer, or the clear of a topic. The role
// reads the messages of many Plays in one burst when it subscribes, and
// it answers each one, so the answers can outrun the bus's write queue.
// The operator holds a Play's finalizer until it reads the recorded mark
// and a Person's until it reads the forgotten answer, and nothing
// publishes a dropped answer again while the session lasts. So the
// answer waits for room in the queue.
//
// An answer that the bus still does not take leaves a line in the pod
// log. The message it answers stays retained on the broker, and the
// role's next subscribe delivers it again.
func (p *progress) answer(topic string, payload []byte) {
	ctx, done := context.WithTimeout(context.Background(), progressAnswerWait)
	defer done()
	if err := p.bus.PublishWait(ctx, topic, payload, true); err != nil {
		p.logf("could not publish on %s: %v", topic, err)
	}
}

// publishRecorded says what the role wrote last for one Play, retained,
// so the operator reads it back after a restart of either side. The
// position is written back from the seconds the store holds, so the
// message and the row never say different things.
func (p *progress) publishRecorded(play string, recorded playRecorded) {
	recorded.At = time.Now().UTC().Format(time.RFC3339)
	payload, _ := json.Marshal(recorded)
	p.answer(playRecordedTopic(p.topicBase, p.namespace, play), payload)
}

// seconds reads one H:MM:SS value as seconds. A value it cannot read
// records zero and leaves a line in the pod log, because a report of a
// shape nobody expected must not stop the rest of the message.
func (p *progress) seconds(play, value string) int {
	seconds, ok := parsePosition(value)
	if !ok {
		p.logf("the position %q of %s reads as no time", value, playNamed(p.namespace, play))
	}
	return seconds
}

// logf writes one line under the shared prefix, or nothing when the
// role was built without a log.
func (p *progress) logf(format string, args ...any) {
	if p.log == nil {
		return
	}
	fmt.Fprintf(p.log, "library.liken.sh: "+format+"\n", args...)
}
