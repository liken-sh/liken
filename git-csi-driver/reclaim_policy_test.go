package main

import (
	"sync"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
)

type beforeHandleLookup struct {
	cache.Indexer
	deliver func()
}

func (i beforeHandleLookup) ByIndex(index, key string) ([]any, error) {
	i.deliver()
	return i.Indexer.ByIndex(index, key)
}

func TestRetainBeforeTheDeleteHandlerKeepsTheLastEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		pv := csiVolume(vol.id, driverName)
		pv.Name = "again"
		pv.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimRetain

		// The informer removes the volume from its index before calling
		// the delete handler. Let reclaim see the empty index in that gap.
		original := n.demands.store.Load()
		store := *original
		reuse := sync.OnceFunc(func() {
			if err := store.Add(pv); err != nil {
				t.Fatal(err)
			}
			n.demands.read(t.Context(), pv)
			if err := store.Delete(pv); err != nil {
				t.Fatal(err)
			}
		})
		var index cache.Indexer = beforeHandleLookup{store, reuse}
		afterFirstLookup := duringReclaimRead{t.Context(), func() { n.demands.store.Store(&index) }}

		n.releaseVolume(afterFirstLookup, vol.id)
		n.demands.store.Store(original)
		n.demands.deleted(t.Context(), pv)

		checkRetainedCommit(t, n, remote, vol)
	})
}
