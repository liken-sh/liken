package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// sessionStart is the time of the first press, which gives the Recording
// the name of the examples in screen/testdata.
var sessionStart = time.Date(2026, 12, 22, 0, 15, 2, 0, time.UTC)

const (
	pressedName = "practice-2026-12-21-191502"
	pressedKey  = namespace + "/" + pressedName
	testLevels  = `{"peaks":[-12.5,-31.2,-30.8,-144.5]}`
)

func wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// room is a world whose Recorder has a screen, with control running in its
// pod.
type room struct {
	*world
	*fakeKeyboard
	// network carries what control sends to the API server.
	network *fakeNetwork
	// mixers carries what control asks a mixer.
	mixers *behringertest.Network
	// screen sends a request to control as the other container does.
	screen *http.Client
	// endControl ends the program, and returns when it is gone.
	endControl func()

	mu    sync.Mutex
	lines []string
	// logs has the lines of control's log.
	logs []string
}

// newRoom starts the operator and control at five seconds before
// sessionStart.
func newRoom(t *testing.T, changes ...func(*world)) *room {
	t.Helper()
	time.Sleep(time.Until(sessionStart.Add(-5 * second)))
	r := &room{world: newWorld(t), fakeKeyboard: &fakeKeyboard{}, mixers: &behringertest.Network{}}
	r.network = &fakeNetwork{server: r.api.server}
	r.api.put(recordersKind, practice(func(p *recording.Recorder) { p.Spec.Screen = nil }))
	for _, change := range changes {
		change(r.world)
	}
	r.run(t)
	r.startControl(t)
	wait(time.Until(sessionStart))
	return r
}

func (r *room) startControl(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	config := r.api.server.Config()
	config.Transport = r.network
	watcher, err := informer.ForConfig(config)
	if err != nil {
		t.Fatalf("building the watch client: %v", err)
	}
	c := newControl(apiclient.New(apiservertest.Host, &http.Client{Transport: r.network}, ""), r.recorders, r.open, namespace, recorderName, func(line string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.logs = append(r.logs, line)
	})
	c.dial = r.mixers.Dial
	listener := newPipeListener()
	var running sync.WaitGroup
	running.Go(func() { c.run(ctx, watcher) })
	running.Go(func() { _ = c.serve(ctx, listener) })
	client := &http.Client{Transport: &http.Transport{DialContext: listener.dial, DisableKeepAlives: true}}
	r.screen = client
	running.Go(func() { r.watchScreen(ctx, client) })
	r.endControl = func() {
		cancel()
		running.Wait()
	}
	t.Cleanup(r.endControl)
	synctest.Wait()
}

func (r *room) watchScreen(ctx context.Context, client *http.Client) {
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://screen/screen", nil)
	response, err := client.Do(request)
	if err != nil {
		return
	}
	defer func() { _ = response.Body.Close() }()
	lines := bufio.NewScanner(response.Body)
	for lines.Scan() {
		r.mu.Lock()
		r.lines = append(r.lines, lines.Text())
		r.mu.Unlock()
	}
}

// line returns the last line of GET /screen.
func (r *room) line(t *testing.T) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == 0 {
		t.Fatal("GET /screen sent nothing")
	}
	return r.lines[len(r.lines)-1]
}

func (r *room) picture(t *testing.T) picture {
	t.Helper()
	var p picture
	if err := json.Unmarshal([]byte(r.line(t)), &p); err != nil {
		t.Fatalf("decoding the picture: %v", err)
	}
	return p
}

