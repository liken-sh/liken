package main

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// watchedSong is a Song as an informer stores it.
func watchedSong(name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"namespace": "music", "name": name}, "spec": spec}}
}

func storeOf(t *testing.T, objects ...*unstructured.Unstructured) cache.Store {
	t.Helper()
	store := cache.NewStore(cache.MetaNamespaceKeyFunc)
	for _, object := range objects {
		if err := store.Add(object); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func namesOf(songs []recording.Song) string {
	names := ""
	for _, song := range songs {
		names += song.Metadata.Name + "=" + song.Spec.Recorder + " "
	}
	return names
}

func TestTheCopiesOfAWatchFollowItsStore(t *testing.T) {
	t.Parallel()
	store := storeOf(t,
		watchedSong("waltz", map[string]any{"recorder": "den"}),
		watchedSong("blues", map[string]any{"recorder": "den"}),
		watchedSong("march", map[string]any{"recorder": []any{"not a name"}}))
	var copies watchCopies[recording.Song]
	view := informer.View{Store: store}
	if got, want := namesOf(copies.list(view)), "blues=den waltz=den "; got != want {
		t.Errorf("the first list has %q, want %q", got, want)
	}
	if err := store.Update(watchedSong("waltz", map[string]any{"recorder": "attic"})); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(watchedSong("blues", nil)); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(watchedSong("march", map[string]any{"recorder": "den"})); err != nil {
		t.Fatal(err)
	}
	if got, want := namesOf(copies.list(view)), "march=den waltz=attic "; got != want {
		t.Errorf("after the changes the list has %q, want %q", got, want)
	}
}

func TestAnUnchangedObjectIsConvertedOnce(t *testing.T) {
	t.Parallel()
	takes := make([]any, 100)
	for index := range takes {
		takes[index] = map[string]any{"id": "take"}
	}
	view := informer.View{Store: storeOf(t, watchedSong("waltz", map[string]any{"takes": takes}))}
	var copies watchCopies[recording.Song]
	first := copies.list(view)
	if second := copies.list(view); &second[0].Spec.Takes[0] != &first[0].Spec.Takes[0] {
		t.Error("the second list has a new conversion of an object that did not change")
	}
}
