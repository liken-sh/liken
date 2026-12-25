package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

var _ mounts.Agent = (*nodeAgent)(nil)

func refusal(reason, message string) error {
	return &mounts.Error{Reason: reason, Message: message}
}

// Mount answers when the copy has its site and the accepted schema, and with
// a wait for the data, when it was ready once.
func (a *nodeAgent) Mount(ctx context.Context, r mounts.MountRequest) (answer mounts.MountResponse, err error) {
	asked := time.Now()
	d, err := a.copyFor(r, asked)
	if err != nil {
		return mounts.MountResponse{}, err
	}
	defer func() {
		if err != nil {
			a.gaveUp(d, r.PodUID, asked)
		}
	}()
	opening, cancel := context.WithTimeout(ctx, a.cfg.Pace.Mount)
	defer cancel()
	s, err := d.board.wait(opening, func(s shown) bool {
		return s.damaged != "" || s.open && (s.refused != "" || s.schema != "" && s.schema == d.current().Schema)
	})
	switch {
	case s.damaged != "":
		return mounts.MountResponse{}, refusal(mounts.CopyDamaged, "The file of the copy is damaged and could not be made again: "+s.damaged)
	case err != nil && s.failure != "":
		return mounts.MountResponse{}, refusal(mounts.Unavailable, "The copy is not open yet: "+s.failure)
	case err != nil:
		return mounts.MountResponse{}, refusal(mounts.Unavailable, "The copy is still opening")
	case s.refused != "":
		return mounts.MountResponse{}, refusal(mounts.SchemaNotAccepted, "The copy on this node cannot take the accepted schema: "+s.refused)
	}
	if r.WaitForDataSeconds > 0 {
		ctx, cancel := context.WithTimeout(ctx, time.Duration(r.WaitForDataSeconds)*time.Second)
		defer cancel()
		if s, err := d.board.wait(ctx, func(s shown) bool { return s.filled }); err != nil {
			return mounts.MountResponse{}, refusal(mounts.StillFilling, s.message)
		}
	}
	if err := d.notSafeAnyMore(ctx); err != nil {
		return mounts.MountResponse{}, err
	}
	d.noteMount(r.PodUID, asked)
	a.mu.Lock()
	gone := d.gone || a.databases[d.uid] != d
	a.mu.Unlock()
	if gone {
		return mounts.MountResponse{}, refusal(mounts.Unavailable, "The Database was deleted while the pod waited for its copy")
	}
	return mounts.MountResponse{DatabaseUID: d.uid.String(), Directory: d.dir(), Filling: !d.board.read().filled}, nil
}

