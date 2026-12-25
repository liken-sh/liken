package main

import (
	"context"
	"os"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/reads/pod"
)

// readCopy answers the kubectl plugin, which starts it with pods/exec in the
// pod of a keeper or in the pod of the agent.
func readCopy(ctx context.Context) error {
	places := pod.Places{Keeper: keeperMount, Copies: state(stateDir).copies(), Agent: notify.New}
	return places.Serve(ctx, os.Stdin, os.Stdout)
}
