package main

// What the keys write to a Song. An edit is a function of the spec, so it can be
// made again on a newer version when somebody else changed the Song at the same
// moment. The edits of one Song go out one after the other, in the order of the
// keys, and the loop of control never waits for them.
//
// Until the watch shows an edit, the reads here already have it, so the page
// doesn't jump back.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// songAttempt limits one request for a take.
	songAttempt = 5 * time.Second

	// The wait before the edit of a take is sent again. No event says that the
	// API server answers again.
	firstEditRetry = 250 * time.Millisecond
	maxEditRetry   = 5 * time.Second
)

// pendingEdit is a key's change of one Song.
type pendingEdit struct {
	id   int64
	song string
	// uid is empty when nobody knows it yet.
	uid string
	// change is nil for the edit that creates the Song.
	change func(*recording.SongSpec)
	// until is when the edit is of no use any more. It is zero for the edit of a
	// take, which is sent until it lands. The take's sound is saved, and only its
	// place would be lost.
	until time.Time
	// sent has the fields of the spec that the last request changed. It is nil
	// before the first one. unsure means that one of the requests had no answer,
	// so the API server can have carried it out.
	sent   specFields
	unsure bool
}

func (e *pendingEdit) ofTake() bool { return e.until.IsZero() }

func (e *pendingEdit) late() bool { return !e.ofTake() && !time.Now().Before(e.until) }

// songResult is what became of an edit.
type songResult struct {
	id   int64
	name string
	// song is what the API server answered, and nil after a failure.
	song *recording.Song
	// gone means that the Song doesn't exist.
	gone bool
	// complaint is what the screen says about a failure.
	complaint string
}

// writtenSong has what control knows about a Song beside the watch.
type writtenSong struct {
	edits   []*pendingEdit
	sending bool
	// created is the Song of an edit that creates it.
	created *recording.Song
	// written is the last answer of the API server, until the watch has it.
	written *recording.Song
	// trouble is why the edit of a take isn't in the Song yet.
	trouble string
}

type songWriter struct {
	ctx       context.Context
	running   *sync.WaitGroup
	client    *apiclient.Client
	namespace string
	changed   func()
	log       func(string)

	mu      sync.Mutex
	watched map[string]*recording.Song
	songs   map[string]*writtenSong
	results []songResult
}

func newSongWriter(ctx context.Context, running *sync.WaitGroup, client *apiclient.Client, namespace string, changed func(), log func(string)) *songWriter {
	return &songWriter{
		ctx: ctx, running: running, client: client, namespace: namespace, changed: changed, log: log,
		watched: map[string]*recording.Song{}, songs: map[string]*writtenSong{},
	}
}

// see takes what the watch shows. Don't call it while the watch is behind.
func (w *songWriter) see(songs []recording.Song) {
	w.mu.Lock()
	defer w.mu.Unlock()
	before := w.watched
	w.watched = map[string]*recording.Song{}
	for index := range songs {
		w.watched[songs[index].Metadata.Name] = &songs[index]
	}
	for name, held := range w.songs {
		if held.written == nil {
			continue
		}
		now, was := w.watched[name], before[name]
		switch {
		case now == nil && was != nil && was.Metadata.UID == held.written.Metadata.UID:
			// Somebody deleted it.
			held.written = nil
		case now != nil && (now.Metadata.UID != held.written.Metadata.UID || now.Metadata.Generation >= held.written.Metadata.Generation):
			held.written = nil
		}
		w.forgetDone(name)
	}
}

// forgetDone needs the lock, as every method below that says nothing else.
func (w *songWriter) forgetDone(name string) {
	if held := w.songs[name]; held != nil && !held.sending && len(held.edits) == 0 && held.written == nil {
		delete(w.songs, name)
	}
}

// create makes a new Song, and edits of it can follow at once. The zero time as
// until means that it has a take. It is also sent until it lands when a take
// waits for it.
func (w *songWriter) create(id int64, song recording.Song, until time.Time) {
	song.APIVersion, song.Kind = recording.APIVersion, recording.SongKind
	song.Metadata.Namespace = w.namespace
	w.mu.Lock()
	defer w.mu.Unlock()
	w.heldOf(song.Metadata.Name).created = &song
	w.add(&pendingEdit{id: id, song: song.Metadata.Name, until: until})
}

