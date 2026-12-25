package main

import (
	"errors"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// One pass uses the same driver binding for the unclaimed report,
// the slice and prepared claims. Only a complete walk can replace
// the slice or confirm an unplug. A claim needs a complete delivery
// for its own device even when the slice still lists it.
type deviceInventory struct {
	buses       []hardware.Device
	busErr      error
	deliveryErr error

	all        []hardware.Device
	byName     map[string]hardware.Device
	deliveries map[string]hardware.Delivery
	virtual    []kubernetes.SliceDevice
}

func readDeviceInventory(sysRoot string) deviceInventory {
	var i deviceInventory
	virtualization, virtualizationErr := virtualizationSliceDevices(sysRoot, sysctlRoot)
	router, routerErr := midiRouterDevices(sysRoot)
	i.virtual, i.deliveryErr = append(virtualization, router...), errors.Join(virtualizationErr, routerErr)
	buses, err := hardware.ReadBuses(sysRoot, draNaming())
	i.buses, i.busErr = buses.Devices, err
	all, err := buses.Inventory(sysRoot)
	if err != nil {
		i.deliveryErr = errors.Join(i.deliveryErr, err)
	}
	reserved, err := reservedNodes(sysRoot)
	if err != nil {
		i.deliveryErr = errors.Join(i.deliveryErr, err)
		return i
	}
	i.all = all
	i.byName = make(map[string]hardware.Device, len(all))
	i.deliveries = make(map[string]hardware.Delivery, len(all))
	for _, d := range all {
		name := deviceName(d)
		i.byName[name] = d
		delivery, err := hardware.ReadDelivery(sysRoot, d)
		if err == nil {
			delivery, err = addBluetoothNodes(sysRoot, d, withoutReserved(delivery, reserved))
		}
		if err != nil {
			if i.deliveryErr == nil {
				i.deliveryErr = err
			}
			continue
		}
		i.deliveries[name] = delivery
	}
	return i
}

func (i deviceInventory) err() error {
	return errors.Join(i.busErr, i.deliveryErr)
}
