package main

// plate-solver finds the stars of a frame, and where a list of stars is on
// the sky. It is a program of its own, from celestial/plate-solver. It runs
// as a native sidecar in each worker's pod, where it reads the frames of
// the outbox, and in each solver's pod, where it reads the star catalog.
// The operator's binary in the same pod asks it over a Unix socket.
//
// A native sidecar is an init container with the restartPolicy Always. The
// kubelet starts the other container after its startup probe passes, and
// restarts it alone when it ends.

import "path"

const (
	plateSolverName   = "plate-solver"
	plateSolverSocket = "/run/plate-solver/plate-solver.sock"
)

// plateSolverVolume holds the socket, which both containers mount.
var (
	plateSolverVolume = volume{Name: plateSolverName, EmptyDir: &emptyDir{}}
	plateSolverMount  = volumeMount{Name: plateSolverName, MountPath: path.Dir(plateSolverSocket)}
)

// plateSolverSidecar returns the container of plate-solver that reads its
// data, the outbox or the catalog, from mount.
func plateSolverSidecar(image string, args []string, mount volumeMount) container {
	mount.ReadOnly = true
	return container{
		Name: plateSolverName, Image: image, Args: args,
		RestartPolicy:   "Always",
		SecurityContext: restricted(),
		VolumeMounts:    []volumeMount{plateSolverMount, mount},
		StartupProbe: &probe{
			Exec:          &execAction{Command: []string{"/plate-solver", "ready"}},
			PeriodSeconds: 1, FailureThreshold: 30,
		},
		// The container's status then has the last lines of its log when it
		// ends with an error, and a Solver's Ready condition shows them.
		TerminationMessagePolicy: "FallbackToLogsOnError",
		// The largest frame and the largest solve fit in the memory limit,
		// by plate-solver's README. A question uses every CPU for some
		// seconds and then none, so there is no CPU limit.
		Resources: &resources{
			Requests: map[string]string{"cpu": "50m", "memory": "256Mi"},
			Limits:   map[string]string{"memory": "512Mi"},
		},
	}
}
