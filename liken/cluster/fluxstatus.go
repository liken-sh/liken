package cluster

// Approval lets a machine retire its file. Activation lets the elected
// operator stamp the original pair. Until it has adopted both objects,
// a missing UID is a conflict and cannot authorize a replacement.
type FluxSyncTransferStatus struct {
	ApprovedID string `json:"approvedID,omitempty"`
	ActiveID   string `json:"activeID,omitempty"`
	AdoptedID  string `json:"adoptedID,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	PodUID     string `json:"podUID,omitempty"`
}

// Consistent reports whether each decision follows its prerequisite
// and names this request. An empty status still needs approval.
func (s FluxSyncTransferStatus) Consistent(id string) bool {
	if id == "" || (s.ApprovedID != "" && s.ApprovedID != id) {
		return false
	}
	if s.ActiveID != "" && (s.ActiveID != id || s.ApprovedID != id) {
		return false
	}
	return s.AdoptedID == "" || (s.AdoptedID == id && s.ActiveID == id)
}
