package machine

import (
	"reflect"
	"slices"
)

// HostChange describes what the running machine can apply. A reorder
// can accompany a live load. It remains visible in the next comparison
// because a load appends to the running order.
type HostChange int

const (
	HostUnknown HostChange = iota
	HostUnchanged
	HostNextBoot
	HostLiveLoad
	HostReboot
)

type HostChanges struct {
	Kind         HostChange
	AddedModules []string
	AddedSerio   []SerioAttachment
	RemovalsOnly bool
	Differences  []string
}

// CompareHost uses the same boot record in init and machine-operator.
// The operator separately validates what the API asked it to stage.
func CompareHost(spec MachineSpec, boot BootStatus) HostChanges {
	switch {
	case boot.ManifestSource == "":
		return HostChanges{Differences: []string{"The machine has no boot manifest record"}}
	case boot.Network == nil:
		return HostChanges{Differences: []string{"The machine has no network record for this boot"}}
	case !knownSettings(spec):
		return HostChanges{Differences: []string{"The spec contains settings whose effect on this boot is unknown"}}
	}

	storage := StorageDrift(spec.Storage, boot.Storage)
	network := NetworkDrift(spec.Network, boot.Network)
	limits := RlimitDrift(spec.Rlimits, boot.Rlimits)
	parameters := ModuleParameterDrift(spec.Modules, boot.Modules, spec.ModuleParameters, boot.ModuleParameters)
	order := ModuleOrderDrift(spec.Modules, boot.Modules)
	added, removed := ModuleSetDiff(spec.Modules, boot.Modules)
	attachments, detached := SerioSetDiff(spec.Serio, boot.Serio)
	c := HostChanges{
		AddedModules: sharedOrder(spec.Modules, sharedModules(spec.Modules, added)),
		AddedSerio:   attachments,
		Differences: slices.Concat(storage, network, moduleDifferences(added, removed), parameters,
			serioDifferences(attachments, detached), limits, order),
	}
	switch {
	case len(storage) != 0 || len(network) != 0 || len(limits) != 0 || len(parameters) != 0:
		c.Kind = HostReboot
	case len(removed) != 0 || len(detached) != 0:
		c.RemovalsOnly = len(added) == 0 && len(attachments) == 0
		c.Kind = HostReboot
	case len(added) != 0 || len(attachments) != 0:
		c.Kind = HostLiveLoad
	case len(order) != 0:
		c.Kind = HostNextBoot
	default:
		c.Kind = HostUnchanged
	}
	return c
}

// Leave a new field in the remainder until we know whether the host
// reads it at boot. Otherwise adding a driver could prove that field
// before anything applied it.
func knownSettings(s MachineSpec) bool {
	s.Network.Country, s.Network.Interfaces, s.Network.HostEntries = "", nil, nil
	s.Storage = StorageSpec{}
	s.Modules, s.ModuleParameters, s.Serio, s.Rlimits = nil, nil, nil, nil
	s.Sysctls, s.NodeLabels, s.NodeTaints, s.Disks, s.RebootPolicy = nil, nil, nil, nil, ""
	return reflect.ValueOf(s).IsZero()
}
