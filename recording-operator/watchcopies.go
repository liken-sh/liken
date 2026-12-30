package main

import (
	"slices"

	"github.com/liken-sh/liken/kubernetes/informer"
)

// watchCopies has the objects of a watch as Go types. informer.CachedList converts
// all of them each time, and control reads its watches each second in the loop
// that also takes the keys, where each earlier session would make a key wait
// longer. This converts an object once for each of its versions.
//
// The lists share what an object points to, so nobody may change that.
type watchCopies[T any] map[string]watchCopy[T]

// watchCopy is one object. The store never changes an object, but replaces it, so
// the same object has the same item.
type watchCopy[T any] struct {
	object any
	item   T
	broken bool
}

// list returns every object of the store, sorted by key like informer.CachedList. It
// reports an object that does not convert once, and leaves it out.
func (w *watchCopies[T]) list(view informer.View) []T {
	keys := view.Store.ListKeys()
	slices.Sort(keys)
	next := make(watchCopies[T], len(keys))
	var items []T
	for _, key := range keys {
		object, stored, err := view.Store.GetByKey(key)
		if err != nil || !stored {
			continue
		}
		held, found := (*w)[key]
		if !found || held.object != object {
			item, err := informer.Convert[T](object)
			if err != nil {
				informer.Report("the cached objects", err)
			}
			held = watchCopy[T]{object: object, item: item, broken: err != nil}
		}
		next[key] = held
		if !held.broken {
			items = append(items, held.item)
		}
	}
	*w = next
	return items
}