// edit changes a Song, or gives up at until. The zero time is for a take, which
// is sent until it lands. What the take needs, such as its layer, belongs in the
// same change. The uid keeps the change from another Song with the same name, and
// can be empty.
//
// change can run several times, and also on a spec that has the change already.
// So it says what is there afterwards, such as muted or not, and flips nothing.
// It must not keep the spec.
func (w *songWriter) edit(id int64, name, uid string, until time.Time, change func(*recording.SongSpec)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if base := w.base(name); uid == "" && base != nil {
		uid = base.Metadata.UID
	}
	w.add(&pendingEdit{id: id, song: name, uid: uid, until: until, change: change})
}

func (w *songWriter) heldOf(name string) *writtenSong {
	if w.songs[name] == nil {
		w.songs[name] = &writtenSong{}
	}
	return w.songs[name]
}

func (w *songWriter) add(edit *pendingEdit) {
	name := edit.song
	held := w.heldOf(name)
	held.edits = append(held.edits, edit)
	if !edit.ofTake() {
		time.AfterFunc(time.Until(edit.until), func() { w.expire(name) })
	}
	if !held.sending {
		held.sending = true
		w.running.Go(func() { w.send(name) })
	}
}

// song returns a Song with every edit that is on its way, or nil. The caller
// must not change it.
func (w *songWriter) song(name string) *recording.Song {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.edited(name)
}

// all returns every Song of the namespace in the same way, by name.
func (w *songWriter) all() []*recording.Song {
	w.mu.Lock()
	defer w.mu.Unlock()
	names := maps.Clone(w.watched)
	for name := range w.songs {
		names[name] = nil
	}
	list := []*recording.Song{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if song := w.edited(name); song != nil {
			list = append(list, song)
		}
	}
	return list
}

// take returns what became of the edits that ended since the last call, in the
// order in which they ended.
func (w *songWriter) take() []songResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	results := w.results
	w.results = nil
	return results
}

// trouble returns why the edit of a take isn't in the Song yet, and an empty
// text when none waits because of a failure.
func (w *songWriter) trouble(name string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if held := w.songs[name]; held != nil {
		return held.trouble
	}
	return ""
}

// base returns the newest version that control knows.
func (w *songWriter) base(name string) *recording.Song {
	if held := w.songs[name]; held != nil {
		if held.written != nil {
			return held.written
		}
		if held.created != nil {
			return held.created
		}
	}
	return w.watched[name]
}

func (w *songWriter) edited(name string) *recording.Song {
	base := w.base(name)
	held := w.songs[name]
	if base == nil || held == nil || len(held.edits) == 0 {
		return base
	}
	next := *base
	next.Spec = cloneSpec(base.Spec)
	for _, edit := range held.edits {
		// The watch can have the edit before its request has an answer.
		if edit.change != nil && !edit.sent.in(base.Spec) {
			edit.change(&next.Spec)
		}
	}
	return &next
}

func cloneSpec(spec recording.SongSpec) recording.SongSpec {
	var out recording.SongSpec
	body, _ := json.Marshal(spec)
	_ = json.Unmarshal(body, &out)
	return out
}

// specFields are fields of a spec as JSON. A nil value is a field that isn't
// there.
type specFields map[string]json.RawMessage

func fieldsOf(spec recording.SongSpec) specFields {
	fields := specFields{}
	body, _ := json.Marshal(spec)
	_ = json.Unmarshal(body, &fields)
	return fields
}

// in reports whether a spec has all of the fields as they were sent.
func (f specFields) in(spec recording.SongSpec) bool {
	if f == nil {
		return false
	}
	held := fieldsOf(spec)
	for name, value := range f {
		if !bytes.Equal(held[name], value) {
			return false
		}
	}
	return true
}

// changesOf returns the fields that an edit changes.
func (e *pendingEdit) changesOf(spec recording.SongSpec) specFields {
	next := cloneSpec(spec)
	e.change(&next)
	before, after := fieldsOf(spec), fieldsOf(next)
	changes := specFields{}
	for name, value := range after {
		if !bytes.Equal(before[name], value) {
			changes[name] = value
		}
	}
	for name := range before {
		if _, there := after[name]; !there {
			changes[name] = nil
		}
	}
	return changes
}

