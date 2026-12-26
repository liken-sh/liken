// The library operator is the media library layer of a liken cluster.
// It declares libraries as Kubernetes resources, keeps a catalog of
// what they hold, and draws that catalog on the screens the media
// operator plays to.
//
// One binary, with modes, the way the media operator's one image runs
// in several roles. With no argument it is the operator. The plans
// that add the scanners, the enricher, and the organizer add their
// roles as arguments here.
package main

import (
	"fmt"
	"os"
)

// version is set by the Dockerfiles with -ldflags "-X main.version=...".
// A build without the flag, such as go test, reports dev.
var version = "dev"

// The two builds of this program, as the images carry them. The full
// build runs the operator and every role. The pod build, built with the
// tag pod, runs every role but the operator, and every pod and Job the
// operator creates runs it (operate_pod.go says why).
const (
	operatorBinary = "/library-operator"
	podBinary      = "/library-operator-pod"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		// Each pod role is a case here. It runs its role and returns.
		case scanMode:
			runScan()
			return
		case cleanupMode:
			runCleanup()
			return
		case reportMode:
			runReport()
			return
		case confirmMode:
			runConfirm()
			return
		case factsMode:
			runFacts()
			return
		case closeMode:
			runClose()
			return
		case workerMode:
			runWorker()
			return
		case titlesFitMode:
			runTitlesFit()
			return
		case titlesPlaceMode:
			runTitlesPlace()
			return
		case progressMode:
			runProgress()
			return
		case jellyfinMode:
			runJellyfin()
			return
		case jellyfinBackfillMode:
			runJellyfinBackfill()
			return
		case catchupMode:
			runCatchup()
			return
		case progressExportMode:
			runProgressExport()
			return
		case progressImportMode:
			runProgressImport()
			return
		case progressCompareMode:
			runProgressCompare()
			return
		}
	}

	// A failure ends the process on purpose. The kubelet restarts the
	// pod with backoff, and the failure shows in kubectl instead of
	// hiding in a retry loop.
	if err := operate(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}
