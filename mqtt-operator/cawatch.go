package main

// The watches of the CA ConfigMaps that external Brokers name. The
// operator writes each CA into a bridge's configuration and publishes
// it in a ClusterTrustBundle, so a change to the ConfigMap has to reach
// both. A ConfigMap that an external Broker names has no label of the
// operator's, so no label selector finds it, and a watch of every
// ConfigMap in the cluster would keep each one in memory. So the
// operator watches each named ConfigMap by its name, with
// informer.WatchOne, and starts and stops those watches as the Brokers
// change.

import (
	"context"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
)

var configMapsResource = configMaps.resource

// configMapWatches keeps one watch for each named ConfigMap.
type configMapWatches struct {
	watcher dynamic.Interface
	// changed wakes the pass after a watch delivered a version or
	// finished its first read.
	changed func()

	mutex   sync.Mutex
	running map[string]*watchedConfigMap
}

// watchedConfigMap is the watch of one ConfigMap and the version it
// delivered last.
type watchedConfigMap struct {
	cancel     context.CancelFunc
	collection *informer.Collection
	read       bool
	object     *corev1.ConfigMap
}

func newConfigMapWatches(watcher dynamic.Interface, changed func()) *configMapWatches {
	return &configMapWatches{watcher: watcher, changed: changed, running: map[string]*watchedConfigMap{}}
}

// follow starts a watch for each key, as namespace/name, that has none,
// and stops each watch whose key is not in keys. It returns after each
// stopped watch has ended.
func (c *configMapWatches) follow(ctx context.Context, keys map[string]bool) {
	c.mutex.Lock()
	var stopped []*watchedConfigMap
	for key, running := range c.running {
		if keys[key] {
			continue
		}
		running.cancel()
		stopped = append(stopped, running)
		delete(c.running, key)
	}
	for key := range keys {
		if _, found := c.running[key]; found {
			continue
		}
		namespace, name, _ := strings.Cut(key, "/")
		watchCtx, cancel := context.WithCancel(ctx)
		started := &watchedConfigMap{cancel: cancel}
		c.running[key] = started
		started.collection = informer.WatchOne(watchCtx, c.watcher,
			informer.One{Resource: configMapsResource, Namespace: namespace, Name: name, What: "the ConfigMap " + key},
			func(object *corev1.ConfigMap) {
				c.mutex.Lock()
				started.object = object
				c.mutex.Unlock()
				c.changed()
			},
			func() {
				c.mutex.Lock()
				started.read = true
				c.mutex.Unlock()
				c.changed()
			})
	}
	c.mutex.Unlock()
	for _, watch := range stopped {
		<-watch.collection.Done()
	}
}

// stop ends every watch and waits for each.
func (c *configMapWatches) stop() {
	c.follow(context.Background(), nil)
}

// read answers the last version of the ConfigMap, nil when it does not
// exist, and whether the watch has finished its first read. Before the
// first read, the operator does not know whether the ConfigMap exists.
func (c *configMapWatches) read(key string) (*corev1.ConfigMap, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	running, found := c.running[key]
	if !found || !running.read {
		return nil, false
	}
	return running.object, true
}
