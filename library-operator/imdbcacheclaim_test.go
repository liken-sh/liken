package main

// what these tests read: the enricher Job mounts the cache of an imdb
// provider in the nfo container alone, and only when the provider holds a
// claim.

import (
	"slices"
	"testing"
)

// an imdb provider as a pass would have checked it, with its Cached verdict.
func readyIMDbProvider(cached ConditionStatus) *MetadataProvider {
	provider := seedIMDbProvider(newFakeCluster(), "imdb")
	provider.Status.Conditions = []Condition{
		{Type: conditionReady, Status: ConditionTrue, Reason: reasonReachable},
		{Type: conditionCached, Status: cached},
	}
	return provider
}

func TestTheNFOContainerAloneMountsTheCache(t *testing.T) {
	cases := []struct {
		name    string
		cached  ConditionStatus
		holders []string
		volumes []string
	}{
		{name: "the provider holds a claim", cached: ConditionTrue,
			holders: []string{nfoContainerName}, volumes: []string{"imdb-datasets"}},
		{name: "the cluster has no per-node class", cached: ConditionFalse},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			job := testEnrichJob(studioMovies(), "", readyIMDbProvider(one.cached))

			spec := job.Spec.Template.Spec
			var holders, volumes []string
			for _, container := range append(spec.InitContainers, spec.Containers...) {
				for _, mount := range container.VolumeMounts {
					if mount.Name == datasetsVolumeName {
						holders = append(holders, container.Name)
					}
				}
			}
			for _, held := range spec.Volumes {
				if held.Name == datasetsVolumeName {
					volumes = append(volumes, held.PersistentVolumeClaim.ClaimName)
				}
			}
			if !slices.Equal(holders, one.holders) || !slices.Equal(volumes, one.volumes) {
				t.Errorf("mounts = %v on %v, want %v on %v", holders, volumes, one.holders, one.volumes)
			}
		})
	}
}

// Each cached provider has its own claim, its own mount, and its own variable.
func TestTheNFOContainerMountsTheCacheOfEachProvider(t *testing.T) {
	library := studioMovies()
	library.Spec.Sources = []string{"imdb", "wikidata"}
	wikidata := readyIMDbProvider(ConditionTrue)
	wikidata.Metadata.Name = "wikidata"
	wikidata.Spec = MetadataProviderSpec{Wikidata: &ProviderWikidata{}}

	job := testEnrichJob(library, "", readyIMDbProvider(ConditionTrue), wikidata)

	got := map[string]string{}
	spec := job.Spec.Template.Spec
	for _, container := range append(spec.InitContainers, spec.Containers...) {
		if container.Name != nfoContainerName {
			continue
		}
		for _, variable := range container.Env {
			got[variable.Name] = variable.Value
		}
	}
	if got[datasetsCacheVariable] != datasetsMountPath || got[wikidataCacheVariable] != wikidataMountPath {
		t.Errorf("environment = %v, want the path of both caches", got)
	}
	var claims []string
	for _, volume := range spec.Volumes {
		if volume.Name == datasetsVolumeName || volume.Name == wikidataVolumeName {
			claims = append(claims, volume.PersistentVolumeClaim.ClaimName)
		}
	}
	if !slices.Equal(claims, []string{"imdb-datasets", "wikidata-datasets"}) {
		t.Errorf("claims = %v, want one for each provider", claims)
	}
}