func (r *room) expectPicture(t *testing.T, state string, words ...string) {
	t.Helper()
	got := r.picture(t)
	if got.State != state {
		t.Errorf("the screen shows %s with the message %q, want %s", got.State, got.Message, state)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
}

// startSession presses the key and lets the recorder save audio.
func (r *room) startSession() {
	r.tap()
	wait(second)
	r.saves(83.4)
}

// saves makes the recorder say that it has saved some seconds of audio.
func (r *room) saves(seconds float64) {
	r.recorders.change(func() {
		r.recorders.levels = testLevels
		r.recorders.current = stateLine(map[string]any{"capturing": true, "frames": int(seconds * 48000)})
	})
	wait(second / 2)
}

// stateLine returns a line of GET /state of a session that has audio.
func stateLine(changes map[string]any) string {
	line := map[string]any{"capturing": false, "startedAt": sessionStart, "frames": 4003200, "sampleRate": 48000, "gaps": 0, "gapFrames": 0}
	for field, value := range changes {
		line[field] = value
	}
	body, _ := json.Marshal(line)
	return string(body)
}

// recordings returns how many Recordings were created, and how many of
// them are armed.
func (r *room) recordings() (created, armed int) {
	r.api.mu.Lock()
	defer r.api.mu.Unlock()
	for _, each := range r.api.objects[recordingsKind] {
		created++
		if on, _ := each["spec"].(object)["armed"].(bool); on {
			armed++
		}
	}
	return created, armed
}

func (r *room) expectRecordings(t *testing.T, created, armed int) {
	t.Helper()
	gotCreated, gotArmed := r.recordings()
	if gotCreated != created || gotArmed != armed {
		t.Errorf("there are %d Recordings and %d are armed, want %d and %d", gotCreated, gotArmed, created, armed)
	}
}

func TestAPressStartsASession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		got := stored[recording.Recording](t, r.api, recordingsKind, pressedKey).Spec
		wanted := practice()
		want := wanted.NewRecording("").Spec
		if clone(got)["maxDuration"] != "12h" || got.Studio != want.Studio || got.Outbox != want.Outbox || got.Archive != want.Archive || got.TimeZone != want.TimeZone {
			t.Errorf("the Recording is %+v, want the settings of the Recorder", got)
		}
		r.expectPicture(t, stateStarting)
	})
}

// A session belongs to whoever is in the room, so the press ends the one on
// the screen, whoever created it.
func TestAPressInEachState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, state string
		before      func(*room)
		created     int
		armed       int
	}{
		{"starting", stateStarting, func(r *room) { r.tap(); wait(2 * second) }, 1, 0},
		{"recording", stateRecording, (*room).startSession, 1, 0},
		{"interrupted", stateInterrupted, func(r *room) {
			r.startSession()
			r.recorders.sayText(stateLine(map[string]any{"reason": "SignalLost", "message": "No audio has arrived"}))
			wait(second)
		}, 1, 0},
		{"a session that somebody else created", stateRecording, func(r *room) {
			r.api.put(recordingsKind, tuesdayPractice())
			wait(second)
			r.saves(1)
		}, 1, 0},
		{"stopping", stateStopping, func(r *room) {
			r.cluster.lingers[pressedKey+"-recorder"] = true
			r.startSession()
			r.tap()
			wait(2 * second)
		}, 1, 0},
		{"recording, although the Studio isn't ready", stateRecording, func(r *room) {
			r.startSession()
			r.api.put(studiosKind, practiceRoom(mixerOff))
			wait(second)
		}, 1, 0},
		{"unknown, because the recorder is away", stateUnknown, func(r *room) {
			r.startSession()
			r.recorders.setDown(true)
			wait(capturingContact + second)
		}, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t)
				c.before(r)
				r.expectPicture(t, c.state)
				r.tap()
				wait(second)
				r.expectRecordings(t, c.created, c.armed)
			})
		})
	}
}

// Nobody wants a session that starts and ends with one movement of the
// hand, or two sessions.
func TestADoublePressIsOnePress(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		gap  time.Duration
		// armed is how many Recordings are active after the second press.
		armed int
	}{
		{"at once", 0, 1},
		{"a double press", 200 * time.Millisecond, 1},
		{"two decisions", 3 * second, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t)
				r.tap()
				wait(c.gap)
				r.tap()
				wait(second)
				r.expectRecordings(t, 1, c.armed)
			})
		})
	}
}

