package main

import (
	"encoding/json"
	"slices"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
)

func (o *operator) report(r room, status theaterStatus, c check) error {
	status.ObservedGeneration = r.Generation
	status.Conditions = slices.Clone(r.Status.Conditions)
	ready := conditions.Condition{Type: "Ready", Status: conditions.False, Reason: c.reason, Message: c.message, ObservedGeneration: r.Generation}
	if c.reason == "Observing" || c.reason == "Controlling" {
		ready.Status = conditions.True
	}
	observing := conditions.Condition{Type: "Observing", Status: conditions.False, Reason: "ControlRequested", Message: "The room requests control", ObservedGeneration: r.Generation}
	if r.Spec.Mode != "Control" && !slices.Contains(r.Finalizers, finalizer) {
		observing.Status = conditions.True
		observing.Reason = "Released"
		observing.Message = "The room has no control writes or binding"
	}
	changed := conditions.Set(&status.Conditions, ready)
	released := conditions.Set(&status.Conditions, observing)
	before, _ := json.Marshal(r.Status)
	after, _ := json.Marshal(status)
	if string(before) == string(after) {
		return nil
	}
	// Merge patch keeps old nested fields unless we explicitly remove
	// them. In particular, rollback has to remove the whole binding.
	delta, err := jsonpatch.CreateMergePatch(before, after)
	if err != nil {
		return err
	}
	if err := o.patch("theaters", r.Metadata, "/status", fields{"status": json.RawMessage(delta)}); err != nil {
		return err
	}
	obj := events.ObjectReference{APIVersion: "theater.liken.sh/v1alpha1", Kind: "Theater", Name: r.Name, Namespace: r.Namespace, UID: r.UID}
	if changed {
		bad := conditions.False
		if c.reason == "Binding" || c.reason == "Releasing" {
			bad = ""
		}
		o.events.Transition(obj, ready, bad)
	}
	if released {
		o.events.Transition(obj, observing, "")
	}
	return nil
}