// expire gives up the edits that waited too long. The one that is under way has
// its own deadline.
func (w *songWriter) expire(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	held := w.songs[name]
	if held == nil {
		return
	}
	late := []*pendingEdit{}
	for index, edit := range held.edits {
		// The first one is the one that send has.
		if index > 0 && edit.late() {
			late = append(late, edit)
		}
	}
	held.edits = slices.DeleteFunc(held.edits, func(e *pendingEdit) bool { return slices.Contains(late, e) })
	if len(late) > 0 {
		w.end(late, songResult{complaint: noAnswer})
		w.changed()
	}
}

// noAnswer is what the screen says about a key press that changed nothing, when
// the same press can work a moment later. The log has the cause.
const noAnswer = "That didn't go through. Try again"

// end gives each edit the same result.
func (w *songWriter) end(edits []*pendingEdit, result songResult) {
	for _, edit := range edits {
		result.id, result.name = edit.id, edit.song
		w.results = append(w.results, result)
	}
}

// send sends the edits of one Song until there are none.
func (w *songWriter) send(name string) {
	delay := firstEditRetry
	for {
		w.mu.Lock()
		held := w.songs[name]
		if len(held.edits) == 0 {
			held.sending = false
			w.forgetDone(name)
			w.mu.Unlock()
			return
		}
		edit := held.edits[0]
		stays := held.stays()
		w.mu.Unlock()

		limit := songAttempt
		if !stays {
			limit = time.Until(edit.until)
		}
		// A request that is under way when control ends still arrives.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), limit)
		result := w.attempt(ctx, name, edit)
		cancel()
		if w.settle(name, edit, result) {
			delay = firstEditRetry
			continue
		}
		select {
		case <-w.ctx.Done():
			// The next control has no edits. A take keeps its beginning, which
			// was written when it began.
			w.log(fmt.Sprintf("control ends with changes of the Song %s that the API server doesn't have", name))
			return
		case <-time.After(w.pause(edit, delay)):
		}
		delay = min(2*delay, maxEditRetry)
	}
}

// stays reports whether the first edit is sent until it lands. The one that
// creates a Song is, when a take waits for that Song.
func (h *writtenSong) stays() bool {
	return h.edits[0].ofTake() || h.edits[0].change == nil && slices.ContainsFunc(h.edits, (*pendingEdit).ofTake)
}

// pause ends in time to give up an edit that has a limit.
func (w *songWriter) pause(edit *pendingEdit, delay time.Duration) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.songs[edit.song].stays() {
		return delay
	}
	return min(delay, max(time.Until(edit.until), 0))
}

// editResult is the end of one attempt. song is what the API server has now, or
// nil after a failure.
type editResult struct {
	song *recording.Song
	err  error
	// refused means that the API server said no, and gone that there is no such
	// Song.
	refused, gone bool
}

// settle takes the result of an attempt, and returns false when the same edit
// has to go out again.
func (w *songWriter) settle(name string, edit *pendingEdit, result editResult) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	defer w.changed()
	held := w.songs[name]
	stays := held.stays()
	switch {
	case result.err == nil:
		w.end(held.edits[:1], songResult{song: result.song})
		held.edits, held.created, held.trouble = held.edits[1:], nil, ""
		if seen := w.watched[name]; seen == nil || seen.Metadata.UID != result.song.Metadata.UID || seen.Metadata.Generation < result.song.Metadata.Generation {
			held.written = result.song
		}
		return true
	case result.gone || result.refused && edit.change == nil && !stays:
		// Every edit after it is for a Song that isn't there.
		w.log(fmt.Sprintf("changing the Song %s: %s", name, apiMessage(result.err)))
		complaint := complain(result.err)
		if result.gone {
			complaint = "This song was deleted"
		}
		w.end(held.edits, songResult{gone: result.gone, complaint: complaint})
		held.edits, held.created, held.written, held.trouble = nil, nil, nil, ""
		return true
	case stays:
		message := "Your take isn't in the song yet. Can't reach the cluster"
		if result.refused {
			message = "Your take couldn't be added to the song: " + apiMessage(result.err)
		}
		if held.trouble != message {
			held.trouble = message
			w.log(fmt.Sprintf("writing a take to the Song %s, which goes on until it works: %s", name, apiMessage(result.err)))
		}
		return false
	case result.refused || edit.late():
		w.log(fmt.Sprintf("changing the Song %s: %s", name, apiMessage(result.err)))
		complaint := noAnswer
		if result.refused {
			complaint = complain(result.err)
		}
		ended := held.edits[:1]
		if edit.change == nil {
			// There is no Song for the edits after it either.
			ended, held.created = held.edits, nil
		}
		w.end(ended, songResult{complaint: complaint})
		held.edits = held.edits[len(ended):]
		return true
	}
	return false
}

