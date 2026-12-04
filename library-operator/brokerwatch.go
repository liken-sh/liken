//go:build !pod

package main

// The watch of the operator's one Broker. It selects the Broker by name,
// and each change sets the target that the operator's client and each
// pass read. A change of the address or of the trust ends the client's
// session, so the client dials again, and wakes a pass, which builds
// each long-lived pod again with the new values.

import (
	"context"
	"fmt"
	"os"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// brokerWatch is the running watch of the Broker.
type brokerWatch struct {
	// read closes after the first read of the Broker, whether it found
	// the Broker or not.
	read chan struct{}
	// done closes after the watch's last handler call.
	done <-chan struct{}
}

// watchBroker starts the watch, which runs until ctx ends. A cluster
// without mqtt-operator does not serve the kind, and the watch reads it
// as an empty collection and lists it again after a few minutes
// (informer.Options.Absent), so its pods wait with BrokerUnavailable.
func (o *operator) watchBroker(ctx context.Context, client dynamic.Interface) brokerWatch {
	watch := brokerWatch{read: make(chan struct{})}
	var once sync.Once
	var collection *informer.Collection
	started := make(chan struct{})
	update := func() {
		<-started
		o.setBroker(informer.CachedList[mqtt.Broker](collection.View()))
	}
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { update() },
		UpdateFunc: func(any, any) { update() },
		DeleteFunc: func(any) { update() },
	}
	collection = informer.Start(ctx, client, informer.Source{Resource: mqtt.BrokersResource,
		Namespace: o.brokerName.namespace, FieldSelector: "metadata.name=" + o.brokerName.name}, informer.Options{
		Handler: handler,
		Synced: func() {
			update()
			once.Do(func() { close(watch.read) })
		},
		Reopened:   func() { o.metrics.recordWatchRestart(kindBroker) },
		Absent:     apierrors.IsNotFound,
		ListFailed: func(err error) { fmt.Fprintf(os.Stderr, "listing the Broker %s: %v\n", o.brokerName, err) },
	})
	close(started)
	watch.done = collection.Done()
	return watch
}

// setBroker sets the target from the Broker the store has, and wakes a
// pass when the target changed. The store has at most one Broker,
// because the watch selects its name.
func (o *operator) setBroker(brokers []mqtt.Broker) {
	state := brokerState{}
	if len(brokers) > 0 {
		state = brokerStateOf(&brokers[0])
	}
	if o.brokerTarget.set(state) {
		poke(o.wake)
	}
}

// brokerStateOf reads the address and the trust of a Broker. The trust
// becomes the projection that each client pod mounts, with the file name
// that brokerdial.go reads.
func brokerStateOf(broker *mqtt.Broker) brokerState {
	state := brokerState{found: true, address: broker.Status.Address}
	if trust := broker.Status.TrustBundle; trust != nil {
		projection := &ClusterTrustBundleProjection{Path: "ca.crt"}
		if trust.Name != "" {
			name := trust.Name
			projection.Name = &name
		}
		if trust.SignerName != "" {
			signer := trust.SignerName
			projection.SignerName = &signer
		}
		if trust.LabelSelector != nil {
			projection.LabelSelector = &LabelSelector{MatchLabels: trust.LabelSelector.MatchLabels}
			for _, requirement := range trust.LabelSelector.MatchExpressions {
				projection.LabelSelector.MatchExpressions = append(projection.LabelSelector.MatchExpressions,
					LabelSelectorRequirement{Key: requirement.Key, Operator: string(requirement.Operator), Values: requirement.Values})
			}
		}
		state.trust = projection
	}
	return state
}
