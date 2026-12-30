package main

// The watches of the operator whose access can come later than its pod.

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	utilruntime "k8s.io/apimachinery/pkg/util/runtime"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// clientGoLines is the key of a counter in a context. client-go writes its lines past
// the log of the operator, and its handlers are global, so this one is there before
// any test runs.
type clientGoLines struct{}

func init() {
	utilruntime.ErrorHandlers = append(utilruntime.ErrorHandlers, func(ctx context.Context, _ error, _ string, _ ...any) {
		if count, counts := ctx.Value(clientGoLines{}).(*atomic.Int64); counts {
			count.Add(1)
		}
	})
}

func countClientGo(t *testing.T) (context.Context, *atomic.Int64) {
	count := &atomic.Int64{}
	return context.WithValue(t.Context(), clientGoLines{}, count), count
}

// An upgrade can start the new operator before its ClusterRole is there.
func TestTheOperatorGetsItsAccessToTheSequencersLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(sequencersKind, drumsObject("desk"))
		w.api.put(recordersKind, practice(withRoomClock))
		w.api.change(func(a *fakeAPI) { a.forbidden[sequencersKind] = true })
		counting, lines := countClientGo(t)
		ctx, cancel := context.WithCancel(counting)
		watcher, err := informer.ForConfig(w.api.server.Config())
		if err != nil {
			t.Fatal(err)
		}
		client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(ctx)
		o := newOperator(client, events.New(ctx, client, componentName, events.Options{Instance: operatorPodName, Log: io.Discard}), w.recorders, w.images)
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			o.run(ctx, watcher)
		}()
		t.Cleanup(func() {
			cancel()
			<-ended
		})
		w.wait(time.Hour)
		if got := lines.Load(); got > 0 {
			t.Errorf("in an hour client-go wrote %d lines", got)
		}
		w.api.change(func(a *fakeAPI) { a.forbidden[sequencersKind] = false })
		w.wait(accessWithin + second)
		if rules := stored[role](t, w.api, rolesKind, clockKeysKey()).Rules; !strings.Contains(strings.Join(rules[len(rules)-1].ResourceNames, " "), "drums") {
			t.Errorf("2 minutes after the access came, the keys may change %+v, want the drums too", rules)
		}
	})
}

// The API server can refuse everything for some seconds while it starts again.
func TestTheKeysKeepTheirAccessThroughARefusal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(sequencersKind, drumsObject("desk"))
		w.offerScreen(t, withRoomClock)
		expect := func(when string) {
			t.Helper()
			rules := stored[role](t, w.api, rolesKind, clockKeysKey()).Rules
			if !slices.Contains(rules[len(rules)-1].ResourceNames, "drums") {
				t.Errorf("%s, the keys may change only %+v", when, rules)
			}
		}
		w.wait(2 * time.Minute)
		expect("before the refusal")
		w.api.change(func(a *fakeAPI) { a.forbidden[sequencersKind] = true })
		w.api.server.SetDown(true)
		w.wait(second)
		w.api.server.SetDown(false)
		w.wait(5 * second)
		expect("during the refusal")
		w.api.change(func(a *fakeAPI) { a.forbidden[sequencersKind] = false })
		w.wait(10 * second)
		expect("right after the refusal")
		w.wait(accessWithin)
		w.api.remove(sequencersKind, drumsKey)
		w.wait(second)
		if rules := stored[role](t, w.api, rolesKind, clockKeysKey()).Rules; len(rules) != 2 {
			t.Errorf("without the Sequencer, the keys may change %+v", rules)
		}
	})
}

// One line for each time that the access goes, and none from client-go.
func TestARefusalIsNewOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		api.put(sequencersKind, drumsObject("desk"))
		counting, lines := countClientGo(t)
		ctx, cancel := context.WithCancel(counting)
		watcher, err := informer.ForConfig(api.server.Config())
		if err != nil {
			t.Fatal(err)
		}

		forbid := func(a *fakeAPI) { a.forbidden[sequencersKind] = true }
		api.change(forbid)
		access := &lateAccess{}
		watched := informer.Start(ctx, watcher, informer.Source{Resource: sequencersResource}, access.options(informer.Options{}))
		t.Cleanup(func() {
			cancel()
			<-watched.Done()
		})
		for _, step := range []struct {
			name           string
			act            func(*fakeAPI)
			refused, isNew bool
			kind           kindSeen
		}{
			{"refused from the start", forbid, true, true, kindMissing},
			{"still refused", forbid, true, false, kindMissing},
			{"without the kind", func(a *fakeAPI) { a.forbidden[sequencersKind], a.missing[sequencersKind] = false, true }, false, false, kindMissing},
			{"refused again", func(a *fakeAPI) { a.forbidden[sequencersKind], a.missing[sequencersKind] = true, false }, true, true, kindMissing},
			{"with the access", func(a *fakeAPI) { a.forbidden[sequencersKind] = false }, false, false, kindThere},
		} {
			api.change(step.act)
			wait(accessWithin + second)
			if why, isNew := access.refusal(watched); (why != nil) != step.refused || isNew != step.isNew || seenOf(watched) != step.kind {
				t.Errorf("%s: the refusal is %v, new: %v, and the kind %q", step.name, why, isNew, seenOf(watched))
			}
		}
		if got := lines.Load(); got > 0 {
			t.Errorf("client-go wrote %d lines", got)
		}
	})
}