// While the watch hasn't shown the result of a press, a second press can't
// know what it would do.
func TestAPressWaitsForTheResultOfTheLast(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.freeze(true)
		r.tap()
		wait(pressLimit / 2)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		wait(pressLimit)
		r.expectPicture(t, stateUnknown)
		r.api.freeze(false)
		wait(2 * second)
		r.expectPicture(t, stateStarting)
	})
}

// A person who sees the red border stay presses again, and must not start
// another session with that.
func TestASecondPressToStopStartsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.api.freeze(true)
		r.tap()
		wait(2 * second)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 0)
	})
}

// A watch that never delivers must not lock the key. The next press reads
// the API server itself, and the session that the screen never showed is
// what that press wanted.
func TestTheKeyWorksAgainWithoutTheWatch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.freeze(true)
		r.tap()
		wait(pressLimit + second)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		r.api.freeze(false)
		wait(2 * second)
		r.expectPicture(t, stateStarting)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 0)
	})
}

func TestAPressWhileTheAPIServerIsAwayIsNeverSentLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.server.SetDown(true)
		wait(2 * second)
		r.expectPicture(t, stateUnknown, messageNoAPIServer)
		r.tap()
		wait(pressTimeout)
		r.expectPicture(t, stateUnknown, "That didn't go through")
		r.api.server.SetDown(false)
		wait(2 * time.Minute)
		r.expectRecordings(t, 0, 0)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
	})
}

// The API server can carry out a request whose answer gets lost.
func TestALostAnswerDoesntStartASecondSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.change(func(a *fakeAPI) { a.mute, a.frozen = true, true })
		r.tap()
		wait(pressTimeout + second)
		r.expectPicture(t, stateReady, "That didn't go through")
		r.api.change(func(a *fakeAPI) { a.mute = false })
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		r.api.freeze(false)
		wait(2 * second)
		r.expectPicture(t, stateStarting)
		if got := r.picture(t).Message; got != "" {
			t.Errorf("the message is %q, want none once the session is there", got)
		}
	})
}

// The session ended although the answer got lost, and the watch shows that.
// Somebody who is still told to press again would start a new session.
func TestAStopWhoseAnswerGotLost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.network.loseAnswers(true)
		r.tap()
		wait(pressTimeout + second)
		r.expectRecordings(t, 1, 0)
		r.expectPicture(t, stateReady)
		if got := r.picture(t).Message; got != "" {
			t.Errorf("the message is %q, want none once the session has ended", got)
		}
	})
}

// Here the watch is behind too, so the person sees the session go on and is
// told to press again. That press wants the end that has happened already.
func TestASecondPressAfterALostStopStartsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.network.loseAnswers(true)
		r.api.freeze(true)
		r.tap()
		wait(pressTimeout + second)
		if got := r.picture(t).Message; !strings.Contains(got, "Try again") {
			t.Errorf("the message is %q, want it to ask for another press", got)
		}
		r.network.loseAnswers(false)
		// The freeze stops the operator of this test too, so the test ends the
		// session in its place.
		r.api.edit(recordingsKind, pressedKey, func(o object) {
			status := o["status"].(object)
			status["endedAt"] = time.Now().UTC().Format(time.RFC3339)
			delete(status, "recorderAddress")
		})
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 0)
		r.api.freeze(false)
		wait(10 * second)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(second)
		r.expectRecordings(t, 2, 1)
	})
}

// A request that never arrived leaves the session as it is, and the next
// press ends it.
func TestAStopThatNeverArrivedCanBeRepeated(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.network.fail(context.DeadlineExceeded)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		r.network.fail(nil)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 0)
	})
}

// The watch can be behind although it looks healthy. The key must not
// create a session that waits for the one that nobody sees here, because it
// would start by itself when the other one ends.
func TestAPressWhileASessionIsUnseenStartsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.freeze(true)
		r.api.put(recordingsKind, tuesdayPractice())
		wait(second)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
		r.expectPicture(t, stateUnknown)
		r.api.freeze(false)
		wait(2 * second)
		r.expectPicture(t, stateStarting)
	})
}

