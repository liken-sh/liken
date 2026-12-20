package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestControlWatchAdoptsChangesThatPrecedeTheNextWatchEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := volumeCluster()
		item := &PlayerControl{Metadata: ObjectMeta{Name: "room", Namespace: "house", UID: "control", ResourceVersion: "1"}}
		c.controls["room"] = item
		server := servedCluster(t, c)
		controls := server.collections[collectionPath(controlResource)]
		watcher, reader := testWatcher(t, server.handler()), viewClient(t, server)
		ctx, stop := context.WithCancel(t.Context())
		t.Cleanup(func() { stop(); synctest.Wait() })
		wake := make(chan struct{}, 1)
		view, err := watchCluster(ctx, ctx, watcher, reader, testBroker, wake, newMediaMetrics("test"))
		mustSucceed(t, err)
		synctest.Wait()
		received(wake)
		item.Metadata.ResourceVersion = "2"
		item.Status.Provider = &ProviderReport{Session: "current"}
		controls.items[0] = stamped(t, controls, item)
		controls.live <- closeStream
		time.Sleep(time.Minute)
		synctest.Wait()
		mustMatch(t, received(wake), true)
		mustMatch(t, view.reopened.Load() > 0, true)
		mustSucceed(t, view.refreshControls(reader))
		current, err := currentKind[PlayerControl](reader, view.controls, controlPath)
		mustSucceed(t, err)
		mustMatch(t, current[0].Metadata.ResourceVersion, "2")
	})
}

func TestControlWatchSkipsThePlayerEchoAndRecoversFromAMalformedProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		item := &PlayerControl{Metadata: ObjectMeta{Name: "room", Namespace: "house", UID: "control", ResourceVersion: "1"}}
		server := newCollectionServer()
		controls := server.serve(t, controlResource, "PlayerControl", malformed(asUnstructured(item)))
		wake := make(chan struct{}, 1)
		runWatch(t, server, collectionWatch{resource: controlResource, handler: controlRule.handler(wake)})
		synctest.Wait()
		mustMatch(t, received(wake), false)
		controls.send(t, "MODIFIED", item)
		synctest.Wait()
		mustMatch(t, received(wake), true)
		item.Status.Player = &PlayerReport{Session: "player"}
		controls.send(t, "MODIFIED", item)
		synctest.Wait()
		mustMatch(t, received(wake), false)
		item.Status.Provider = &ProviderReport{Session: "player"}
		controls.send(t, "MODIFIED", item)
		synctest.Wait()
		mustMatch(t, received(wake), true)
		controls.send(t, "MODIFIED", malformed(asUnstructured(item)))
		synctest.Wait()
		mustMatch(t, received(wake), false)
	})
}

func TestControlSnapshotRetriesARefusedCollection(t *testing.T) {
	for _, path := range []string{playsPath, playersPath, collectionPath(controlResource)} {
		t.Run(path, func(t *testing.T) {
			server := servedCluster(t, volumeCluster())
			view := volumeCluster().view()
			reader := viewClient(t, server)
			view.reopened.Store(time.Now().UnixNano())
			server.collections[path].status = 503
			mustFail(t, view.refreshControls(reader))
			server.collections[path].status = 0
			mustSucceed(t, view.refreshControls(reader))
			mustMatch(t, view.refreshed, view.reopened.Load())
		})
	}
}
