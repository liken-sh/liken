package main

// sweep.go deletes a copy when no PersistentVolume of this driver has
// its handle and no pod on this node mounts it.

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/watchlog"
)

// watchedKind is the value of the kind label on
// per_node_csi_watch_restarts_total.
const watchedKind = "PersistentVolume"

type sweeper struct {
	node   *node
	client kubernetes.Interface
	every  time.Duration
	logger *slog.Logger
}

// newSweeper is passed the client that the driver posts Events with,
// which is nil when the driver runs outside a cluster.
func newSweeper(n *node, client kubernetes.Interface,
	every time.Duration, logger *slog.Logger,
) *sweeper {
	return &sweeper{
		node:   n,
		client: client,
		every:  every,
		logger: logger,
	}
}

// run runs the sweep until ctx is done. It sweeps nothing when the
// client is nil, or when ctx ends before the informer has listed the
// PersistentVolumes. Without that list, the sweep would delete every
// copy that no pod mounts.
//
// A client-go informer keeps the list current. Its reflector lists the
// PersistentVolumes, watches from the version of that list, reopens a
// closed watch, and lists again after a 410 Gone. The informer has no
// resync period, because a resync only replays cached objects to the
// handler as updates, and the handler acts only on deletes.
func (s *sweeper) run(ctx context.Context) {
	if s.client == nil {
		s.logger.WarnContext(ctx, "Not sweeping the copies", "reason", "the driver has no Kubernetes client")
		return
	}
	log, watched := watchlog.New(ctx, watchedKind)
	deleted := make(chan struct{}, 1)
	store, informer := cache.NewInformerWithOptions(cache.InformerOptions{
		ListerWatcher: cache.ToListWatcherWithWatchListSemantics(s.volumes(log), s.client),
		ObjectType:    &corev1.PersistentVolume{},
		Handler: cache.ResourceEventHandlerFuncs{
			DeleteFunc: func(any) { wake(deleted) },
		},
		Transform: dropManagedFields,
	})
	// RunWithContext returns after its last handler call, so waiting for
	// it means no informer goroutine outlives run.
	var watching sync.WaitGroup
	defer watching.Wait()
	watching.Go(func() { informer.RunWithContext(watched) })
	select {
	case <-ctx.Done():
		s.logger.WarnContext(ctx, "Not sweeping the copies", "reason", "the PersistentVolume list did not sync before the driver stopped")
		return
	case <-informer.HasSyncedChecker().Done():
	}

	// The ticker sweeps in the cases that send no event: a sweep that
	// failed to list the PersistentVolumes or to delete a copy, and a
	// copy that a pod still mounted when its PersistentVolume was
	// deleted, because the pod's later unpublish does not start a sweep.
	// A closed watch needs no ticker, because the reflector lists again
	// and calls the delete handler for each deletion it missed.
	ticker := time.NewTicker(s.every)
	defer ticker.Stop()
	s.sweep(ctx, handlesOf(store.List()))
	for {
		select {
		case <-ctx.Done():
			return
		case <-deleted:
			s.sweep(ctx, handlesOf(store.List()))
		case <-ticker.C:
			s.sweep(ctx, handlesOf(store.List()))
		}
	}
}

// volumes lists and watches all PersistentVolumes. A field selector
// cannot match spec.csi.driver, so the watch includes other drivers'
// volumes and handlesOf filters them out.
//
// Each successful watch after the first increments
// per_node_csi_watch_restarts_total, and a failed watch request does
// not. The reflector sets a random server timeout of 5 to 10 minutes on
// each watch, so a restart is routine. The flag is atomic so that
// concurrent watch calls cannot race.
func (s *sweeper) volumes(log *watchlog.Log) *cache.ListWatch {
	volumes := s.client.CoreV1().PersistentVolumes()
	var opened atomic.Bool
	return &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (listed runtime.Object, err error) {
			err = log.UntilAllowed(ctx, func() error {
				listed, err = volumes.List(ctx, options)
				return err
			})
			return listed, err
		},
		WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
			watching, err := volumes.Watch(ctx, options)
			if err != nil {
				return nil, err
			}
			log.Accepted()
			if opened.Swap(true) {
				s.node.metrics.watchRestarted(watchedKind)
			}
			return watching, nil
		},
	}
}

