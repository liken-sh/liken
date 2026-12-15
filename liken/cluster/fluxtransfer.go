package cluster

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/liken/api"
)

// InterruptedTrialReason distinguishes an unpromoted attempt from a
// document that failed validation. Only a transfer with no other
// changes can safely retry an interrupted trial.
const InterruptedTrialReason = "the last boot ran this staged cluster document and never joined the cluster under it"

// FluxSyncTransfer identifies the two existing Flux objects and the
// machines that must stop seeding them before the operator takes over.
// The UID of each Machine distinguishes a replacement from its predecessor.
type FluxSyncTransfer struct {
	ID        string            `json:"id"`
	Machines  map[string]string `json:"machines"`
	SourceUID string            `json:"sourceUID"`
	SyncUID   string            `json:"syncUID"`
}

func (t *FluxSyncTransfer) Validate() error {
	if t == nil {
		return nil
	}
	if !api.SyncTransferIDValid(t.ID) {
		return fmt.Errorf("id must be a lowercase UUID")
	}
	if strings.TrimSpace(t.SourceUID) == "" || strings.TrimSpace(t.SyncUID) == "" {
		return fmt.Errorf("sourceUID and syncUID must identify the two Flux objects")
	}
	if len(t.Machines) == 0 {
		return fmt.Errorf("machines must name at least one participant")
	}
	for name, uid := range t.Machines {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(uid) == "" {
			return fmt.Errorf("each machine must have a name and UID")
		}
	}
	return nil
}
