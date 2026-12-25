package main

import (
	"errors"
	"fmt"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	volumeRefused = "SQLiteVolumeRefused"
	mountFailed   = "SQLiteMountFailed"
	stillFilling  = "SQLiteCopyStillFilling"
)

func (n *csiNode) warn(pod events.ObjectReference, reason, message string) {
	if len(validation.IsDNS1123Subdomain(pod.Name)) == 0 && len(validation.IsDNS1123Label(pod.Namespace)) == 0 && len(validation.IsDNS1123Label(pod.UID)) == 0 {
		n.events.Warning(pod, reason, message)
	}
}

func (n *csiNode) agentError(pod events.ObjectReference, database string, err error) error {
	code := codes.Unavailable
	advice := "The kubelet will retry. Check the agent in sqlite-operator-node on this node"
	var problem *mounts.Error
	if errors.As(err, &problem) {
		switch problem.Reason {
		case mounts.NoSuchDatabase:
			code = codes.NotFound
			advice = "Check the Database name in the pod's namespace"
		case mounts.BeingDeleted:
			code = codes.FailedPrecondition
			advice = "Delete the workload that uses it. The deletion waits until no pod has the volume"
		case mounts.SchemaNotAccepted:
			code = codes.FailedPrecondition
			advice = "Check the schema in the Database status"
		case mounts.CopyDamaged:
			code = codes.DataLoss
			advice = "Check the DatabaseCopy status before replacing any files"
		case mounts.StillSafeToRemove:
			advice = "The kubelet will retry. Check that the node reaches the API server"
		case mounts.StillFilling:
			advice = "The kubelet will retry. Check peer connectivity if the copy does not fill"
		}
	}
	n.warn(pod, mountFailed, fmt.Sprintf("Could not mount Database %s. %s. %s", database, err, advice))
	return status.Errorf(code, "mounting Database %s: %v", database, err)
}
