package main

import (
	"fmt"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	podNamespace = "csi.storage.k8s.io/pod.namespace"
	podName      = "csi.storage.k8s.io/pod.name"
	podUID       = "csi.storage.k8s.io/pod.uid"
	ephemeral    = "csi.storage.k8s.io/ephemeral"
)

func podOf(attrs map[string]string) events.ObjectReference {
	return events.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: attrs[podNamespace], Name: attrs[podName], UID: attrs[podUID]}
}

func (n *csiNode) attributes(req *csi.NodePublishVolumeRequest, pod events.ObjectReference) (mounts.MountRequest, error) {
	attrs := req.GetVolumeContext()
	in := mounts.MountRequest{Namespace: pod.Namespace, PodUID: pod.UID, Database: attrs["database"]}
	switch {
	case req.GetVolumeId() == "" || len(req.GetVolumeId()) > 1024:
		return in, fmt.Errorf("expected a volume_id of 1 to 1024 bytes")
	case req.GetVolumeCapability().GetMount() == nil || req.GetStagingTargetPath() != "":
		return in, fmt.Errorf("only inline filesystem volumes are supported")
	case attrs[ephemeral] != "true":
		return in, fmt.Errorf("inline volumes require %s=true", ephemeral)
	case len(validation.IsDNS1123Label(pod.Namespace)) > 0:
		return in, fmt.Errorf("expected a namespace in %s", podNamespace)
	case len(validation.IsDNS1123Subdomain(pod.Name)) > 0:
		return in, fmt.Errorf("expected a pod name in %s", podName)
	case pod.UID == "" || pod.UID != n.podUID(req.TargetPath):
		return in, fmt.Errorf("target_path must be a kubelet CSI mount for %s", podUID)
	case len(validation.IsDNS1123Subdomain(in.Database)) > 0:
		return in, fmt.Errorf("database %q must be a Database name", in.Database)
	}
	for key, value := range attrs {
		switch key {
		case ephemeral, podUID, podNamespace, podName, "csi.storage.k8s.io/serviceAccount.name", "database":
		case "waitForData":
			d, err := time.ParseDuration(value)
			if err != nil || d < 0 {
				return in, fmt.Errorf("waitForData %q must be a nonnegative duration such as 30s", value)
			}
			in.WaitForDataSeconds = seconds(d)
			if in.WaitForDataSeconds > mounts.MaxWaitSeconds {
				return in, fmt.Errorf("waitForData %q leaves no time for the agent response", value)
			}
		default:
			return in, fmt.Errorf("unknown volume attribute %q, use database and waitForData", key)
		}
	}
	return in, nil
}

// The protocol carries whole seconds. Preserve small positive waits.
func seconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d-1)/time.Second) + 1
}
