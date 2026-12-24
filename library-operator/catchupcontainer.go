package main

// The catchup container is the readiness of a durable copy of a store
// (library-operator plan 103). The agent image is distroless and holds
// the corrosion binary alone, and the verdict needs readings over time,
// which an exec probe, a new process on each run, cannot keep. So a
// container of this operator's own image reads its agent over the pod's
// loopback and serves the verdict, and the kubelet probes it.

import (
	"strconv"
	"time"
)

// The container's name, the argument that selects its role, and the port
// and path it serves the verdict on.
const (
	catchupContainer = "catchup"
	catchupMode      = "catchup"
	catchupPort      = 8790
	catchupPortName  = "catchup"
	catchupReadyPath = "/ready"
)

// The variable that tells the reporter and the progress role, which run in
// copy 0 of their stores, where their own pod's verdict answers, and that
// address. The reporter waits for the verdict before its first report of
// each Library, and both wait for it before each publish of the totals
// (copytotals.go). It is set only where the store has two or more copies,
// because a store of one copy runs no catchup container.
const (
	catchupReadyVariable = "LIBRARY_CATCHUP_READY"
	catchupReadyURL      = "http://127.0.0.1:8790" + catchupReadyPath
)

// The thresholds of the verdict. They are constants of the operator and
// travel in the container's arguments, so a change to one is a change of
// template and every copy takes it on its next replacement.
//
// The quiet threshold is far above a steady copy's rate of sync changes,
// including the rate while a walk writes, and far below a refill's.
const (
	catchupMaxGaps      = 5
	catchupMaxQueue     = 100
	catchupQuietChanges = 100
	catchupNoPeerWait   = 10 * time.Minute
	catchupCeiling      = 45 * time.Minute
)

// The flags that carry the thresholds and the agent's two addresses.
const (
	catchupAPIFlag          = "--api"
	catchupMetricsFlag      = "--metrics"
	catchupMaxGapsFlag      = "--max-gaps"
	catchupMaxQueueFlag     = "--max-queue"
	catchupQuietChangesFlag = "--quiet-changes"
	catchupNoPeerWaitFlag   = "--no-peer-wait"
	catchupCeilingFlag      = "--ceiling"
)

// The address of the progress agent's metrics on the pod network. The
// progress configuration opens no metrics port, so a durable progress
// copy opens one through the agent's environment, on a port of its own
// so a pod that runs both agents could serve both.
const (
	progressMetricsPort     = 9091
	progressMetricsPortName = "progress-corro"
	progressMetricsVariable = "TELEMETRY__PROMETHEUS__ADDR"
)

// The loopback address of each agent's metrics, which the catchup
// container and a Job's wait read.
func agentMetricsURL(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/metrics"
}

// The arguments that carry the thresholds into the catchup role.
func catchupArgs(api, metrics string) []string {
	return []string{
		catchupAPIFlag + "=" + api,
		catchupMetricsFlag + "=" + metrics,
		catchupMaxGapsFlag + "=" + strconv.Itoa(catchupMaxGaps),
		catchupMaxQueueFlag + "=" + strconv.Itoa(catchupMaxQueue),
		catchupQuietChangesFlag + "=" + strconv.Itoa(catchupQuietChanges),
		catchupNoPeerWaitFlag + "=" + catchupNoPeerWait.String(),
		catchupCeilingFlag + "=" + catchupCeiling.String(),
	}
}

// catchupSidecar builds the catchup container of one durable copy, for
// the agent whose API and metrics it reads.
//
// The readinessProbe is an httpGet of the verdict. The container answers
// 503 while the copy is behind, so the kubelet marks the container not
// ready, and a PodDisruptionBudget over the copies counts the pod as
// unhealthy. The kubelet's Unhealthy Event carries the line the
// container answers with, which names the state.
func catchupSidecar(image, api, metrics string) Container {
	return Container{
		Name:    catchupContainer,
		Image:   image,
		Command: []string{podBinary, catchupMode},
		Args:    catchupArgs(api, metrics),
		Ports: []ContainerPort{
			{Name: catchupPortName, ContainerPort: catchupPort},
		},
		ReadinessProbe: &Probe{
			HTTPGet:          &HTTPGetAction{Path: catchupReadyPath, Port: catchupPort},
			PeriodSeconds:    10,
			TimeoutSeconds:   2,
			FailureThreshold: 3,
		},
		Resources: ResourceRequirements{
			Requests: map[string]string{"cpu": scannerCPURequest, "memory": scannerMemoryRequest},
			Limits:   map[string]string{"memory": scannerMemoryLimit},
		},
		SecurityContext: unprivileged(),
	}
}
