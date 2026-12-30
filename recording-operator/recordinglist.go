package main

import (
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// listRecordings returns every Recording, sorted by key. unreadable has the
// ones that don't decode, with their metadata, their status, and
// spec.armed. The operator changes nothing about them, but they can still
// hold an interface or a directory.
//
// A schema can accept a value that Go refuses. The types of the operator's
// own fields follow the CRD, but one mistake there must not stop the
// sessions of everyone else.
func (o *operator) listRecordings() (readable, unreadable []recording.Recording, err error) {
	view := o.watched.recordings.View()
	keys := view.Store.ListKeys()
	slices.Sort(keys)
	for _, key := range keys {
		held, stored, err := view.Store.GetByKey(key)
		if err != nil || !stored {
			continue
		}
		read, broken := informer.Convert[recording.Recording](held)
		if broken != nil {
			if rest := o.reportUnreadable(held, broken); rest != nil {
				unreadable = append(unreadable, *rest)
			}
			continue
		}
		if o.recordings.Current(key, read.Metadata.ResourceVersion) {
			readable = append(readable, read)
			continue
		}
		fresh, err := informer.ReadFresh[recording.Recording](o.client, o.recordings, key, memo.NamespacedPath(recording.Path)(key))
		if errors.Is(err, apiclient.ErrNotFound) {
			continue
		}
		if err != nil {
			// Without this one, a newer Recording could take its interface.
			return nil, nil, fmt.Errorf("reading the Recording %s: %w", key, err)
		}
		readable = append(readable, *fresh)
	}
	return readable, unreadable, nil
}

// reportUnreadable posts one Event for each version of a Recording that
// doesn't decode, and returns the parts that do. The status has no
// condition for this, because the operator can't write a status that it
// can't read.
func (o *operator) reportUnreadable(held any, broken error) *recording.Recording {
	item, isObject := held.(*unstructured.Unstructured)
	if !isObject {
		return nil
	}
	known := map[string]any{"metadata": item.Object["metadata"], "status": item.Object["status"]}
	if armed, found, _ := unstructured.NestedBool(item.Object, "spec", "armed"); found {
		known["spec"] = map[string]any{"armed": armed}
	}
	uid, version := string(item.GetUID()), item.GetResourceVersion()
	if o.unreadable[uid] != version {
		o.unreadable[uid] = version
		o.log("skipping a Recording: %v", broken)
		o.recorder.Warning(events.ObjectReference{
			APIVersion: recording.APIVersion, Kind: recording.Kind, Namespace: item.GetNamespace(), Name: item.GetName(), UID: uid,
		}, eventUnreadable, fmt.Sprintf("The operator can't read this Recording, and does nothing for it until it is corrected: %v", broken))
	}
	rest, err := informer.Convert[recording.Recording](&unstructured.Unstructured{Object: known})
	if err != nil {
		return nil
	}
	return &rest
}
