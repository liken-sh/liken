//go:build pod

package main

import (
	"context"
	"fmt"
	"os"
)

// campaignSigner exits, because the pod build leaves out the leader
// election that the signer runs behind. The api image runs the full
// build.
func campaignSigner(context.Context, string, string, func(string), func(context.Context, func() error) bool) {
	fmt.Fprintf(os.Stderr, "%s cannot run the signer %s, because it has no leader election. Run media-api from %s\n",
		podBinary, mediaSignerName, operatorBinary)
	os.Exit(1)
}
