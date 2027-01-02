package main

// databasevolume.go mounts the two Databases in the pods that open them. The
// kubelet mounts one through the CSI driver of sqlite-operator, which makes a
// copy of the rows on the machine of the pod.

import (
	"maps"
	"path"
)

// The volumes of the Databases in a pod. The socket in each needs a short path.
const (
	databaseVolumeName         = "catalog-database"
	databaseMountPath          = "/var/lib/library-catalog"
	progressDatabaseVolumeName = "progress-database"
	progressDatabaseMountPath  = "/var/lib/library-progress"
	databaseDriver             = "sqlite.liken.sh"
)

// The names of the files in the volume of a Database: the SQLite file, which
// each program opens itself, and the socket on which the agent of the machine
// says which rows changed.
const (
	storeFileName  = "database.sqlite"
	storeAgentName = "notify.sock"
)

// databaseWait is how long a pod waits for the rows on a machine that never had
// a copy. The volume then comes up without them. Programs that need the rows
// ask the agent.
const databaseWait = "30s"

// walkMarksFile is on the volume of the phases, which ends with the pod.
const walkMarksFile = "walk-marks.sqlite"

func databaseVolume(volume, database string) Volume {
	return Volume{Name: volume, CSI: &CSIVolumeSource{Driver: databaseDriver,
		VolumeAttributes: map[string]string{"database": database, "waitForData": databaseWait}}}
}

// catalogDatabaseAnnotation has the name of the Database whose rows a Job uses.
const catalogDatabaseAnnotation = "library.liken.sh/catalog-database"

func annotated(annotations map[string]string, database string) map[string]string {
	marked := map[string]string{catalogDatabaseAnnotation: database}
	maps.Copy(marked, annotations)
	return marked
}

// mountCatalog gives a Job the Database of the catalog, in each container whose
// environment names it.
func mountCatalog(job *Job, database string) {
	job.Metadata.Annotations = annotated(job.Metadata.Annotations, database)
	template := &job.Spec.Template
	template.Metadata.Annotations = annotated(template.Metadata.Annotations, database)
	template.Spec.Volumes = append(template.Spec.Volumes, databaseVolume(databaseVolumeName, database))
	for index := range template.Spec.Containers {
		container := &template.Spec.Containers[index]
		if !opensCatalog(container) {
			continue
		}
		for _, mount := range container.VolumeMounts {
			if mount.Name == phasesVolumeName {
				container.Env = append(container.Env, EnvVar{Name: walkMarksVariable,
					Value: path.Join(mount.MountPath, walkMarksFile)})
			}
		}
		container.VolumeMounts = append(container.VolumeMounts,
			VolumeMount{Name: databaseVolumeName, MountPath: databaseMountPath})
	}
}

func opensCatalog(container *Container) bool {
	for _, variable := range container.Env {
		if variable.Name == catalogDatabaseVariable {
			return true
		}
	}
	return false
}
