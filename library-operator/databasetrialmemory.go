package main

// databasetrialmemory.go is the memory of the containers of a trial. SQLite
// runs inside each program that opens a Database, and its memory counts for the
// container of the program. In a pod outside a trial, the container of the
// Corrosion agent has that memory, and a trial has no such container.

import "k8s.io/apimachinery/pkg/api/resource"

// databaseLimit is what a container of a trial may take beyond the number of
// the build. The numbers were measured with 1,750 films, 8,580 episodes, and
// 62,000 files, which is 380,000 rows. They are the anonymous memory, because
// the kernel can take the page cache back:
//
//   - A walk took up to 75 MiB, and up to 102 MiB on a real machine.
//   - The reporter took 47 MiB, and 74 MiB while two walks wrote.
//   - A phase took 20 MiB while it waited and 29 to 53 MiB when it read its gap.
//     The work of the phase comes on top.
//   - The close container took 32 MiB with no list to publish for a worker.
const databaseLimit = "128Mi"

// databaseRequest is what a container of a trial asks for beyond the number of
// the build. A Job has up to twelve of them, and most of them wait at any one
// time, so each asks for less than it can take.
const databaseRequest = "16Mi"

// databaseRequests has the containers that use more all the time.
var databaseRequests = map[string]string{scannerContainer: "64Mi", reporterContainer: "32Mi"}

// databaseHeadroom is how far GOMEMLIMIT is below the limit, as goMemoryHeadroom
// is elsewhere. The runtime does not count the memory of SQLite.
const databaseHeadroom = "64Mi"

// holdDatabase raises the memory of a container that opens the Database. The
// numbers that a Library names itself stay.
func holdDatabase(container *Container, named ContainerResources) {
	built := container.Resources
	more := firstNumber(databaseRequests[container.Name], databaseRequest)
	limit := firstNumber(named.Limits.Memory, sum(built.Limits["memory"], databaseLimit))
	request := firstNumber(named.Requests.Memory, sum(built.Requests["memory"], more))
	// The API server refuses a request above the limit, and a Library can name a
	// small limit alone.
	if asked := resource.MustParse(request); asked.Cmp(resource.MustParse(limit)) > 0 {
		request = limit
	}
	container.Resources = ResourceRequirements{
		Requests: map[string]string{"cpu": built.Requests["cpu"], "memory": request},
		Limits:   map[string]string{"memory": limit},
	}
	setEnv(container, goMemoryLimitVariable, goMemoryLimit(container.Resources, databaseHeadroom))
}

func sum(number, more string) string {
	total := resource.MustParse(number)
	total.Add(resource.MustParse(more))
	return total.String()
}
