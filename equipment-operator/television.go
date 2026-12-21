package main

// A Television is the TV at the root of one HDMI tree. spec.cec names
// the CECBus the TV is on. CEC gives the TV logical address 0, so a bus
// has at most one TV, and the bus alone identifies it.

import (
	"slices"
	"strings"
)

// TelevisionPower is the power that a person sets in spec.power.
type TelevisionPower string

const (
	TelevisionOn      TelevisionPower = "On"
	TelevisionStandby TelevisionPower = "Standby"
)

type Television struct {
	APIVersion string           `json:"apiVersion,omitempty"`
	Kind       string           `json:"kind,omitempty"`
	Metadata   ObjectMeta       `json:"metadata"`
	Spec       TelevisionSpec   `json:"spec"`
	Status     TelevisionStatus `json:"status,omitempty"`
}

type TelevisionList struct {
	Metadata ListMeta     `json:"metadata"`
	Items    []Television `json:"items"`
}

type TelevisionSpec struct {
	CEC *TelevisionCEC `json:"cec,omitempty"`
	// Power is applied once for each generation and not applied again
	// afterward, so a person who turns the TV off with its own remote is
	// not overruled.
	Power TelevisionPower `json:"power,omitempty"`
}

// Actions a source can receive in status.requests.
const (
	screenWake  = "Wake"
	screenSleep = "Sleep"
)

// TelevisionCEC names the CECBus the TV is on.
type TelevisionCEC struct {
	Bus string `json:"bus"`
}

func (t *Television) bus() string {
	if t.Spec.CEC == nil {
		return ""
	}
	return t.Spec.CEC.Bus
}

// Clients register sources and write commands. The adapter that sends
// a command writes its result. The Deployment derives the wiring and
// device reports from the bus, displays and receivers.
type TelevisionStatus struct {
	Sources  map[string]TelevisionSource  `json:"sources,omitempty"`
	Requests map[string]TelevisionRequest `json:"requests,omitempty"`
	Commands *TelevisionCommands          `json:"commands,omitempty"`
	Results  *TelevisionResults           `json:"results,omitempty"`
	CEC      *TelevisionCECStatus         `json:"cec,omitempty"`
	Power    string                       `json:"power,omitempty"`
	// ActiveSource is the physical address from the last Active Source
	// message on the bus.
	ActiveSource string `json:"activeSource,omitempty"`
	// ActiveDisplay is the Display at ActiveSource, or empty when no
	// Display has that address.
	ActiveDisplay string `json:"activeDisplay,omitempty"`
	// PowerGeneration is the metadata.generation whose spec.power the
	// node workload applied. Every spec edit makes a new generation, so
	// the node workload applies each edit once, and a restart does not
	// apply one again.
	PowerGeneration int64               `json:"powerGeneration,omitempty"`
	Displays        []TelevisionDisplay `json:"displays,omitempty"`
	Conditions      []Condition         `json:"conditions,omitempty"`
}

type TelevisionSource struct {
	Ready          bool   `json:"ready"`
	Claim          string `json:"claim,omitempty"`
	AlternateClaim string `json:"alternateClaim,omitempty"`
}

type TelevisionRequest struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Cause  string `json:"cause"`
	At     string `json:"at"`
}

type TelevisionShowCommand struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Display string `json:"display"`
}

type TelevisionCommands struct {
	Show  *TelevisionShowCommand  `json:"show,omitempty"`
	Power *TelevisionPowerCommand `json:"power,omitempty"`
}

type TelevisionPowerCommand struct {
	ID      string  `json:"id"`
	At      string  `json:"at"`
	Power   string  `json:"power"`
	Display *string `json:"display,omitempty"`
}

type TelevisionResults struct {
	Show  *TelevisionPowerResult `json:"show,omitempty"`
	Power *TelevisionPowerResult `json:"power,omitempty"`
}

type TelevisionPowerResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
	Power  string `json:"power,omitempty"`
}

func (t *Television) powerCommand() *TelevisionPowerCommand {
	if t == nil || t.Status.Commands == nil {
		return nil
	}
	return t.Status.Commands.Power
}

func (t *Television) showCommand() *TelevisionShowCommand {
	if t == nil || t.Status.Commands == nil {
		return nil
	}
	return t.Status.Commands.Show
}

func (t *Television) commandID(entry string) string {
	if entry == "show" {
		if show := t.showCommand(); show != nil {
			return show.ID
		}
	} else if power := t.powerCommand(); power != nil {
		return power.ID
	}
	return ""
}

func (t *Television) result(entry string) *TelevisionPowerResult {
	if entry == "show" && t != nil && t.Status.Results != nil {
		return t.Status.Results.Show
	}
	return t.powerResult()
}

func (t *Television) powerResult() *TelevisionPowerResult {
	if t == nil || t.Status.Results == nil {
		return nil
	}
	return t.Status.Results.Power
}

func (t *Television) powerPending() bool {
	return t != nil && t.Spec.Power != "" && t.Status.PowerGeneration != t.Metadata.Generation
}

// TelevisionCECStatus is the TV as the bus's scan found it. A field
// that the TV did not report is absent.
type TelevisionCECStatus struct {
	PhysicalAddress string `json:"physicalAddress,omitempty"`
	LogicalAddress  int    `json:"logicalAddress"`
	OSDName         string `json:"osdName,omitempty"`
	Vendor          string `json:"vendor,omitempty"`
	CECVersion      string `json:"cecVersion,omitempty"`
}

// TelevisionDisplay is one Display whose picture reaches the TV, and
// the Receiver that the picture passes through, when there is one.
type TelevisionDisplay struct {
	Name            string        `json:"name"`
	PhysicalAddress string        `json:"physicalAddress"`
	Via             *EquipmentRef `json:"via,omitempty"`
}

// EquipmentRef names one object of this operator's group.
type EquipmentRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// discovered returns whether discovery created this Television: it has
// the discovered label and the same name as its bus. A labeled
// Television with another name belongs to a person, for example a copy
// of the discovered YAML.
func (t *Television) discovered() bool {
	return t.Metadata.Labels[discoveredLabel] != "" && t.Metadata.Name == t.bus()
}

// televisionFor returns the Television of a bus's TV. A bus has one TV,
// so when several Televisions name the bus, a declared one wins over a
// discovered one, and then the first by name wins.
func televisionFor(list []Television, bus string) *Television {
	var declared, discovered []*Television
	for index := range list {
		television := &list[index]
		if television.bus() != bus {
			continue
		}
		if television.discovered() {
			discovered = append(discovered, television)
		} else {
			declared = append(declared, television)
		}
	}
	for _, found := range [][]*Television{declared, discovered} {
		if len(found) > 0 {
			return slices.MinFunc(found, func(a, b *Television) int {
				return strings.Compare(a.Metadata.Name, b.Metadata.Name)
			})
		}
	}
	return nil
}