// Without the operator, nothing records and nothing reports why.
func TestASessionThatNobodyPicksUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.stop()
		r.tap()
		wait(second)
		if got := r.picture(t).Message; got != "" {
			t.Errorf("the message is %q, want none at first", got)
		}
		wait(patience)
		r.expectPicture(t, stateStarting, "Waiting for the recording to start")
	})
}

func TestARefusedPressIsExplained(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.change(func(a *fakeAPI) { a.overQuota[recordingsKind] = true })
		r.tap()
		wait(second)
		r.expectPicture(t, stateReady, "That didn't work", "exceeded quota")
		wait(complaintTime)
		if got := r.picture(t).Message; got != "" {
			t.Errorf("the message is %q, want it gone after %s", got, complaintTime)
		}
	})
}

// A Recording without a Studio would wait, and start by itself when
// somebody fixes the Studio.
func TestAPressThatCantStartASessionCreatesNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*world)
		words string
	}{
		{"no Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, "no Studio named practice-room"},
		{"no Studio kind", func(w *world) { w.api.change(func(a *fakeAPI) { a.missing[studiosKind] = true }) }, "no Studio kind"},
		{"a channel that the Studio doesn't have", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"include": []any{"cowbell"}} })
		}, "cowbell"},
		{"a time zone that doesn't exist", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["timeZone"] = "Mars/Olympus" })
		}, "Mars/Olympus"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, c.act)
				r.expectNoStart(t, c.words)
				r.tap()
				wait(second)
				r.expectRecordings(t, 0, 0)
			})
		})
	}
}

// mixerOff changes a Studio as studio-operator does while the mixer is off.
func mixerOff(s *studio.Studio) {
	s.Status.Conditions[0].Status, s.Status.Conditions[0].Reason = "False", "SourceNotReady"
	s.Status.Conditions[0].Message = fmt.Sprintf("rack: The Source %q isn't ready: no PipeWire node", sourceName)
}

// A Recording that waits for the mixer would start by itself when somebody
// turns it on, days later and for another reason.
func TestAPressWhileTheMixerIsOffStartsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) })
		r.expectNoStart(t, "Turn the mixer on")
		r.tap()
		wait(second)
		r.expectRecordings(t, 0, 0)
		r.expectNoStart(t, "Turn the mixer on")

		r.api.put(studiosKind, practiceRoom())
		wait(time.Hour)
		r.expectRecordings(t, 0, 0)
		if got := r.picture(t); got.State != stateReady || got.Message != "" || len(got.Tracks) != 4 {
			t.Errorf("the screen shows %s with the message %q and the tracks %+v, want Ready with four tracks", got.State, got.Message, got.Tracks)
		}
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 1)
	})
}

// expectNoStart checks that the screen says why the key can't start a
// session. A line without tracks is how the other program knows that it has
// to leave out the hint about the key.
func (r *room) expectNoStart(t *testing.T, words ...string) {
	t.Helper()
	r.expectPicture(t, stateReady, append(words, messageNoStart)...)
	if got := r.picture(t).Tracks; len(got) != 0 {
		t.Errorf("the tracks are %+v, want none", got)
	}
}

// The watch can be behind, and the press then finds out more than the
// screen shows.
func TestAPressThatFindsTheMixerOffSaysSo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.api.freeze(true)
		r.api.put(studiosKind, practiceRoom(mixerOff))
		wait(second)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(second)
		r.expectRecordings(t, 0, 0)
		r.expectNoStart(t, "Turn the mixer on")

		// The mixer is on again before the complaint has had its time.
		r.api.freeze(false)
		wait(2 * second)
		r.expectNoStart(t, "Turn the mixer on")
		r.api.put(studiosKind, practiceRoom())
		wait(second)
		if got := r.picture(t); got.Message != "" || len(got.Tracks) != 4 {
			t.Errorf("the message is %q and the tracks are %+v, want none and four", got.Message, got.Tracks)
		}
	})
}