// attempt sends one edit. After a conflict it makes the edit again on the newer
// version, as often as ctx allows.
func (w *songWriter) attempt(ctx context.Context, name string, edit *pendingEdit) editResult {
	if edit.change == nil {
		return w.attemptCreate(ctx, name, edit)
	}
	w.mu.Lock()
	base := w.base(name)
	w.mu.Unlock()
	for {
		if base == nil || edit.unsure {
			fresh, result := w.read(ctx, name)
			if fresh == nil {
				return result
			}
			base = fresh
			if edit.sent.in(base.Spec) {
				// Only the answer got lost.
				return editResult{song: base}
			}
		}
		if edit.uid != "" && base.Metadata.UID != edit.uid {
			return editResult{err: apiclient.ErrNotFound, gone: true}
		}
		changes := edit.changesOf(base.Spec)
		if len(changes) == 0 {
			return editResult{song: base}
		}
		w.mu.Lock()
		edit.sent = changes
		w.mu.Unlock()
		written, status, err := w.patch(ctx, base, changes)
		switch {
		case err == nil:
			return editResult{song: written}
		case errors.Is(err, apiclient.ErrConflict):
			base = nil
		case errors.Is(err, apiclient.ErrNotFound):
			return editResult{err: err, gone: true}
		case refuses(status) && status != http.StatusTooManyRequests:
			return editResult{err: err, refused: true}
		default:
			edit.unsure = true
			return editResult{err: err}
		}
	}
}

// patch replaces the changed fields of the spec. A field that this program
// doesn't know stays as it is. The API server refuses the patch when the Song
// isn't at the version of base any more.
func (w *songWriter) patch(ctx context.Context, base *recording.Song, changes specFields) (*recording.Song, int, error) {
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": base.Metadata.ResourceVersion}, "spec": changes})
	if err != nil {
		return nil, 0, err
	}
	status := 0
	var written recording.Song
	err = w.client.WithContext(ctx).WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		Request(http.MethodPatch, recording.SongPath(w.namespace, base.Metadata.Name)+"?fieldManager="+partsFieldManager, "application/merge-patch+json", body, &written)
	return &written, status, withoutNames(status, err)
}

// read returns the Song as the API server has it, or a result that ends the
// attempt.
func (w *songWriter) read(ctx context.Context, name string) (*recording.Song, editResult) {
	var fresh recording.Song
	status := 0
	err := w.client.WithContext(ctx).WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		RequestJSON(http.MethodGet, recording.SongPath(w.namespace, name), nil, &fresh)
	err = withoutNames(status, err)
	if err != nil {
		return nil, editResult{err: err, gone: errors.Is(err, apiclient.ErrNotFound)}
	}
	return &fresh, editResult{}
}

func (w *songWriter) attemptCreate(ctx context.Context, name string, edit *pendingEdit) editResult {
	w.mu.Lock()
	wanted := *w.songs[name].created
	w.mu.Unlock()
	body, err := json.Marshal(wanted)
	if err != nil {
		return editResult{err: err, refused: true}
	}
	var written recording.Song
	status := 0
	err = w.client.WithContext(ctx).WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		RequestJSON(http.MethodPost, recording.SongsIn(w.namespace)+"?fieldManager="+partsFieldManager, body, &written)
	err = withoutNames(status, err)
	switch {
	case err == nil:
		return editResult{song: &written}
	case errors.Is(err, apiclient.ErrConflict) && edit.unsure:
		// The name has the time of the key, so this is the Song of the request
		// whose answer got lost.
		fresh, result := w.read(ctx, name)
		if fresh != nil {
			return editResult{song: fresh}
		}
		result.gone = false
		return result
	case errors.Is(err, apiclient.ErrConflict):
		return editResult{err: &refusedCreate{"Song " + name, errors.New("another Song has that name")}, refused: true}
	case err != nil && refuses(status):
		return editResult{err: &refusedCreate{"Song " + name, err}, refused: true}
	}
	edit.unsure = true
	return editResult{err: err}
}
