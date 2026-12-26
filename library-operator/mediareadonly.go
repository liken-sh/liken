package main

// mediareadonly.go is for a cluster whose media another installation writes,
// such as a test cluster that mounts the same volumes. No field of a Library
// stops the probe, the arrival, and the removals of the close container, so an
// annotation does it. Plan 81 is the setting for every Library.

import "slices"

// mediaReadOnlyAnnotation on a Catalog keeps each Job of the Catalog from
// writing to a media volume. Every value but "false" does, so a misspelled one
// is on the safe side.
const mediaReadOnlyAnnotation = "library.liken.sh/media-read-only"

func (c *NamespaceCatalog) readsMediaOnly() bool {
	value := c.Metadata.Annotations[mediaReadOnlyAnnotation]
	return value != "" && value != "false"
}

// followMediaReadOnly reads the namespaces whose Jobs must not write to the
// media in this pass. One Catalog of several is enough.
func (o *operator) followMediaReadOnly(catalogs map[string][]*NamespaceCatalog) {
	o.mediaHeld = map[string]bool{}
	for namespace, held := range catalogs {
		o.mediaHeld[namespace] = slices.ContainsFunc(held, (*NamespaceCatalog).readsMediaOnly)
	}
}

// mediaReadOnly says whether no Job of the namespace may write to the media.
func (o *operator) mediaReadOnly(namespace string) bool { return o.mediaHeld[namespace] }

// withoutMediaWriters leaves the walk and the close container of a Job. Every
// phase writes its ledgers to the volume, so a Job that only fills gaps is not
// due.
func (o *operator) withoutMediaWriters(namespace string, plan libraryJob, due bool) (libraryJob, bool) {
	if !o.mediaReadOnly(namespace) {
		return plan, due
	}
	plan.phases = nil
	return plan, due && plan.mode == jobModeWalk
}

// mountMediaReadOnly makes the kubelet mount the media read-only in each
// container of the Job, so a mistake in a program cannot write either. The
// close container then logs what it could not remove, and goes on.
func (o *operator) mountMediaReadOnly(job *Job) {
	if !o.mediaReadOnly(job.Metadata.Namespace) {
		return
	}
	for _, volume := range job.Spec.Template.Spec.Volumes {
		if volume.Name == libraryVolumeName || volume.Name == artVolumeName {
			volume.PersistentVolumeClaim.ReadOnly = true
		}
	}
	for _, container := range job.Spec.Template.Spec.Containers {
		for index := range container.VolumeMounts {
			mount := &container.VolumeMounts[index]
			mount.ReadOnly = mount.ReadOnly || mount.Name == libraryVolumeName || mount.Name == artVolumeName
		}
	}
}
