package machine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/liken-sh/liken/liken/api"
)

// FluxSyncRetiredFile holds the transfer ID in machineState and at
// the root of each system slot. The slots survive a lost machineState.
const FluxSyncRetiredFile = "flux-sync-retired"

// ReadFluxRetirement returns the ID in machineState or a slot root.
// Only an absent file can mean this host still seeds Flux.
func ReadFluxRetirement(dir string) (string, error) {
	path := filepath.Join(dir, FluxSyncRetiredFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(string(raw), "\n")
	if !api.SyncTransferIDValid(id) {
		return "", fmt.Errorf("%s does not contain a Flux sync transfer ID", path)
	}
	return id, nil
}

// FluxSyncAck records that k3s reached READY on this boot after init
// retired its Flux sync manifests.
type FluxSyncAck struct {
	ID     string `json:"id"`
	BootID string `json:"bootID"`
}

const fluxSyncTransferFact = "fluxSyncTransfer"

func (t FactsTree) WriteFluxSyncTransfer(ack FluxSyncAck) error {
	if !api.SyncTransferIDValid(ack.ID) || ack.BootID == "" {
		return t.report(fmt.Errorf("a Flux transfer needs a transfer ID and boot ID"))
	}
	raw, err := json.Marshal(ack)
	if err != nil {
		return t.report(err)
	}
	return t.report(t.writeFact(fluxSyncTransferFact, string(raw)))
}

// ReadFluxSyncTransfer returns nil on a host that has yet to acknowledge.
func (t FactsTree) ReadFluxSyncTransfer() (*FluxSyncAck, error) {
	raw, err := os.ReadFile(filepath.Join(t.Dir, fluxSyncTransferFact))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ack FluxSyncAck
	if err := json.Unmarshal(raw, &ack); err != nil {
		return nil, err
	}
	if !api.SyncTransferIDValid(ack.ID) || ack.BootID == "" {
		return nil, fmt.Errorf("incomplete Flux sync transfer fact")
	}
	return &ack, nil
}
