package main

import (
	"fmt"
	"reflect"
	"time"
)

func (tv *Television) acknowledgement(bus *CECBus, podUID string) ControlAck {
	mode := controlMode(tv.Spec.ControlMode, tv.Status.ControlMode)
	ack := ControlAck{Mode: mode, Generation: tv.Metadata.Generation, Pod: podUID, Bus: bus.Metadata.UID, BusGeneration: bus.Metadata.Generation}
	if mode == legacyMode && tv.Status.Session != nil {
		ack.Adopted = digest(tv.Status.Session)
	}
	return ack
}

func (d *televisionDerived) controlStatus(tv *Television, bus *CECBus, live podLiveness, now time.Time) {
	mode := controlMode(tv.Spec.ControlMode, tv.Status.ControlMode)
	if mode == "" {
		return
	}
	d.control = tv.Status.ControlMode
	waiting := func(message string) {
		d.ready = stampCondition(conditionControlReady, verdict{ConditionFalse, reasonAwaitingControl, message}, tv.Metadata.Generation, tv.Status.Conditions, now)
	}
	if bus == nil || bus.Spec.Mode != CECControl || len(bus.Spec.Adapters) == 0 || d.inCharge.Status != ConditionTrue {
		waiting(fmt.Sprintf("Waiting for control of CECBus %s", tv.bus()))
		return
	}
	for _, adapter := range bus.Spec.Adapters {
		pod := live.machines[adapter.Machine]
		expected := tv.acknowledgement(bus, pod.uid)
		held := tv.Status.Adapters[adapter.Machine]
		if mode == tv.Status.ControlMode {
			expected.Adopted = held.Adopted
		}
		if !pod.ready || pod.uid == "" || held != expected {
			waiting(fmt.Sprintf("Waiting for the adapter on %s to acknowledge %s", adapter.Machine, mode))
			return
		}
	}
	d.control = mode
	d.ready = controlAccepted(mode, tv.Metadata.Generation, tv.Status.Conditions, now)
}

func (d televisionDerived) conditions() []Condition {
	list := []Condition{d.reachable, d.inCharge}
	if d.ready.Type != "" {
		list = append(list, d.ready)
	}
	return list
}

// A rollback can restore a receiver session while both devices are
// held. Project only its flags, never old power, input or key requests.
func stagedSession(displays []TelevisionDisplay, receivers []Receiver) *TelevisionSession {
	for _, r := range receivers {
		session := r.session()
		if session == nil {
			continue
		}
		for _, input := range r.Spec.Inputs {
			if input.Name != session.Input {
				continue
			}
			for _, display := range displays {
				if display.Name == input.Monitor {
					return &TelevisionSession{Player: session.Player, Display: display.Name, Awake: session.Active || session.Awake}
				}
			}
		}
	}
	return nil
}

func (c *cecBusController) stageControl(tv *Television, d televisionDerived, receivers []Receiver) (bool, error) {
	mode := controlMode(tv.Spec.ControlMode, tv.Status.ControlMode)
	if mode == "" || mode == legacyMode && tv.Status.ControlMode == mode {
		return false, nil
	}
	var want *TelevisionSession
	if mode != directMode {
		want = stagedSession(d.displays, receivers)
	}
	if reflect.DeepEqual(tv.Status.Session, want) {
		return false, nil
	}
	// The adapter can acknowledge a different session while this pass
	// runs. Recompute after a conflict before clearing or adopting it.
	return true, applyTelevisionSession(c.client, tv.Metadata, want)
}