// copyFor finds the copy of a Database, or makes one. The name of a saved copy
// says too little: somebody can have deleted the Database and made it again
// while this node was off. So the agent needs one complete list first. In a
// later outage of the API server, a copy that is here can be mounted.
func (a *nodeAgent) copyFor(r mounts.MountRequest, asked time.Time) (*database, error) {
	namespace, name := r.Namespace, r.Database
	v := a.cluster.databases
	if !v.Ready() {
		if !a.cluster.read.databases.Load() {
			return nil, refusal(mounts.Unavailable, "The agent has not read the Databases from the API server since its start, so it does not know which copy is the present one")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, d := range a.databases {
			if d.facts.Namespace == namespace && d.facts.Name == name && d.facts.Schema != "" && !d.gone {
				d.mountAsked[r.PodUID], d.hadPod, d.facts.Unwanted = asked, time.Now(), false
				a.tell(d)
				return d, nil
			}
		}
		return nil, refusal(mounts.Unavailable, "The API server is away, and this node has no copy of the Database")
	}
	found, ok := informer.Cached[sqlite.Database](v, namespace+"/"+name)
	if !ok {
		return nil, refusal(mounts.NoSuchDatabase, fmt.Sprintf("No Database %s/%s exists", namespace, name))
	}
	if found.DeletionTimestamp != nil {
		// The operator lists the pods of the Database and then lets it go, and
		// counts on it that no other pod comes.
		return nil, refusal(mounts.BeingDeleted, "The Database is being deleted")
	}
	if found.Status.Schema == "" {
		return nil, refusal(mounts.SchemaNotAccepted, "The operator has not accepted a schema of the Database")
	}
	u, err := parseUID(string(found.UID))
	if err != nil {
		return nil, refusal(mounts.Unavailable, err.Error())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return nil, refusal(mounts.Unavailable, errStopping.Error())
	}
	d := a.databases[u]
	if d == nil {
		if a.removing[u] {
			return nil, refusal(mounts.Unavailable, "The agent moves the files of the copy on this node")
		}
		// The other copies need the lock, and the disk can be slow.
		a.removing[u] = true
		a.mu.Unlock()
		f, err := a.state.restore(u)
		a.mu.Lock()
		delete(a.removing, u)
		if err != nil {
			return nil, refusal(mounts.Unavailable, err.Error())
		}
		if a.stopping {
			return nil, refusal(mounts.Unavailable, errStopping.Error())
		}
		d = a.start(f)
		nudge(a.cluster.wake) // The DatabaseCopy can be there.
	}
	d.mountAsked[r.PodUID], d.hadPod, d.facts.Unwanted = asked, time.Now(), false
	a.learn(d, found)
	a.tell(d)
	a.announce()
	return d, nil
}

// gaveUp takes back the mark of a mount that failed, because no record comes for
// it. A later mount of the pod has its own.
func (a *nodeAgent) gaveUp(d *database, pod string, asked time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d.mountAsked[pod].Equal(asked) {
		delete(d.mountAsked, pod)
		nudge(a.cluster.wake) // The copy can wait for this to go away.
	}
}

// Release answers when no edit is unsent, or with the number of those that
// are after the wait.
func (a *nodeAgent) Release(ctx context.Context, r mounts.ReleaseRequest) (mounts.ReleaseResponse, error) {
	u, err := parseUID(r.DatabaseUID)
	if err != nil {
		return mounts.ReleaseResponse{}, refusal(mounts.NoSuchDatabase, err.Error())
	}
	a.mu.Lock()
	d := a.databases[u]
	gone := d == nil || d.gone
	a.mu.Unlock()
	if gone {
		// The Database was deleted, so nobody waits for its edits.
		return mounts.ReleaseResponse{}, nil
	}
	sent := make(chan struct{})
	d.box.do(func(l *live) error {
		l.drains = append(l.drains, sent)
		l.dirty, l.measureAt = true, time.Time{}
		return l.compareAll()
	})
	wait := time.NewTimer(time.Duration(r.WaitSeconds) * time.Second)
	defer wait.Stop()
	select {
	case <-sent:
		return mounts.ReleaseResponse{}, nil
	case <-wait.C:
	case <-ctx.Done():
	}
	count := make(chan int, 1)
	d.box.do(func(l *live) error {
		unsent, err := l.copy.Unsent()
		if err == nil {
			count <- unsent.Count
		}
		return err
	})
	select {
	case n := <-count:
		return mounts.ReleaseResponse{Unsent: int64(n)}, nil
	case <-time.After(2 * time.Second):
		return mounts.ReleaseResponse{}, refusal(mounts.Unavailable, "The copy is busy or not open, so its unsent edits cannot be counted")
	}
}

func (a *nodeAgent) mountsSocket() string {
	return filepath.Join(a.cfg.RunDir, filepath.Base(mounts.Socket))
}

// listenMounts replaces the socket that a killed agent left. The lock on the
// state directory says that no other agent uses it.
func (a *nodeAgent) listenMounts() (net.Listener, error) {
	if err := os.MkdirAll(a.cfg.RunDir, 0o700); err != nil {
		return nil, err
	}
	path := a.mountsSocket()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listening for the plugin: %w", err)
	}
	// Only the next agent removes the name, because it can be its own by then.
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	return listener, os.Chmod(path, 0o600)
}

func (a *nodeAgent) serveMounts(ctx context.Context, listener net.Listener) error {
	return serveHTTP(ctx, listener, mounts.Handler(a))
}

// ready is for the probe of the pod.
func (a *nodeAgent) ready(context.Context) error {
	if waiting := a.waits(); len(waiting) > 0 {
		return errors.New("the agent waits for: " + strings.Join(waiting, ", "))
	}
	return nil
}

func serveHTTP(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// readMounts finds the copies that a pod has, from the records of the
// plugin. One with a ReleaseBy is unmounted, and waits for its edits.
func (a *nodeAgent) readMounts() {
	entries, err := os.ReadDir(a.state.mounts())
	if err != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.sawMounts(a.mounted, a.state.mounts(), err)
		return
	}
	unread, why := "", error(nil)
	mounted, pods, sources := map[uid]bool{}, map[uid][]podRef{}, map[fileID]bool{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var record struct {
			UID, Namespace, Pod, PodUID string
			Binding                     struct{ Source fileID }
			ReleaseBy                   time.Time
		}
		data, err := os.ReadFile(filepath.Join(a.state.mounts(), entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(data, &record)
		}
		var u uid
		if err == nil && record.UID != "" {
			u, err = parseUID(record.UID)
		}
		if err != nil {
			unread, why = entry.Name(), err
			continue
		}
		if record.UID != "" && record.ReleaseBy.IsZero() {
			mounted[u], sources[record.Binding.Source] = true, true
			pods[u] = append(pods[u], podRef{record.Namespace, record.Pod, record.PodUID})
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sawMounts(mounted, unread, why)
	a.mounted, a.pods, a.sources = mounted, pods, sources
	for u, list := range pods {
		if d := a.databases[u]; d != nil {
			for _, pod := range list {
				delete(d.mountAsked, pod.uid) // Its record is here.
			}
		}
	}
	a.tellAll()
	if a.stranded() {
		nudge(a.cluster.wake)
	}
}
