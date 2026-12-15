package main

import (
	"errors"

	"github.com/liken-sh/liken/liken/machine"
)

var errFluxStorage = errors.New("keep machineState, systemA and systemB in spec.storage so every boot can check the Flux sync retirement records")

func fluxStorageDeclared(s machine.StorageSpec) bool {
	return s.MachineState != nil && s.SystemA != nil && s.SystemB != nil
}

// Init needs all three records even after Flux is disabled. Check
// the local files too, since a restored Machine can lack status.
func validateFluxStorage(s machine.StorageSpec, reported *machine.FluxSyncTransferStatus) error {
	if !fluxStorageDeclared(s) && ((reported != nil && reported.RetiredID != "") || localFluxRetirement()) {
		return errFluxStorage
	}
	return nil
}
