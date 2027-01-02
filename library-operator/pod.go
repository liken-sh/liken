package main

// The containers of the scan and cleanup Jobs, and the pod template the cleanup
// Job runs.

// The containers, and the pod-local names of the two volumes they
// mount. The container names reach a person through kubectl logs, so
// they say what the container does rather than what it runs.

import "encoding/json"

const (
	scannerContainer  = "scan"
	cleanupContainer  = "cleanup"
	reporterContainer = "reporter"

	libraryVolumeName = "library"
	// artVolumeName is the art claim a franchises scan mounts beside its
	// storage claim. The storage holds the checkout and is read-only, so
	// the art the scan downloads lands on a claim of its own.
	artVolumeName = "art"
)

// Where the operator mounts the Library's claim, and for a franchises Job its
// art claim beside it. The root from the Library's spec is a path inside the
// first. A franchise's directory in the checkout and its art directory on the
// art claim carry the same name.
const (
	libraryMountPath = "/library"
	artMountPath     = "/art"
)

// scannerGracePeriod is how long the kubelet waits between the SIGTERM and the
// kill of the reporter, the recorder, the Jellyfin pods, and each pod of a Job.
// A container that is stopping finishes the write to the catalog that it is in.
const scannerGracePeriod = 90

// The room each container asks for. The requests are what the
// scheduler places the pod by, and they are small because both
// containers idle between walks. Only memory is capped: a container
// over its memory limit is killed, which is the failure worth having,
// where a CPU limit only throttles a walk that is already bounded by
// the volume it reads.
//
// SQLite runs inside each program that opens a Database, and its memory counts
// for the container. In a library of 1,750 films and one of 8,580 episodes, the
// largest resident memory was 41 MB for the walk, 30 to 42 MB for each phase,
// 42 MB for the close container, 46 MB for the placing of the end titles, and
// 31 MB for the reporter. The large library of the comparison measures it again
// (comparison/). It has stand-ins for ffprobe and ffmpeg, so what those take
// comes on top.
//
// The requests are above that, and the CRD names them: the descriptions of
// spec.containers state each one, and a limit below the request is refused. So
// a lower request is a change of the API.
//
// A Library changes any of these numbers in spec.containers, and
// containerresources.go holds the table they come from.
const (
	scannerCPURequest    = "10m"
	scannerMemoryRequest = "48Mi"
	scannerMemoryLimit   = "192Mi"

	walkMemoryRequest = "96Mi"
	walkMemoryLimit   = "256Mi"

	reporterMemoryRequest = "64Mi"

	// A worker that opens no Database.
	workerMemoryRequest = "32Mi"
)

// The scan container of a walk has a limit of its own, because what it
// holds grows with the longest series on the volume, and the close
// container of a library Job has the scanner's limit, because it builds
// the whole document a walk posts to its webhooks. The walk reads eight
// title folders at once, and a worker holds the rows of its
// whole folder: for a series, every episode, file, and stream under it.
// The collector then holds one write batch and the last folder it took.
// So eight long series in flight at once set the peak, and the number of
// folders on the volume does not.
//
// The page cache of the files the walk reads counts toward the container's
// usage as well, and can fill the rest of the limit. The kernel reclaims that
// cache before it kills a container, so a usage near the limit is not a walk
// about to fail.

// The pod shape of a Job with one container and no volume but the Database. The
// cleanup Job runs it.
func workerPodTemplate(library *Library, worker string, container Container) PodTemplateSpec {
	grace := int64(scannerGracePeriod)
	// A worker holds no Kubernetes credential, and the operator alone writes
	// the status. Without this the kubelet would mount the namespace's
	// default ServiceAccount token.
	noToken := false
	return PodTemplateSpec{
		Metadata: ObjectMeta{
			Labels: workerLabels(library.Metadata.Name, worker),
		},
		Spec: PodSpec{
			// Never, because a Job's pod runs to completion, and a
			// restart in place would hide the failure the Job reports.
			RestartPolicy:                 "Never",
			TerminationGracePeriodSeconds: &grace,
			AutomountServiceAccountToken:  &noToken,
			Containers:                    []Container{container},
		},
	}
}

