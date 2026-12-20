package main

import (
	"fmt"
	"time"
)

const (
	legacyMode = "Legacy"
	holdMode   = "Hold"
	directMode = "Direct"
)

// Keep reporting Legacy when a rollback removes the mode from the spec.
func controlMode(declared, previous string) string {
	if declared == "" && previous != "" {
		return legacyMode
	}
	return declared
}

func controlAccepted(mode string, generation int64, previous []Condition, now time.Time) Condition {
	return stampCondition(conditionControlReady, verdict{ConditionTrue, reasonControlReady, fmt.Sprintf("The operator has entered %s mode", mode)}, generation, previous, now)
}

// Each adapter acknowledges only its own work. Replacing a pod or
// changing the wiring invalidates the acknowledgement.
type ControlAck struct {
	Adopted       string `json:"adopted,omitempty"`
	Mode          string `json:"mode"`
	Generation    int64  `json:"generation"`
	Pod           string `json:"pod"`
	Bus           string `json:"bus"`
	BusGeneration int64  `json:"busGeneration"`
}