// The advice about the mixer is wrong for a fault that it doesn't fix.
func TestAStudioWithAnotherFaultRepeatsIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
				s.Status.Conditions[0].Status, s.Status.Conditions[0].Reason, s.Status.Conditions[0].Message = "False", "SeveralMatches", "The selector matches 2 devices"
			}))
		})
		r.expectNoStart(t, "The selector matches 2 devices")
	})
}

// Any interface of a Studio keeps it from being ready, and the person has to
// know which mixer to look at.
func TestAStudioWithTwoInterfacesNamesTheOneThatIsAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.api.put(studiosKind, practiceRoom(mixerOff, func(s *studio.Studio) {
				s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Name: "talkback"})
				s.Status.Conditions[0].Message = "talkback: The Source \"node-1-usb\" isn't ready: no PipeWire node"
			}))
		})
		r.expectNoStart(t, "Not every audio interface of practice-room is available. talkback: The Source")
	})
}

func TestAKeyboardThatIsGoneIsReported(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.setAbsent(true)
		wait(reopenDelay + second)
		r.expectPicture(t, stateReady, "keyboard")
	})
}

// The screen shows Unknown after 5 seconds without a line.
func TestThePictureIsRepeated(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.mu.Lock()
		before := len(r.lines)
		r.mu.Unlock()
		wait(10 * second)
		r.mu.Lock()
		defer r.mu.Unlock()
		if got := len(r.lines) - before; got != 10 {
			t.Errorf("%d lines came in 10 seconds, want one each second", got)
		}
	})
}

// Each example is what a room shows, so the program that draws is tested
// with the lines that it will get.
func TestTheExamplesOfTheScreen(t *testing.T) {
	t.Parallel()
	saved := func(w *world) { w.addEnded(lastSaved, "practice-room/2026-12-21-1740") }
	ended := func(state string) func(*world) {
		return func(w *world) { w.addEnded(state, "practice-room/2026-12-21-1915") }
	}
	older := func(r *recording.Recording) {
		end := r.Status.EndedAt.AddDate(0, 0, -2)
		r.Metadata.Name, r.Status.EndedAt = "older-practice", &end
	}
	nothing := func(*room) {}
	records := (*room).startSession
	cases := []struct {
		file   string
		before func(*world)
		act    func(*room)
	}{
		{"ready", saved, nothing},
		{"ready-first-use", func(*world) {}, nothing},
		{"ready-saving", ended(lastSaving), nothing},
		{"ready-failed", ended(lastFailed), nothing},
		{"ready-retrying", func(w *world) {
			w.addEnded(lastFailed, "practice-room/2026-12-21-1915", func(r *recording.Recording) {
				due := sessionStart.Add(20 * time.Minute)
				r.Status.Archive.Failure = &recording.Failure{Command: commandArchive, Reason: "CopyFailed", Message: "Writing kick.wav: No space left on device (os error 28)", Attempts: 7, RetryAt: &due}
			})
		}, nothing},
		{"ready-empty", ended(lastEmpty), nothing},
		{"ready-older-failed", func(w *world) {
			w.addEnded(lastFailed, "practice-room/2026-12-19-1915", older)
			saved(w)
		}, nothing},
		{"ready-both-unsaved", func(w *world) {
			w.addEnded(lastFailed, "practice-room/2026-12-19-1915", older)
			ended(lastFailed)(w)
		}, nothing},
		{"ready-mixer-off", func(w *world) {
			saved(w)
			w.api.put(studiosKind, practiceRoom(mixerOff))
		}, nothing},
		{"ready-no-studio", func(w *world) {
			saved(w)
			w.api.remove(studiosKind, namespace+"/"+studioName)
		}, nothing},
		{"ready-key-failed", saved, func(r *room) {
			r.api.change(func(a *fakeAPI) { a.refusals = 1 })
			r.tap()
		}},
		{"ready-dark", func(w *world) {
			saved(w)
			darkAfter("10m")(w)
		}, func(*room) { wait(10 * time.Minute) }},
		{"starting", saved, func(r *room) {
			r.tap()
			wait(second)
		}},
		{"recording", saved, records},
		{"recording-warning", saved, func(r *room) {
			records(r)
			r.recorders.sayText(stateLine(map[string]any{"capturing": true, "frames": 348552000, "gaps": 1, "gapFrames": 480, "outboxFreeBytes": 1 << 30}))
		}},
		{"interrupted", saved, func(r *room) {
			records(r)
			r.recorders.sayText(stateLine(map[string]any{"reason": "SignalLost", "message": "The mixer's audio interface is unplugged", "gaps": 1}))
		}},
		{"stopping", saved, func(r *room) {
			r.cluster.lingers[pressedKey+"-recorder"] = true
			records(r)
			r.tap()
		}},
		{"unknown-idle", saved, func(r *room) {
			r.api.server.SetDown(true)
			wait(2 * second)
		}},
		{"unknown-during-session", saved, func(r *room) {
			records(r)
			r.recorders.setDown(true)
			wait(capturingContact + second)
		}},
	}
	files, err := os.ReadDir("screen/testdata")
	if err != nil {
		t.Fatalf("listing the examples: %v", err)
	}
	// An example without a case here has something from a live view, and at
	// least its fields must be ones that control sends.
	for _, file := range files {
		readExample(t, file.Name())
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			want := readExample(t, c.file+".json")
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, c.before)
				c.act(r)
				wait(second / 4)
				if got := clone(like(r.picture(t), want)); !reflect.DeepEqual(got, clone(want)) {
					t.Errorf("the line is\n%s\nwant\n%v", r.line(t), clone(want))
				}
			})
		})
	}
}

