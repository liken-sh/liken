// The library operator is the media library layer of a liken cluster.
// It declares libraries as Kubernetes resources, keeps a catalog of
// what they hold, and draws that catalog on the screens the media
// operator plays to.
//
// The pods and Jobs that it creates run the program in programs/, the workers
// of the heavy facts, and the media browser.
package main

import (
	"fmt"
	"os"
)

// version is set by the Dockerfiles with -ldflags "-X main.version=...".
// A build without the flag, such as go test, reports dev.
var version = "dev"

func main() {
	// A failure ends the process on purpose. The kubelet restarts the
	// pod with backoff, and the failure shows in kubectl instead of
	// hiding in a retry loop.
	if err := operate(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}
