package main

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

var catalogPath = hardware.CatalogPath

const inventoryCurrentCondition = "InventoryCurrent"

type inventoryMemory struct {
	catalog hardware.CatalogReader
	last    machine.HardwareStatus
}

type inventoryErrors struct {
	buses, delivery, disks, catalog, serial error
}

func (e *inventoryErrors) applyDisks(entries []machine.DiskSettings, facts *machine.MachineStatus, report *machine.HardwareStatus, out *passOutcome, mem *requestSizeMemory) diskSettingsResult {
	disks, err := hardware.DiscoverBlockDevices(sysBlockRoot())
	result := diskSettingsResult{readErr: err}
	if err == nil {
		if facts != nil {
			// Staging needs to distinguish an empty walk from a failed
			// read. Keep that marker local. In status it would produce
			// an empty hardware object on every pass when an older
			// schema prunes the observation times.
			facts.Hardware.BlockDevices = disks
			if disks == nil {
				facts.Hardware.BlockDevices = []machine.BlockDevice{}
			}
		}
		result = applyDiskSettings(sysBlockRoot(), entries, facts, out, mem)
	}
	if result.readErr != nil {
		e.disks = result.readErr
		if facts != nil {
			facts.Hardware.BlockDevices = nil
		}
		return result
	}
	if out != nil {
		out.requestSizes = result.applied
	}
	report.BlockDevices = result.requestSizesInEffect(disks)
	return result
}

func (e inventoryErrors) canSuggest() bool {
	return e.catalog == nil && e.buses == nil && e.serial == nil
}

// Before a serial attachment takes effect, the host still needs the
// suggestion. DRA already protects the tty at that point (serioInEffect).
func (e *inventoryErrors) reportDevices(buses []hardware.Device, mem *inventoryMemory, report *machine.HardwareStatus, stored machine.HardwareStatus, attached []machine.SerioAttachment, now time.Time) {
	catalog, err := mem.catalog.Read(catalogPath)
	e.catalog = err
	if e.canSuggest() {
		report.Unclaimed = driverSuggestions(catalog, buses, attached)
	}
	report.InventoryTimes = machine.InventoryTimes{
		BlockDevicesObservedAt: &now,
		UnclaimedObservedAt:    &now,
		DevicesObservedAt:      &now,
	}
	e.retainFailed(report, stored, mem)
}

// The pass can start from an old Machine after a failed read. A status
// conflict then supplies a newer copy. For a failed view, keep its list
// from the server. A later successful check that needed no status write
// supplies a better observation time only if it saw the same list.
func (e inventoryErrors) retainFailed(report *machine.HardwareStatus, stored machine.HardwareStatus, mem *inventoryMemory) {
	var last machine.HardwareStatus
	if mem != nil {
		last = mem.last
	}
	observed := func(same bool, local, published *time.Time) *time.Time {
		if same && local != nil && (published == nil || local.After(*published)) {
			return local
		}
		return published
	}
	if e.disks != nil {
		report.BlockDevices = stored.BlockDevices
		same := reflect.DeepEqual(last.BlockDevices, stored.BlockDevices)
		report.BlockDevicesObservedAt = observed(same, last.BlockDevicesObservedAt, stored.BlockDevicesObservedAt)
	}
	if !e.canSuggest() {
		report.Unclaimed = stored.Unclaimed
		same := reflect.DeepEqual(last.Unclaimed, stored.Unclaimed)
		report.UnclaimedObservedAt = observed(same, last.UnclaimedObservedAt, stored.UnclaimedObservedAt)
	}
	if e.buses != nil || e.delivery != nil {
		report.DevicesObservedAt = observed(true, last.DevicesObservedAt, stored.DevicesObservedAt)
	}
}

// The CRD keys driver suggestions by modalias. Identical devices can
// share a modalias. Keep the final entry for each key, as the facts
// tree does when init writes the boot snapshot.
func driverSuggestions(catalog *hardware.Catalog, buses []hardware.Device, attached []machine.SerioAttachment) []machine.UnclaimedDevice {
	all := catalog.Unclaimed(buses, attached)
	unique := all[:0]
	for i, device := range all {
		if i+1 == len(all) || all[i+1].Modalias != device.Modalias {
			unique = append(unique, device)
		}
	}
	return unique
}

func (e inventoryErrors) condition(out *passOutcome) api.Condition {
	// A hotplug can remove an entry while sysfs is being read. The
	// catalog is static for the boot. A failed facts read has already
	// requested a retry.
	out.failSoon("reading the device buses", e.buses)
	out.failSoon("reading device delivery", e.delivery)
	out.failSoon("reading the disks", e.disks)
	out.fail("reading the driver catalog", e.catalog)

	var failures []string
	record := func(source string, err error) {
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", source, err))
		}
	}
	record("device buses", e.buses)
	record("device delivery", e.delivery)
	record("disks", e.disks)
	record("driver catalog", e.catalog)
	record("host serial declarations", e.serial)
	if len(failures) > 0 {
		return convergenceUnknown(inventoryCurrentCondition, "InventoryIncomplete", "Cannot refresh the hardware inventory. Failed to read "+strings.Join(failures, "; "))
	}
	return converged(inventoryCurrentCondition, "InventoryObserved", "The operator read the hardware inventory")
}
