package main

import (
	"strings"
	"testing"
)

func TestAnUnavailableWatchSurfacesServerReadErrors(t *testing.T) {
	server := newCollectionServer()
	server.serve(t, podResource, "Pod").status = 503
	server.serve(t, remoteResource, "Remote")
	server.collections[objectPath(remoteResource, "house/sofa")] = &servedCollection{status: 503}
	reader := viewClient(t, server)
	view := clusterView{
		pods:    watchedSource{client: reader, resource: podResource, labels: ownPodsSelector},
		remotes: watchedSource{client: reader, resource: remoteResource},
	}
	_, listErr := listOf[Pod](view.pods)
	mustFail(t, listErr)
	mustMatch(t, strings.Contains(server.requested(podResource)[0], "labelSelector="), true)
	_, readErr := view.Remote("house", "sofa")
	mustFail(t, readErr)
	mustMatch(t, view.StoredPod("house", "movie-playback"), nil)
	mustMatch(t, server.objectReads(), 0)
}

func TestTheWatchOrdersControllersByNamespaceBeforeName(t *testing.T) {
	cluster := newFakeCluster()
	cluster.remotes["first"] = &Remote{Metadata: ObjectMeta{Name: "first", Namespace: "z"}}
	cluster.remotes["second"] = &Remote{Metadata: ObjectMeta{Name: "second", Namespace: "a"}}
	remotes, err := cluster.view().Remotes()
	mustSucceed(t, err)
	mustMatch(t, remotes[0].Metadata.Name, "second")
	mustMatch(t, remotes[1].Metadata.Name, "first")
}

func TestTheStoredPodDropsAnUnusableStatus(t *testing.T) {
	cluster := newFakeCluster()
	cluster.pods["movie-playback"] = housePlaybackPod()
	cluster.fails[podsPath("house")+"/movie-playback"] = true
	mustMatch(t, cluster.view().StoredPod("house", "movie-playback"), nil)
	mustMatchAll(t, cluster.requests, nil)
}