func readExample(t *testing.T, name string) picture {
	t.Helper()
	body, err := os.ReadFile("screen/testdata/" + name)
	if err != nil {
		t.Fatalf("reading the example: %v", err)
	}
	var p picture
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		t.Errorf("the example %s isn't a line of control: %v", name, err)
	}
	return p
}

// like returns a picture without what the example leaves out. The time of a
// line depends on when control started. An example of an earlier release has
// no number and no free space, and the screen still has to take it.
func like(got, example picture) picture {
	got.Now = example.Now
	for index := range min(len(got.Tracks), len(example.Tracks)) {
		if example.Tracks[index].Number == 0 {
			got.Tracks[index].Number = 0
		}
	}
	if got.Session != nil && example.Session != nil && example.Session.FreeSeconds == nil {
		got.Session.FreeSeconds = nil
	}
	return got
}

// addEnded stores a Recording that ended an hour before the session.
func (w *world) addEnded(state, directory string, changes ...func(*recording.Recording)) {
	taken := sessionStart.Add(-2 * time.Hour)
	ended := taken.Add(time.Hour)
	r := tuesdayPractice(func(r *recording.Recording) {
		off := false
		r.Metadata.Name, r.Metadata.UID, r.Spec.Armed = "earlier-practice", "", &off
		r.Status = recording.Status{
			StartedAt: &taken, EndedAt: &ended, Snapshot: &recording.Snapshot{TakenAt: taken, Source: sourceName, Tracks: []recording.Track{}, Channels: []recording.Channel{}},
			Recorder: recording.RecorderStarted, Archive: recording.Archive{Directory: directory},
		}
	})
	switch state {
	case lastSaved:
		r.Status.Archive.Markers = markersHash(nil)
		r.Status.Conditions = append(r.Status.Conditions, archived("True", waiting{reasonFilesVerified, ""}))
	case lastEmpty:
		r.Status.StartedAt, r.Status.Archive = nil, recording.Archive{Markers: markersHash(nil)}
		r.Status.Conditions = nothingRecorded(&r)
	case lastFailed:
		r.Status.Archive.Failure = &recording.Failure{Command: commandArchive, Reason: "NameConflict", Message: "The archive already has another kick.wav", Attempts: 1}
		r.Status.Conditions = append(r.Status.Conditions, archived("False", failed(r.Status.Archive.Failure)))
	}
	for _, change := range changes {
		change(&r)
	}
	w.api.put(recordingsKind, r)
}
