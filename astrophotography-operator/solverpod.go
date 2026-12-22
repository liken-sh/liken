package main

// The workload of a Solver: a one-replica Deployment and a Service in
// the Solver's namespace. The pod runs this binary in its solver mode,
// beside plate-solver with the star catalog.

import (
	"path"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const roleSolver = "solver"

// The image of a catalog has the file catalog.bin in its root, and the pod
// mounts the image at catalogDir.
const (
	catalogVolume = "catalog"
	catalogDir    = "/catalog"
	catalogFile   = "catalog.bin"
)

// solverName is the name of a Solver's Deployment and Service. The CRD
// limits a Solver's name to 56 characters so that this name fits in a
// 63-character Service name.
func solverName(solver string) string { return solver + "-solver" }

func solverWorkload(s *astrophotography.Solver, images podImages) workload {
	name, namespace := solverName(s.Metadata.Name), s.Metadata.Namespace
	labels := workloadLabels(roleSolver, s.Metadata.Name)
	owners := owner(astrophotography.APIVersion, astrophotography.SolverKind.Name, s.Metadata.Name, s.Metadata.UID)
	serve := container{
		Name:            "solver",
		Image:           images.operator,
		Args:            []string{"solver", "--plate-solver", plateSolverSocket},
		Ports:           []containerPort{{Name: "http", ContainerPort: solver.Port}},
		SecurityContext: restricted(),
		VolumeMounts:    []volumeMount{plateSolverMount},
		// The response needs an answer of plate-solver, so a ready pod has
		// its catalog open.
		ReadinessProbe: &probe{HTTPGet: &httpGet{Path: solver.PathCatalog, Port: "http"}, PeriodSeconds: 10, TimeoutSeconds: 5},
		Resources:      &resources{Requests: map[string]string{"cpu": "10m", "memory": "32Mi"}},
	}
	d := &deployment{
		APIVersion: "apps/v1", Kind: "Deployment",
		Metadata: metaOf(name, namespace, labels, owners),
		Spec: deploymentSpec{
			Replicas: int32Pointer(1),
			Selector: labelSelector{MatchLabels: labels},
			// Recreate stops the old pod first. With a rolling update, the
			// pod of the old catalog would keep the Solver Ready while the
			// new catalog can't be pulled, and nothing would say so.
			Strategy: strategy{Type: "Recreate"},
			Template: podTemplate{
				Metadata: metaOf("", "", labels, nil),
				Spec: podSpec{
					EnableServiceLinks:           boolPointer(false),
					AutomountServiceAccountToken: boolPointer(false),
					SecurityContext:              workloadSecurity(),
					InitContainers: []container{plateSolverSidecar(images.plateSolver,
						[]string{"--socket", plateSolverSocket, "--catalog", path.Join(catalogDir, catalogFile)},
						volumeMount{Name: catalogVolume, MountPath: catalogDir})},
					Containers: []container{serve},
					Volumes: []volume{
						plateSolverVolume,
						{Name: catalogVolume, Image: &imageVolume{Reference: s.Spec.Catalog.Image}},
					},
				},
			},
		},
	}
	svc := &service{
		APIVersion: "v1", Kind: "Service",
		Metadata: metaOf(name, namespace, labels, owners),
		Spec:     serviceSpec{Selector: labels, Ports: []servicePort{{Name: "http", Port: solver.Port, TargetPort: "http"}}},
	}
	return workload{deployment: d, service: svc}
}

func solverEndpoint(namespace, service string) observatory.Endpoint {
	return observatory.Endpoint{Service: service, Host: service + "." + namespace + ".svc", Port: solver.Port}
}
