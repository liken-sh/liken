package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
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
	mu       sync.Mutex
	own      map[string]string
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

func (c *collection) echo(item *unstructured.Unstructured) bool {
	// The watch can deliver our patch before its response comes back.
	c.mu.Lock()
	defer c.mu.Unlock()
	key := memo.Key(item)
	rv := c.own[key]
	delete(c.own, key)
	return rv == item.GetResourceVersion()
}

func (c *collection) watchedVersion(key string) string {
	item, found, err := c.View().Store.GetByKey(key)
	if err != nil || !found {
		return ""
	}
	return item.(*unstructured.Unstructured).GetResourceVersion()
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

func (o *operator) watch(ctx context.Context, client dynamic.Interface) {
	o.watches = map[string]*collection{}
	for name, group := range groups {
		gvr := schema.GroupVersionResource{Group: group + ".liken.sh", Version: "v1alpha1", Resource: name}
		c := &collection{versions: memo.New(), resource: name, prefix: "/apis/" + gvr.GroupVersion().String() + "/", own: map[string]string{}}
		reconnect := func() { o.gap.Store(true); o.notify() }
		c.Collection = informer.Start(ctx, client, informer.Source{Resource: gvr}, informer.Options{
			UnreadyOnWatchError: true, Synced: o.notify, Recovered: reconnect, Reopened: reconnect, ListFailed: func(err error) { reconnect() },
			Handler: cache.ResourceEventHandlerFuncs{
				AddFunc: func(any) { o.notify() }, DeleteFunc: func(any) { o.notify() },
				UpdateFunc: func(_, item any) {
					if !c.echo(item.(*unstructured.Unstructured)) {
						o.notify()
					}
				},
			},
		})
		o.watches[name] = c
	}
}

func (o *operator) control(ctx context.Context, client dynamic.Interface) {
	o.watch(ctx, client)
	defer func() {
		for _, watch := range o.watches {
			<-watch.Done()
		}
	}()
	o.gap.Store(true)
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
		// A receiver report can race the next volume command. Waiting
		// 200 ms would miss two repeats. Reconcile once from a new
		// snapshot so a newer target or a release can cancel the retry.
		if errors.Is(err, apiclient.ErrConflict) && o.volumePending() && ctx.Err() == nil {
			next, err = o.pass()
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("Reconciling theaters", "error", err)
			next = earlier(next, time.Now().Add(200*time.Millisecond))
		}
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			alarm = timer.C
		}
	}
}

func (o *operator) volumePending() bool {
	for _, h := range o.rooms {
		if _, pending := h.pending["volume"]; pending {
			return true
		}
	}
	return false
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
}

func read[T any, P memo.Object[T]](o *operator, name string, fresh bool, dest *map[string]T) error {
	c := o.watches[name]
	view := c.View()
	view.Whole = true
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
	var s cluster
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.versions.Send(key, func() (string, error) {
		var out struct {
			Metadata Metadata `json:"metadata"`
		}
		err := o.client.Request(http.MethodPatch, c.path(key)+subresource, mediaType, data, &out)
		if err == nil {
			c.own[key] = out.Metadata.ResourceVersion
		}
		return out.Metadata.ResourceVersion, err
	})
}
