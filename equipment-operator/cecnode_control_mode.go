package main

import (
	"fmt"
	"os"
)

// A mode edit changes the generation even when spec.power is left
// alone. Mark that declaration as seen before accepting commands.
// Otherwise a restart could turn a TV on just for changing owners.
func (n *cecNode) enterControl(bus *CECBus, tv *Television, commands bool) bool {
	mode := ""
	if tv != nil {
		mode = controlMode(tv.Spec.ControlMode, tv.Status.ControlMode)
	}
	if mode == "" && n.controlMode == "" {
		return true
	}
	if tv == nil || mode != n.controlMode || tv.Metadata.UID != n.controlUID {
		n.drainControl()
		n.controlMode = mode
		n.controlUID = ""
		if tv == nil {
			n.unmute()
			return false
		}
		n.controlUID = tv.Metadata.UID
	}
	if mode == "" {
		n.unmute()
		return true
	}
	if n.modeContext == nil || n.modeContext.Err() != nil || bus.Spec.Mode != CECControl {
		return false
	}
	transitioning := mode != tv.Status.ControlMode
	if (transitioning || mode == holdMode) && commands && tv.powerPending() {
		adopted := stampCondition(conditionPowerApplied, verdict{ConditionTrue, reasonControlReady, "The adapter adopted spec.power without sending a command"}, tv.Metadata.Generation, tv.Status.Conditions, n.now())
		if err := ApplyTelevisionPower(n.client, tv, n.machine, tv.Metadata.Generation, adopted); err != nil {
			fmt.Fprintf(os.Stderr, "adopting spec.power on Television %s: %v\n", tv.Metadata.Name, err)
			n.retryLater()
		} else {
			n.postTelevision(tv, adopted)
		}
		return false
	}
	ack := tv.acknowledgement(bus, n.podUID)
	held := tv.Status.Adapters[n.machine]
	if !transitioning {
		ack.Adopted = held.Adopted
	}
	if held != ack {
		if transitioning && mode != holdMode {
			// The pass will resume after the Deployment has collected every
			// acknowledgement. Baseline the commands before publishing ours.
			n.direct.reset()
			n.prepareDirectPower(bus, tv, commands)
			// A backup has no commands to adopt. It takes its own
			// baseline when it becomes the sender for this Display.
			adapter, _ := bus.Spec.names(n.machine)
			_, _, speaks := n.speaksFor(bus, adapter.Display)
			if (commands || speaks) && n.direct.owner.mode == nil {
				return false
			}
			n.mutex.Lock()
			n.awake = nil
			n.mutex.Unlock()
			n.holdRoom(bus, tv)
		}
		_, err := n.patchTV(n.modeContext, tv, map[string]any{"controlAdapters": map[string]ControlAck{n.machine: ack}})
		if err != nil {
			fmt.Fprintf(os.Stderr, "acknowledging %s on Television %s: %v\n", mode, tv.Metadata.Name, err)
			n.retryLater()
		}
	}
	if mode == holdMode || transitioning {
		return false
	}
	n.unmute()
	return true
}

func (n *cecNode) unmute() {
	n.replies.Lock()
	n.muted = false
	n.replies.Unlock()
}

func (n *cecNode) drainControl() {
	// The reader only holds replies for a CEC answer, never an API
	// request. After it releases the lock no old answer can still start.
	n.replies.Lock()
	n.muted = true
	n.replies.Unlock()
	n.direct.reset()
	n.cancelPower()
	n.cancelWake()
	n.cancelStandby()
	n.mutex.Lock()
	defer n.mutex.Unlock()
	n.awake, n.asleep = nil, nil
	n.screenAsk, n.request, n.streamPath = nil, nil, nil
	n.woken = wakeState{}
	n.standby = standbyState{}
	n.powered = powerState{}
	n.shown = showState{}
	n.powerRead = powerReadState{}
}