// wake signals a sweep without blocking. The channel holds one pending
// signal, so a burst of deletes causes one sweep.
func wake(pending chan<- struct{}) {
	select {
	case pending <- struct{}{}:
	default:
	}
}

// dropManagedFields clears metadata.managedFields before the informer
// caches the object, because the driver never reads the field and the
// cache would only spend memory on it.
func dropManagedFields(object any) (any, error) {
	if item, ok := object.(metav1.Object); ok {
		item.SetManagedFields(nil)
	}
	return object, nil
}

func handlesOf(objects []any) map[string]bool {
	named := map[string]bool{}
	for _, object := range objects {
		volume, isVolume := object.(*corev1.PersistentVolume)
		if !isVolume {
			continue
		}
		source := volume.Spec.CSI
		if source == nil || source.Driver != driverName {
			continue
		}
		named[source.VolumeHandle] = true
	}
	return named
}

// sweep deletes the copies that no PersistentVolume names and no pod
// mounts. named is the handles in the informer's store, which can be
// old: after a dropped connection, the store misses a new
// PersistentVolume until client-go notices the drop. So named only
// finds the copies that may have to go, and the API server's answer
// decides.
func (s *sweeper) sweep(ctx context.Context, named map[string]bool) {
	s.deleteLeftovers(ctx)
	// Mark the copies before the list. A pod that starts after the API
	// server answers clears the mark, and the sweep then keeps the copy.
	unused := s.node.markUnused(func(handle string) bool { return !named[handle] })
	if len(unused) == 0 {
		return
	}
	current, err := s.currentHandles(ctx)
	if err != nil {
		s.logger.WarnContext(ctx, "Could not confirm which PersistentVolumes exist, so the sweep deleted no copy and the next sweep retries",
			"copies", len(unused), "error", err)
		return
	}
	for _, handle := range unused {
		if !current[handle] {
			s.deleteCopy(ctx, handle)
		}
	}
}

// currentListTimeout limits the list that a sweep waits for. A request
// on a dead connection gets no error of its own until client-go closes
// the connection, and no other sweep runs while this one waits.
const currentListTimeout = 30 * time.Second

// currentHandles asks the API server for the handles of this driver's
// PersistentVolumes. It lists them all, because a PersistentVolume's
// name can differ from its handle and no field selector matches the
// handle. The list sets no resourceVersion, so the answer is the newest
// state. With resourceVersion=0, the API server could answer from an
// old cache.
func (s *sweeper) currentHandles(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, currentListTimeout)
	defer cancel()
	volumes, err := s.client.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	if volumes.Continue != "" {
		return nil, errors.New("the API server returned only part of the PersistentVolumes")
	}
	objects := make([]any, 0, len(volumes.Items))
	for i := range volumes.Items {
		objects = append(objects, &volumes.Items[i])
	}
	return handlesOf(objects), nil
}

func (s *sweeper) deleteCopy(ctx context.Context, handle string) {
	removed, err := s.node.removeUnused(handle)
	if err != nil {
		s.logger.WarnContext(ctx, "Could not delete the copy, and the next sweep retries", "volume", handle, "error", err)
		return
	}
	if !removed {
		return
	}
	// The volume has no copy from here on, even if its files stay until
	// a later sweep, which knows only the name of their directory.
	s.node.metrics.forget(handle)
	if err := s.node.store.deleteRemoved(handle); err != nil {
		s.logger.WarnContext(ctx, "Could not delete the files of the copy, and the next sweep retries",
			"volume", handle, "directory", filepath.Base(s.node.store.removedPath(handle)), "error", err)
		return
	}
	s.logger.InfoContext(ctx, "Deleted the copy of a volume that no PersistentVolume names", "volume", handle)
}

func (s *sweeper) deleteLeftovers(ctx context.Context) {
	deleted, err := s.node.store.deleteLeftovers()
	for _, directory := range deleted {
		s.logger.InfoContext(ctx, "Deleted the files that an earlier sweep left", "directory", directory)
	}
	if err != nil {
		s.logger.WarnContext(ctx, "Could not delete the files that an earlier sweep left, and the next sweep retries", "error", err)
	}
}
