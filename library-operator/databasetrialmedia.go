package main

// databasetrialmedia.go is for a trial (databasetrial.go) on volumes that
// another cluster writes. A test cluster often mounts the media of another
// installation. No field of a Library stops the probe, the arrival, and the
// removals of the close container, so an annotation does it for the trial.
// Plan 81 is the setting for every Library.

// databaseTrialMediaAnnotation on a Catalog with a trial keeps each Job of the
// Catalog from writing to a media volume. Every value but "false" does, so a
// misspelled one is on the safe side.
const databaseTrialMediaAnnotation = "library.liken.sh/catalog-database-trial-media-read-only"

func (c *NamespaceCatalog) trialReadsMediaOnly() bool {
	value := c.Metadata.Annotations[databaseTrialMediaAnnotation]
	return value != "" && value != "false"
}

// mediaReadOnly says whether no Job of the namespace may write to the media.
func (o *operator) mediaReadOnly(namespace string) bool { return o.trials.mediaReadOnly[namespace] }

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
