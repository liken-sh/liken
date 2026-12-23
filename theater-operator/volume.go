package main

import (
	"cmp"
	"math"
	"strconv"
)

func (r *room) scale() check {
	config := r.Spec.Volume
	if config.Target == "Sinks" {
		return check{}
	}
	limits := r.receiver.Status.Capabilities.Volume
	zone := r.receiver.Status.Zones.Main
	maxLevel := limits.Max
	if config.Max != nil {
		maxLevel = *config.Max
	}
	step := config.Step
	if step == 0 {
		step = 1
	}
	if maxLevel <= limits.Min || limits.Max > 0 && maxLevel > limits.Max || step < limits.Step || step > maxLevel-limits.Min ||
		limits.Step > 0 && math.Abs(math.Remainder(step, limits.Step)) > 1e-8 {
		return issue("InvalidVolume", "Check the ceiling %g and step %g against Receiver %s limits %g to %g and step %g. Set spec.volume.max if the upper limit is unknown", maxLevel, step, r.receiver.Name, limits.Min, limits.Max, limits.Step)
	}
	if cap := r.receiver.Spec.Volume.Max; cap != nil && *cap > 0 {
		maxLevel = min(maxLevel, *cap)
	}
	// A Denon's reported maximum moves with its volume. Following it would
	// change the scale during a hold, and Media ends a hold when it does.
	if cap, err := strconv.ParseFloat(zone.VolumeMax, 64); zone.VolumeMaxFixed && err == nil && cap > 0 {
		maxLevel = min(maxLevel, cap)
	}
	actual, err := strconv.ParseFloat(zone.Volume, 64)
	r.volume = &level{Reachable: r.receiver.Status.reachable() && err == nil && maxLevel > limits.Min, Level: actual, Mute: zone.Mute, Min: limits.Min, Max: maxLevel, Step: step, Indicator: cmp.Or(config.Indicator, "Player")}
	return check{}
}

func (r room) acceptsLevel(value float64) bool {
	v := r.volume
	return v != nil && v.Reachable && value >= v.Min && value <= v.Max
}
