package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"
)

type operator struct {
	client  *apiclient.Client
	events  *events.Recorder
	lease   leaseRef
	wake    chan struct{}
	gap     atomic.Bool
	watches map[string]*collection
	rooms   map[string]*history
	volumes *volumeSenders
	// Media remembers the last screen request across a release while
	// this leader holds the Lease. Room history can reset sooner.
	screenSequence int64
}

func (o *operator) notify() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

type collection struct {
	*informer.Collection
	versions *memo.Versions
	prefix   string
	resource string

	mu  sync.Mutex
	own map[string]string
	// sending is the object a patch is writing now, and arrived has the
	// versions of it that the watch delivered in the meantime.
	sending string
	arrived []string
}

func (c *collection) path(key string) string {
	if key == "" {
		return c.prefix + c.resource
	}
	ns, name, ok := strings.Cut(key, "/")
	if ok {
		return c.prefix + "namespaces/" + ns + "/" + c.resource + "/" + name
	}
	return c.prefix + c.resource + "/" + key
}

// echo reports whether a pass can skip a watched change. The watch can
// deliver our patch before its response comes back, and waiting for the
// response would hold up the volume requests behind it on the watch. So
// a change that arrives during a patch waits for landed to decide.
func (c *collection) echo(item *unstructured.Unstructured) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := memo.Key(item)
	if key == c.sending {
		c.arrived = append(c.arrived, item.GetResourceVersion())
		return true
	}
	rv := c.own[key]
	delete(c.own, key)
	return rv == item.GetResourceVersion()
}

func (c *collection) leaving(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sending = key
}

// landed takes the version that a patch returned, which is empty after a
// failure. It reports whether anyone else's change arrived meanwhile.
func (c *collection) landed(key, version string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	arrived := c.arrived
	c.sending, c.arrived = "", nil
	delete(c.own, key)
	if version != "" && !slices.Contains(arrived, version) {
		c.own[key] = version
	}
	return slices.ContainsFunc(arrived, func(v string) bool { return v != version })
}

func (c *collection) watched(key string) *unstructured.Unstructured {
	item, found, err := c.View().Store.GetByKey(key)
	if err != nil || !found {
		return nil
	}
	return item.(*unstructured.Unstructured)
}

func (c *collection) watchedVersion(key string) string {
	if item := c.watched(key); item != nil {
		return item.GetResourceVersion()
	}
	return ""
}

func (c *collection) changedSince(m Metadata, before string) bool {
	after := c.watchedVersion(m.key())
	return after != before && after != m.ResourceVersion
}

var groups = map[string]string{
	"theaters":       "theater",
	"playercontrols": "media",
	"players":        "media",
	"receivers":      "equipment",
	"televisions":    "equipment",
	"displays":       "display",
}

// installers has the operator that installs each kind of another component.
var installers = map[string]string{
	"Player":        "media-operator",
	"PlayerControl": "media-operator",
	"Receiver":      "equipment-operator",
	"Television":    "equipment-operator",
	"Display":       "display-operator",
}

// missingRecheck is how long the operator waits before it looks again for a
// kind that the cluster doesn't have. No watch says that a CRD was installed.
const missingRecheck = time.Minute

// missingAfter is how long the API server must answer that it doesn't have a
// kind, before a room is released because of it. An operator can start while
// the API server still starts.
const missingAfter = 10 * time.Second

// current reports whether a pass can use the store. A kind that the cluster
// doesn't have has no objects, also while the informer looks for it again.
func (c *collection) current() bool { return c.Synced() || c.View().Absent }

func (o *operator) watch(ctx context.Context, client dynamic.Interface) {
	o.watches = map[string]*collection{}
	o.volumes = o.newVolumeSenders(ctx)
	for name, group := range groups {
		gvr := schema.GroupVersionResource{Group: group + ".liken.sh", Version: "v1alpha1", Resource: name}
		c := &collection{versions: memo.New(), resource: name, prefix: "/apis/" + gvr.GroupVersion().String() + "/", own: map[string]string{}}
		// The informer runs this function each time it finds that the kind is
		// still missing, and then no change was missed.
		started := make(chan struct{})
		recovered := func() {
			<-started
			if c.View().Absent {
				o.notify()
				return
			}
			o.lost()
		}
		options := informer.Options{
			UnreadyOnWatchError: true, Synced: o.notify, Recovered: recovered, Reopened: o.lost, ListFailed: func(error) { o.lost() },
			Handler: cache.ResourceEventHandlerFuncs{
				AddFunc:    func(any) { o.notify() },
				DeleteFunc: func(item any) { o.deleted(item); o.notify() },
				UpdateFunc: func(_, item any) {
					o.changed(name, item)
					if !c.echo(item.(*unstructured.Unstructured)) {
						o.notify()
					}
				},
			},
		}
		if group != "theater" {
			options.Absent, options.AbsentRecheck, options.AbsentAfter = apierrors.IsNotFound, missingRecheck, missingAfter
		}
		c.Collection = informer.Start(ctx, client, informer.Source{Resource: gvr}, options)
		close(started)
		o.watches[name] = c
	}
}

