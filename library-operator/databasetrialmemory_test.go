package main

import (
	"testing"
	"testing/synctest"
)

// memoryOf is the request, the limit, and the soft limit of a container.
func memoryOf(container Container) [3]string {
	return [3]string{container.Resources.Requests["memory"], container.Resources.Limits["memory"],
		envOf(container)[goMemoryLimitVariable]}
}

// The first trial on real machines ended here: the kernel killed the reporter
// at 64Mi, two seconds after its start.
func TestTheContainersOfATrialHaveTheMemoryOfSQLite(t *testing.T) {
	cases := []struct {
		name  string
		named LibraryContainers
		want  map[string][3]string
	}{
		{"a Library that names nothing", LibraryContainers{}, map[string][3]string{
			scannerContainer:     {"96Mi", "256Mi", "192MiB"},
			arrivalContainerName: {"48Mi", "192Mi", ""},
			factProbe:            {"48Mi", "640Mi", ""},
			closeMode:            {"48Mi", "192Mi", "128MiB"},
			reporterContainer:    {"64Mi", "192Mi", ""},
		}},
		{"the numbers of a Library win", LibraryContainers{
			Scan:    ContainerResources{Requests: ContainerRequests{Memory: "300Mi"}, Limits: ContainerLimits{Memory: "1Gi"}},
			Arrival: ContainerResources{Limits: ContainerLimits{Memory: "40Mi"}},
		}, map[string][3]string{
			scannerContainer:     {"300Mi", "1Gi", "960MiB"},
			arrivalContainerName: {"40Mi", "40Mi", ""},
			closeMode:            {"48Mi", "192Mi", "128MiB"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster, operator := houseOfTrial(t, testTrialDatabase)
				cluster.libraries["movies"].Spec.Containers = c.named
				operator.pass()
				reported(t, operator, trialBase(testTrialDatabase))
				passes(operator)

				got := map[string][3]string{}
				for _, container := range cluster.heldPod("house-catalog-trial").Spec.Containers {
					got[container.Name] = memoryOf(container)
				}
				for _, container := range cluster.heldJobs()[0].Spec.Template.Spec.Containers {
					got[container.Name] = memoryOf(container)
				}
				for name, want := range c.want {
					if got[name] != want {
						t.Errorf("%s has the request, limit, and soft limit %q, want %q", name, got[name], want)
					}
				}
			})
		})
	}
}
