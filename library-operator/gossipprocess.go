//go:build !pod

package main

// The gossip signer in the operator process. The signer starts with the
// operator's other watches, in the leader, and reads the member pods
// from the operator's own watches of them.

import (
	"context"
	"os"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// startGossipSigner starts the signer's watches of its requests, its
// bundles, and its Secret, and its goroutine, which run until ctx ends.
// A cluster that does not serve the requests fails each list, and the
// signer reports it as not served until a list succeeds.
func (o *operator) startGossipSigner(ctx context.Context, client dynamic.Interface, watched *watches) *gossipSigner {
	signer := o.newGossipSigner(podcertificates.Sources{}, func(namespace, name string) (*Pod, bool) {
		key := informer.Key(&ObjectMeta{Namespace: namespace, Name: name})
		if pod, found := informer.Cached[Pod](watched.memberPods.view(), key); found {
			return pod, true
		}
		return informer.Cached[Pod](watched.progressMembers.view(), key)
	}, os.Stdout)
	signer.Watch(ctx, client, func() bool {
		return watched.memberPods.read.Load() && watched.progressMembers.read.Load()
	})
	// The signer handles no request until both pod watches have read
	// their collections, and their first read wakes the pass and not the
	// signer, so the signer waits on that event here.
	go func() {
		for _, done := range []chan struct{}{watched.memberPods.readDone, watched.progressMembers.readDone} {
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
		}
		signer.Wake()
	}()
	go signer.Run(ctx)
	return signer
}