// LibraryOwner ties the pod's life to the Library's. Controller is
// true because exactly one thing manages this pod, and the UID is what
// the garbage collector matches: a Library deleted and recreated under
// the same name is a different owner, and the old pod goes.
func libraryOwner(library *Library) OwnerReference {
	return OwnerReference{
		APIVersion: libraryAPIVersion,
		Kind:       "Library",
		Name:       library.Metadata.Name,
		UID:        library.Metadata.UID,
		Controller: true,
	}
}

// ScannerSidecar builds the container that walks the volume. It runs
// the image of the programs in its scan role, unless the kind's
// settings block names an image of its own, which is how a person
// supplies a scanner the project does not ship.
//
// The container learns which Library it serves from its environment
// alone, because it holds no API credential to look one up with. The
// claim is mounted read-only, so a scanner cannot write to the media
// volume whatever it does.
//
// No folder is a full walk, and a list names the folders to rescan. The
// Job's own name arrives through the downward API, because the scanner
// writes it into the runs row.
func scannerSidecar(library *Library, paths []string, image string) Container {
	single := ""
	if len(paths) == 1 {
		single = paths[0]
	}
	if settings := library.Spec.settings(); settings != nil && settings.Image != "" {
		image = settings.Image
	}
	resources := library.Spec.containerResources(scannerContainer)
	env := []EnvVar{
		{Name: libraryNamespaceVariable, Value: library.Metadata.Namespace},
		{Name: libraryNameVariable, Value: library.Metadata.Name},
		{Name: libraryKindVariable, Value: library.Spec.Kind},
		{Name: libraryRootVariable, Value: library.Spec.Storage.Root},
		{Name: catalogDatabaseVariable, Value: databaseMountPath},
		{Name: libraryIgnoreVariable, Value: ignoreValue(library)},
		{Name: libraryArtVariable, Value: artPathOf(library)},
		{Name: scanPathVariable, Value: single},
		{Name: scanPathsVariable, Value: scanPathsValue(paths)},
		{Name: jobNameVariable, ValueFrom: &EnvVarSource{
			FieldRef: &ObjectFieldSelector{FieldPath: jobNameFieldPath},
		}},
	}
	return Container{
		Name:            scannerContainer,
		Image:           image,
		Command:         []string{programsBinary, scanMode},
		Env:             env,
		VolumeMounts:    scannerMounts(library),
		Resources:       resources,
		SecurityContext: unprivileged(),
	}
}

// Unprivileged is the security context every container of this operator
// carries. Each reads and writes mounted volumes, so none needs a capability,
// and none may gain one.
func unprivileged() *SecurityContext {
	escalation := false
	return &SecurityContext{
		Capabilities:             &Capabilities{Drop: []string{"ALL"}},
		AllowPrivilegeEscalation: &escalation,
	}
}

// scannerMounts are the storage claim every scanner mounts read-only, and
// the art claim a franchises scanner mounts writable beside it.
func scannerMounts(library *Library) []VolumeMount {
	mounts := []VolumeMount{
		{Name: libraryVolumeName, MountPath: libraryMountPath, ReadOnly: true},
	}
	if library.Spec.artClaim() != "" {
		mounts = append(mounts, VolumeMount{Name: artVolumeName, MountPath: artMountPath})
	}
	return mounts
}

// artPathOf is where the art claim is mounted. The scanner learns it from
// its environment alone, because the pod carries no credential to read
// the Library with. It is empty for a library that names no art claim, and
// that scanner downloads nothing.
func artPathOf(library *Library) string {
	if library.Spec.artClaim() == "" {
		return ""
	}
	return artMountPath
}

// The ignore list travels as one JSON value, so a folder name of any
// character reaches the scanner whole.
func ignoreValue(library *Library) string {
	ignore, _ := json.Marshal(library.Spec.Ignore)
	return string(ignore)
}
