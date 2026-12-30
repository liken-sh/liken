package main

import (
	"github.com/liken-sh/liken/kubernetes/informer"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// watching reports whether every watch is current. Without one of them,
// a release or a new session could go unseen.
func (o *operator) watching() bool {
	for _, watch := range o.watches {
		if !watch.current() {
			return false
		}
	}
	return !o.gap.Load()
}

// lost runs when a watch may have missed changes. The next pass reads
// everything again and adopts the requests it finds.
func (o *operator) lost() {
	o.gap.Store(true)
	o.volumes.each((*volumeSender).revoke)
	o.notify()
}

// changed gives the volume senders a watched object before the pass
// hears of it.
func (o *operator) changed(resource string, object any) {
	switch resource {
	case "playercontrols":
		c, err := informer.Convert[control](object)
		if err != nil {
			informer.Report("the PlayerControls", err)
			return
		}
		o.volumes.each(func(v *volumeSender) { v.hear(&c) })
	case "theaters":
		t := object.(*unstructured.Unstructured)
		o.volumes.each(func(v *volumeSender) { v.follow(t) })
	}
}

func (o *operator) deleted(object any) {
	// A tombstone comes from a relist, and lost has already run.
	if item, ok := object.(*unstructured.Unstructured); ok {
		uid := string(item.GetUID())
		o.volumes.each(func(v *volumeSender) { v.without(uid) })
	}
}

// follow revokes the sender when someone edits or deletes its Theater.
func (v *volumeSender) follow(t *unstructured.Unstructured) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if string(t.GetUID()) == v.theater && outdates(t, v.generation) {
		v.drop()
	}
}

func outdates(t *unstructured.Unstructured, generation int64) bool {
	return t.GetGeneration() > generation || t.GetDeletionTimestamp() != nil
}

func (v *volumeSender) without(uid string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if uid == v.theater || uid == v.binding.Control.UID || uid == v.binding.Receiver.UID {
		v.drop()
	}
}

// grantVolume lets a settled room's volume requests skip the pass. The
// watch may have moved on since the pass read the room. A handler runs
// after its store has the change, so either the handler finds the grant
// or the checks here find the change. begin checks for a watch gap.
func (o *operator) grantVolume(r room, v *volumeSender) {
	v.grant(r)
	owner := o.watches["theaters"].watched(r.key())
	amp := o.watches["receivers"].watched(r.receiver.key())
	latest := o.watches["playercontrols"].watched(r.control.key())
	if owner == nil || amp == nil || latest == nil ||
		string(owner.GetUID()) != r.UID || string(amp.GetUID()) != r.receiver.UID || outdates(owner, r.Generation) {
		v.revoke()
		return
	}
	o.changed("playercontrols", latest)
}
