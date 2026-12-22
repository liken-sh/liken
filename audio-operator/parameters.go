package main

// Reading the parameters that a claim or its DeviceClass sets for this
// driver.
//
// Kubernetes calls them opaque: the API server stores them without
// parsing, and the scheduler copies them into the claim's allocation. So
// this driver is the first program that can find a mistake in them.

import (
	"encoding/json"
	"fmt"
)

const (
	codecParameter    = "codec"
	realtimeParameter = "realtime"
)

// AllocatedConfig is one entry of status.allocation.devices.config, in
// which the scheduler combines the config of the claim and of its
// DeviceClass. An entry with no requests applies to every request of the
// claim. Source is configFromClaim or configFromClass.
type AllocatedConfig struct {
	Source   string              `json:"source"`
	Requests []string            `json:"requests"`
	Opaque   *OpaqueDeviceConfig `json:"opaque"`
}

// The values of AllocatedConfig.Source. The driver tells the entries of
// a claim and of a class apart by Source and not by the order of the
// list, because the allocator sets that order and no API guarantees it.
const (
	configFromClaim = "FromClaim"
	configFromClass = "FromClass"
)

// OpaqueDeviceConfig holds the parameters for one driver. A claim that
// pairs a screen with its speakers has entries for each driver, and
// each driver reads only the entries with its own Driver name.
type OpaqueDeviceConfig struct {
	Driver     string          `json:"driver"`
	Parameters json.RawMessage `json:"parameters"`
}

// claimParameters is what the config entries of one allocation set, for
// each request. An entry changes only the parameters that it names, so a
// claim that selects a codec keeps the realtime of its class.
type claimParameters struct {
	codecs   codecSelection
	realtime realtimeSelection
}

// realtimeSelection has the requests whose DeviceClass allows realtime
// priority. The name "" stands for every request.
type realtimeSelection map[string]bool

func (s realtimeSelection) forRequest(request string) bool {
	return s[""] || s[request]
}

// readClaimParameters reads each of this driver's config entries in an
// allocation. An entry for another driver is skipped, because that
// driver validates it. Parameters that entryParameters refuses fail the
// read, from the DeviceClass as well as from the claim.
func readClaimParameters(config []AllocatedConfig) (claimParameters, error) {
	read := claimParameters{realtime: realtimeSelection{}}
	for _, entry := range config {
		if entry.Opaque == nil || entry.Opaque.Driver != DriverName {
			continue
		}
		parameters, err := entryParameters(entry)
		if err != nil {
			return claimParameters{}, err
		}
		requests := entry.Requests
		if len(requests) == 0 {
			requests = []string{""}
		}
		for _, request := range requests {
			if parameters.codec != "" {
				read.codecs.record(request, codecChoice{
					Codec:     parameters.codec,
					FromClaim: entry.Source == configFromClaim,
				})
			}
			if parameters.realtime {
				read.realtime[request] = true
			}
		}
	}
	return read, nil
}

type driverParameters struct {
	codec    string
	realtime bool
}

// entryParameters returns the parameters of one opaque entry. A key that
// the driver does not know is an error, because a typo that the driver
// ignored would play the wrong codec with no message.
//
// Only a DeviceClass can set realtime. Realtime priority lets a pod keep
// a CPU from other programs, and anyone who may create a claim could
// take it if the claim's own entry counted. Only the cluster's owner
// writes a class. The check accepts the one known source of a class, so
// that an entry from a source that a later Kubernetes adds is refused.
func entryParameters(entry AllocatedConfig) (driverParameters, error) {
	owner := "claim"
	if entry.Source == configFromClass {
		owner = "DeviceClass"
	}
	if len(entry.Opaque.Parameters) == 0 {
		return driverParameters{}, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(entry.Opaque.Parameters, &values); err != nil {
		return driverParameters{}, fmt.Errorf("the %s's %s parameters are not an object: %w", owner, DriverName, err)
	}
	parameters := driverParameters{}
	for key, value := range values {
		switch key {
		case codecParameter:
			if err := json.Unmarshal(value, &parameters.codec); err != nil {
				return driverParameters{}, fmt.Errorf("the %s's %s parameter is not a string: %s", owner, key, value)
			}
		case realtimeParameter:
			if entry.Source != configFromClass {
				return driverParameters{}, fmt.Errorf("the claim sets the %s parameter %q, which only a DeviceClass can set; "+
					"remove it from the claim, and request the device through a DeviceClass that sets it", DriverName, key)
			}
			if err := json.Unmarshal(value, &parameters.realtime); err != nil {
				return driverParameters{}, fmt.Errorf("the %s's %s parameter is not true or false: %s", owner, key, value)
			}
		default:
			return driverParameters{}, fmt.Errorf("the %s's %s parameters name %q, and this driver reads only %q and %q",
				owner, DriverName, key, codecParameter, realtimeParameter)
		}
	}
	return parameters, nil
}