func (o *operator) control(ctx context.Context, client dynamic.Interface) {
	o.watch(ctx, client)
	defer func() {
		for _, watch := range o.watches {
			<-watch.Done()
		}
		// Only a watch or a pass starts a sender, and both have ended.
		// The Lease is ours until the last command has its response.
		o.volumes.work.Wait()
	}()
	o.gap.Store(true)
	// A pass that fails runs again after a fifth of a second.
	passes := failurelog.New(failurelog.Options{
		Failed: func(cause error, _ bool) { slog.Warn("Reconciling theaters", "error", cause) },
		Worked: func(lasted time.Duration) { slog.Info("Reconciling theaters works again", "after", lasted) },
		Brief:  time.Minute,
	})
	var alarm <-chan time.Time
	var timer *time.Timer
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		case <-alarm:
		}
		if timer != nil {
			timer.Stop()
			alarm = nil
		}
		next, err := o.pass()
		// During a hold, the receiver's reports conflict with most passes.
		// Try once more at once, so the level we give the player doesn't
		// fall further behind.
		if errors.Is(err, apiclient.ErrConflict) && o.volumes.moving() && ctx.Err() == nil {
			next, err = o.pass()
		}
		passes.Result(err)
		if err != nil && ctx.Err() == nil {
			next = earlier(next, time.Now().Add(200*time.Millisecond))
		}
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			alarm = timer.C
		}
	}
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

type cluster struct {
	rooms       map[string]theater
	players     map[string]player
	controls    map[string]control
	receivers   map[string]receiver
	televisions map[string]television
	displays    map[string]display
	// missing has the resources of the kinds that the cluster doesn't have.
	missing map[string]bool
}

func read[T any, P memo.Object[T]](o *operator, name string, fresh bool, dest *map[string]T) error {
	c := o.watches[name]
	view := c.View()
	view.Whole = true
	if view.Absent {
		*dest = map[string]T{}
		return nil
	}
	held := informer.Held{View: view, Versions: c.versions}
	if fresh {
		held.View = informer.View{}
	}
	items, err := informer.List[T, P](o.client, held, c.path(""), c.path)
	if err != nil {
		return fmt.Errorf("listing %s: %w", name, err)
	}
	*dest = make(map[string]T, len(items))
	listed := make(map[string]bool, len(items))
	for i := range items {
		key := memo.Key(P(&items[i]).GetObjectMeta())
		(*dest)[key] = items[i]
		listed[key] = true
		informer.ForgetStored(held, key)
	}
	if held.View.Ready() {
		c.versions.ForgetGone(view.Store, listed)
	}
	return nil
}

func (o *operator) snapshot(fresh bool) (cluster, error) {
	s := cluster{missing: map[string]bool{}}
	for name, watch := range o.watches {
		s.missing[name] = watch.View().Absent
	}
	err := errors.Join(
		read(o, "theaters", fresh, &s.rooms),
		read(o, "players", fresh, &s.players),
		read(o, "playercontrols", fresh, &s.controls),
		read(o, "receivers", fresh, &s.receivers),
		read(o, "televisions", fresh, &s.televisions),
		read(o, "displays", fresh, &s.displays),
	)
	return s, err
}

type fields = map[string]any

func (o *operator) patch(kind string, m Metadata, subresource string, body fields) error {
	c := o.watches[kind]
	key := m.key()
	mediaType := "application/merge-patch+json"
	meta := fields{"resourceVersion": m.ResourceVersion, "uid": m.UID}
	if kind == "playercontrols" {
		mediaType = "application/apply-patch+yaml"
		subresource += "?fieldManager=" + leaseName
		body["apiVersion"] = "media.liken.sh/v1alpha1"
		body["kind"] = "PlayerControl"
		meta["namespace"] = m.Namespace
		meta["name"] = m.Name
	}
	if _, ok := body["metadata"]; !ok {
		body["metadata"] = meta
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var out struct {
		Metadata Metadata `json:"metadata"`
	}
	c.leaving(key)
	err = c.versions.Send(key, func() (string, error) {
		err := o.client.Request(http.MethodPatch, c.path(key)+subresource, mediaType, data, &out)
		return out.Metadata.ResourceVersion, err
	})
	if c.landed(key, out.Metadata.ResourceVersion) {
		o.notify()
	}
	return err
}
