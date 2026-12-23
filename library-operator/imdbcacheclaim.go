package main

// imdbcacheclaim.go is the operator's side of the cache of a provider whose
// answer serves a whole library, which is IMDb's dataset files and Wikidata's
// classes: the one claim the provider owns, and the volume the enricher
// mounts it through. Several Jobs a day can need the same answer, so a node
// asks for each version of it once and every later run on that node reads it
// from disk.

import (
	"context"
	"fmt"
)

// The claim of one provider, in the provider's namespace.
func datasetsClaimName(provider string) string {
	return provider + "-datasets"
}

// The five files the rating, the credits, and the alternate titles read took
// 1.7 GB in November 2026, and the replacement of one file needs room for a
// second copy of it, at most 790 MB for title.principals. That is 2.5 GB at
// most, and the rest leaves room for the files to grow.
const datasetsClaimSize = "3Gi"

// The classes of Wikidata are one file of a few hundred kilobytes, and its
// replacement needs room for a second copy.
const wikidataClaimSize = "16Mi"

// The provider owns the claim, so a deleted provider deletes its cache with
// it.
func metadataProviderOwner(provider *MetadataProvider) OwnerReference {
	return OwnerReference{
		APIVersion: metadataProviderAPIVersion,
		Kind:       "MetadataProvider",
		Name:       provider.Metadata.Name,
		UID:        provider.Metadata.UID,
		Controller: true,
	}
}

// The claim is on a per-node class, whatever class the libraries use. A
// per-node claim is ReadWriteMany, so a Job on any node mounts it, and each
// node's directory fills the first time a run on that node needs a file.
// standClaim writes the volume and sets the access mode.
func buildDatasetsClaim(provider *MetadataProvider, class string) *PersistentVolumeClaim {
	return &PersistentVolumeClaim{
		APIVersion: claimAPIVersion,
		Kind:       "PersistentVolumeClaim",
		Metadata: ObjectMeta{
			Name:            datasetsClaimName(provider.Metadata.Name),
			Namespace:       provider.Metadata.Namespace,
			OwnerReferences: []OwnerReference{metadataProviderOwner(provider)},
		},
		Spec: PersistentVolumeClaimSpec{
			AccessModes: []string{accessModeReadWriteOnce},
			Resources: VolumeResourceRequirements{
				Requests: map[string]string{"storage": blockOf(provider.block()).cache},
			},
			StorageClassName: class,
		},
	}
}

// The Cached verdict, and the claim behind it. A claim on any other class is
// ReadWriteOnce, and a Job that mounts it and its own catalog claim on
// another node never starts. So with no per-node class the operator makes no
// claim, and each run asks the provider directly. The claim follows
// the create-once rule of every claim this operator writes.
func (o *operator) standDatasetsCache(ctx context.Context, provider *MetadataProvider) Condition {
	classes, err := ListStorageClasses(ctx, o.client)
	if err != nil {
		return Condition{Type: conditionCached, Status: ConditionFalse, Reason: reasonClaimFailed,
			Message: "could not list the StorageClasses: " + err.Error()}
	}
	names := perNodeClassNames(classes.Items)
	if len(names) == 0 {
		return Condition{Type: conditionCached, Status: ConditionFalse, Reason: reasonNoPerNodeClass,
			Message: "no StorageClass has the provisioner " + perNodeProvisioner +
				", so each run asks the provider again"}
	}
	claim := buildDatasetsClaim(provider, names[0])
	if err := o.standClaim(ctx, claim); err != nil {
		return Condition{Type: conditionCached, Status: ConditionFalse, Reason: reasonClaimFailed,
			Message: fmt.Sprintf("could not create the claim %s: %v", claim.Metadata.Name, err)}
	}
	return Condition{Type: conditionCached, Status: ConditionTrue, Reason: reasonPerNodeClass,
		Message: fmt.Sprintf("the claim %s on the class %s keeps the provider's answers", claim.Metadata.Name, names[0])}
}

// Where the nfo container mounts the cache, and the variable that names that
// path. A container that reads no variable reads the files from IMDb with no
// cache and logs nothing about it, because the cluster has no per-node class.
const (
	datasetsVolumeName    = "datasets"
	datasetsMountPath     = "/var/cache/liken/datasets"
	datasetsCacheVariable = "IMDB_CACHE"

	wikidataVolumeName    = "wikidata"
	wikidataMountPath     = "/var/cache/liken/wikidata"
	wikidataCacheVariable = "WIKIDATA_CACHE"
)

// The mount of each cached block in the nfo container.
type providerCacheMount struct {
	block, volume, path, variable string
}

var providerCacheMounts = []providerCacheMount{
	{providerBlockIMDb, datasetsVolumeName, datasetsMountPath, datasetsCacheVariable},
	{providerBlockWikidata, wikidataVolumeName, wikidataMountPath, wikidataCacheVariable},
}

// The mounts of the nfo container. The container mounts a cache read-write
// only when the Library's sources name a Ready provider of its block that
// holds a claim. A container with no mount asks the provider directly.
//
// The Job builder holds no report, so the mount does not depend on whether the
// fact has gaps in this run. A run with no gaps sends no request and writes
// nothing to the claim.
func mountDatasetsCache(library *Library, providers providerSet, nfo *Container) {
	for _, mount := range providerCacheMounts {
		if cachedSource(library, providers, mount.block) == nil {
			continue
		}
		nfo.VolumeMounts = append(nfo.VolumeMounts, VolumeMount{Name: mount.volume, MountPath: mount.path})
		nfo.Env = append(nfo.Env, EnvVar{Name: mount.variable, Value: mount.path})
	}
}

// The pod's volumes for those mounts, or none.
func datasetsCacheVolumes(library *Library, providers providerSet) []Volume {
	var volumes []Volume
	for _, mount := range providerCacheMounts {
		if provider := cachedSource(library, providers, mount.block); provider != nil {
			volumes = append(volumes, Volume{Name: mount.volume,
				PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{
					ClaimName: datasetsClaimName(provider.Metadata.Name),
				}})
		}
	}
	return volumes
}

// The first Ready source of one block, where its Cached condition is True.
func cachedSource(library *Library, providers providerSet, block string) *MetadataProvider {
	provider := readySource(library, providers, block)
	if provider == nil || !provider.cached() {
		return nil
	}
	return provider
}
