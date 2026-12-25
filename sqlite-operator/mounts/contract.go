// Package mounts connects the privileged node plugin to its local agent.
package mounts

import (
	"context"
	"errors"
	"time"
)

const Socket = "/run/sqlite-operator/mounts.sock"

// Agent prepares copies and waits for confirmation of local edits. Both
// calls must return on context cancellation. Use *Error for a refusal.
type Agent interface {
	Mount(context.Context, MountRequest) (MountResponse, error)
	Release(context.Context, ReleaseRequest) (ReleaseResponse, error)
}

type MountRequest struct {
	Namespace          string `json:"namespace"`
	Database           string `json:"database"`
	PodUID             string `json:"podUID"`
	WaitForDataSeconds int64  `json:"waitForDataSeconds"`
}

type MountResponse struct {
	DatabaseUID string `json:"databaseUID"`
	Directory   string `json:"directory"`
	// Filling is whether the copy never had the data of the others yet.
	Filling bool `json:"filling,omitempty"`
}

type ReleaseRequest struct {
	DatabaseUID string `json:"databaseUID"`
	WaitSeconds int64  `json:"waitSeconds"`
}

type ReleaseResponse struct {
	Unsent int64 `json:"unsent"`
}

const (
	NoSuchDatabase    = "NoSuchDatabase"
	BeingDeleted      = "DatabaseBeingDeleted"
	SchemaNotAccepted = "SchemaNotAccepted"
	CopyDamaged       = "CopyDamaged"
	StillFilling      = "StillFilling"
	StillSafeToRemove = "StillSafeToRemove"
	Unavailable       = "Unavailable"
)

type Error struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Reason + ": " + e.Message }

const maxBody = 16 << 10

// MaxRelease is the limit of the handler and of the saved drain deadline.
const MaxRelease = 4 * time.Minute

// MaxWaitSeconds leaves room for the response without overflowing a duration.
const MaxWaitSeconds = (1<<63 - 1 - int64(overhead)) / int64(time.Second)

// Allow time for setup and the reply even when the requested wait is zero.
const overhead = 10 * time.Second

func budget(seconds int64) (time.Duration, error) {
	if seconds < 0 || seconds > MaxWaitSeconds {
		return 0, errors.New("wait must fit in a nonnegative duration with time for a reply")
	}
	return time.Duration(seconds)*time.Second + overhead, nil
}
