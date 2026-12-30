package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

type operator struct {
	client               *apiclient.Client
	recorder             *events.Recorder
	image, namespace     string
	check                schemaCheck
	signing              podcertificates.Settings
	metrics              *operatorMetrics
	databases            informer.Held
	nodes, copies, pods  informer.View
	deployments, budgets informer.View
	agents               informer.View
	look                 time.Time // when the start of a Database is over
	written              map[types.UID]written
}

func (o *operator) run(ctx context.Context, watcher dynamic.Interface) []<-chan struct{} {
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	signer := o.peerSigner()
	var done []<-chan struct{}
	var views []informer.View
	watch := func(group, version, kind string) informer.View {
		source := informer.Source{Resource: schema.GroupVersionResource{Group: group, Version: version, Resource: kind}}
		if kind == "daemonsets" {
			source.Namespace = o.namespace
			source.FieldSelector = "metadata.name=" + nodeAccount
		}
		options := watchOptions(kind, signal)
		options.Reopened = o.metrics.reopened.WithLabelValues(kind).Inc
		if kind == "daemonsets" {
			options.Synced = func() { signal(); signer.Wake() }
			options.Recovered = options.Synced
		}
		c := informer.Start(ctx, watcher, source, options)
		done = append(done, c.Done())
		views = append(views, c.View())
		return c.View()
	}
	o.databases = informer.Held{View: watch(sqlite.Group, "v1alpha1", "databases"), Versions: memo.New()}
	o.nodes = watch("", "v1", "nodes")
	o.pods = watch("", "v1", "pods")
	o.copies = watch(sqlite.Group, "v1alpha1", "databasecopies")
	o.deployments = watch("apps", "v1", "deployments")
	o.budgets = watch("policy", "v1", "poddisruptionbudgets")
	o.agents = watch("apps", "v1", "daemonsets")

	watches := signer.Watch(ctx, watcher, o.agents.Ready)
	signed := make(chan struct{})
	go func() { defer close(signed); signer.Run(ctx) }()
	done = append(done, watches, signed)

	passes := failurelog.New(failurelog.Options{
		Failed: func(cause error, _ bool) { slog.Error("Reconciling databases", "error", cause) },
		Worked: func(lasted time.Duration) { slog.Info("Reconciling databases works again", "after", lasted) },
		Brief:  time.Minute,
	})
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return done
		case <-wake:
		case <-retry:
		}
		retry = nil
		began := time.Now()
		o.look = time.Time{}
		err := o.pass(ctx, views)
		o.metrics.pass(began, err)
		passes.Result(err)
		if err != nil && ctx.Err() == nil {
			// A refused write can leave no watch event to start another pass.
			retry = time.After(10 * time.Second)
		} else if !o.look.IsZero() {
			retry = time.After(time.Until(o.look))
		}
	}
}

func (o *operator) pass(ctx context.Context, views []informer.View) error {
	// A partial list of nodes must never scale the keepers down.
	for _, v := range views {
		if !v.Ready() {
			return nil
		}
	}
	dbs, err := informer.CurrentList[sqlite.Database](o.client, o.databases, memo.NamespacedPath(databasePath))
	if err != nil {
		return err
	}
	var nodes []core.Node
	for _, n := range informer.CachedList[core.Node](o.nodes) {
		if n.DeletionTimestamp == nil {
			nodes = append(nodes, n)
		}
	}
	o.databases.Versions.ForgetGone(o.databases.View.Store, nil)
	parts := o.parts()
	failures := []error{o.removeCopies(ctx, dbs, nodes)}
	for i := range dbs {
		if ctx.Err() != nil {
			break
		}
		d := &dbs[i]
		informer.ForgetStored(o.databases, memo.Key(d))
		step := o.reconcile
		if d.DeletionTimestamp != nil {
			step = o.release
		}
		if err := step(ctx, d, nodes, parts.of(d)); err != nil {
			failures = append(failures, fmt.Errorf("reconciling Database %s/%s: %w", d.Namespace, d.Name, err))
		}
	}
	return errors.Join(failures...)
}

func (o *operator) agentsAvailable() bool {
	ds, ok := informer.Cached[apps.DaemonSet](o.agents, o.namespace+"/"+nodeAccount)
	if !ok || ds.DeletionTimestamp != nil {
		return false
	}
	s := ds.Status
	return s.ObservedGeneration >= ds.Generation && s.DesiredNumberScheduled > 0 &&
		s.UpdatedNumberScheduled == s.DesiredNumberScheduled && s.NumberAvailable == s.DesiredNumberScheduled
}
