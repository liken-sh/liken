package main

// The pods of the tuners and the chord finders in a test. The fake cluster runs a program with
// the arguments in the Deployment, so what a test sees on the screen came over
// the program's stream. Both programs are commands of the recorder's image, in recorder/.
// fakepitches_test.go and fakechords_test.go stand in for them.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeTuners struct {
	t   *testing.T
	api *fakeAPI
	// room is what somebody plays, and nil in a test without any sound.
	room func() *fakeAudio
	// blocked is a NetworkPolicy that lets nobody in.
	blocked atomic.Bool

	mu sync.Mutex
	// running has each program by its address, and pods the key of the pod and
	// its template by the key of the Deployment.
	running map[string]*fakeTuner
	pods    map[string]fakeTunerPod
	born    int
	// away keeps new pods from starting.
	away bool
	// plays answers instead of the tuner, when a test sets it.
	plays http.HandlerFunc
}

type fakeTuner struct {
	http.Handler
	ctx context.Context
	end context.CancelFunc
}

func imageOfModel(template object) string {
	volumes, _ := template["spec"].(object)["volumes"].([]any)
	for _, each := range volumes {
		if image, found := each.(object)["image"].(object); found {
			return image["reference"].(string)
		}
	}
	return ""
}

type fakeTunerPod struct{ key, template string }

func isTuner(address string) bool { return strings.Contains(address, "-tuner-") }

// has reports whether an address is the one of a tuner, or of a chord finder that runs.
// A test without a cluster has no fakeTuners.
func (f *fakeTuners) has(address string) bool {
	return isTuner(address) || f != nil && f.at(address) != nil
}

// follow acts as the Deployment controller and the kubelet, with the lock of the
// API server held.
func (f *fakeTuners) follow(kind, key string, held object) {
	// The Deployment of somebody else has no template here.
	spec, _ := held["spec"].(object)
	if !strings.HasSuffix(key, "-"+componentTuner) && !strings.HasSuffix(key, "-"+componentChords) || held != nil && spec["template"] == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == "DELETED" {
		f.remove(key)
		return
	}
	template := spec["template"].(object)
	container := template["spec"].(object)["containers"].([]any)[0].(object)
	if last, found := f.pods[key]; found && last.template == fmt.Sprint(template) {
		return
	}
	f.remove(key)
	f.start(key, template, container)
}

func (f *fakeTuners) start(key string, template, container object) {
	namespace, name, _ := strings.Cut(key, "/")
	f.born++
	next := fakeTunerPod{fmt.Sprintf("%s-%d", key, f.born), fmt.Sprint(template)}
	f.pods[key] = next
	status := object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "0/1 nodes are available: 1 Insufficient cpu."}}}
	if !f.away {
		var arguments []string
		for _, each := range container["args"].([]any) {
			arguments = append(arguments, each.(string))
		}
		ctx, end := context.WithCancel(f.t.Context())
		program, err := f.program(arguments, template)
		if err != nil {
			end()
			f.t.Errorf("the program refuses its arguments: %v", err)
			return
		}
		f.running[addressOf(next.key)+":8080"] = &fakeTuner{program, ctx, end}
		status = running(addressOf(next.key))
		status["containerStatuses"].([]any)[0].(object)["name"] = arguments[0]
	}
	spec := clone(template["spec"].(object))
	if !f.away {
		spec["nodeName"] = "node-1"
	}
	f.api.add(podsKind, object{
		"metadata": object{"name": fmt.Sprintf("%s-%d", name, f.born), "namespace": namespace, "labels": meta(template)["labels"]},
		"spec":     spec, "status": status,
	})
}

func (f *fakeTuners) program(arguments []string, template object) (http.Handler, error) {
	room := f.room()
	if room == nil {
		room = newFakeAudio()
	}
	if arguments[0] != chordsCommand {
		wish, err := readTunerArguments(arguments)
		return &fakePitches{wish, room}, err
	}
	wish, err := readChordsArguments(arguments)
	return &fakeChords{wish, room, modelsInTest[imageOfModel(template)]}, err
}

// remove ends the program and its pod.
func (f *fakeTuners) remove(key string) {
	last, found := f.pods[key]
	if !found {
		return
	}
	delete(f.pods, key)
	address := addressOf(last.key) + ":8080"
	if program := f.running[address]; program != nil {
		program.end()
		delete(f.running, address)
	}
	f.api.store(podsKind, last.key, f.api.objects[podsKind][last.key], "DELETED")
}

// kill ends every one of them, as a machine does that loses its power. The next pods
// wait until revive.
func (f *fakeTuners) kill() {
	f.again(true)
}

func (f *fakeTuners) revive() { f.again(false) }

func (f *fakeTuners) again(away bool) {
	f.api.change(func(a *fakeAPI) {
		f.mu.Lock()
		f.away = away
		for key := range f.pods {
			f.remove(key)
		}
		f.mu.Unlock()
		for key, held := range a.objects[deploymentsKind] {
			f.follow("MODIFIED", key, held)
		}
	})
}

// says answers with this instead of the program, also on the open connections.
func (f *fakeTuners) says(plays http.HandlerFunc) {
	f.mu.Lock()
	f.plays = plays
	f.mu.Unlock()
	f.again(false)
}

func (f *fakeTuners) at(address string) *fakeTuner {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[address]
}

func (f *fakeTuners) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	program := f.at(r.Host)
	if program == nil {
		panic(http.ErrAbortHandler)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(program.ctx, cancel)()
	f.mu.Lock()
	plays := f.plays
	f.mu.Unlock()
	if plays == nil || !isTuner(r.Host) {
		plays = program.ServeHTTP
	}
	plays(w, r.WithContext(ctx))
	if program.ctx.Err() != nil {
		// A pod that dies sends no last chunk.
		panic(http.ErrAbortHandler)
	}
}
