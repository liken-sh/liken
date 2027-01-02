package main

// enrichjob.go builds the one Job a Library runs. The Job runs the walk in
// walk mode, and every phase the Library's sources serve, as regular
// containers that start together, and each opens the catalog's Database. A
// close container writes the run's start, waits for every phase's mark,
// publishes the work list of each heavy fact the Library runs, and hands off.
//
// The pod names every phase and the facts each runs, so a person reads the
// Job's work with kubectl get pod, and the operator holds no order of its
// own.

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The modes of the program that the containers of the Job run: scan in the scan
// container, facts in each phase, and close in the last container.
//
// close starts with the phases and does no work on titles. It writes the run's
// start first, so the operator reads a run in flight from the moment the Job
// starts. At the end it waits for the mark of every phase, derives the sets and
// the mark estimates, writes the finished run, and waits until every row of
// the Job is safe on other machines. Last, it posts the walk to the Library's
// webhooks.
const (
	scanMode  = "scan"
	factsMode = "facts"
	closeMode = "close"
)

// The two modes of a library Job. A walk runs the scan container and every
// phase the sources serve. A gap Job runs no scan and only the phases whose
// gaps the last report counted. The mode is the Job's worker label, so a
// person lists the walks of a Library with one selector.
const (
	jobModeWalk = "walk"
	jobModeGaps = "gaps"
)

// The annotation a Job carries with the time the operator created it, in
// RFC 3339. The scheduler reads the newest walk and the newest failure off
// it, because a report can reach the operator after the Job it describes
// has finished.
const jobCreatedAnnotation = "library.liken.sh/created"

// The annotation a walk of folders carries with the folders, as the JSON
// list SCAN_PATHS holds. A walk with none is a full walk, and the scheduler
// reads the last full walk's start off it.
const jobPathsAnnotation = "library.liken.sh/paths"

// What one library Job covers: its mode, the folders a walk rescans and none
// for a full walk, and the phases it runs in the table's order.
type libraryJob struct {
	mode   string
	paths  []string
	phases []servedPhase
	// Whether the Database has the rows of an earlier walk (walkedBefore).
	walked bool
	// The household's subtitle languages, which the close container's mark
	// estimates read.
	subtitleLanguages []string
	// The subgenres of the namespace's Catalog, which every container that
	// reads a title's folder scores the title against.
	subgenres []CatalogSubgenre
	// Why the pass starts the Job, in the words of the log line.
	cause string
}

// What the Job covers, in the words of the log line: a full walk or a walk
// of some folders, or a Job that fills gaps, with the phases it runs. The
// folders appear only as a count, because a folder carries a title.
func (j libraryJob) described() string {
	names := make([]string, 0, len(j.phases))
	for _, phase := range j.phases {
		names = append(names, phase.name)
	}
	phases := "no phases"
	if len(names) > 0 {
		phases = "the phases " + strings.Join(names, ", ")
	}
	switch {
	case j.mode == jobModeGaps:
		return "a job that fills gaps with " + phases
	case len(j.paths) > 0:
		return "a walk of " + counted(len(j.paths), "folder") + " with " + phases
	}
	return "a full walk with " + phases
}

// The images a library Job and the worker Jobs run: that of the programs, the
// one with ffmpeg for the phases that open a media file, and those of the
// appearances and titles workers.
type jobImages struct {
	programs    string
	ffmpeg      string
	appearances string
	titles      string
}

// The Job's name: the Library, the mode, and the creation time in base 36,
// so a person reads which kind of run it is and no two Jobs share a name.
func libraryJobName(library, mode string, created time.Time) string {
	return library + "-" + mode + "-" + strconv.FormatInt(created.UnixNano(), 36)
}

// The library Job, owned by the Library so the garbage collector takes it
// with the Library.
func buildLibraryJob(library *Library, providers providerSet, languages []string,
	plan libraryJob, images jobImages, bus busEndpoint, created time.Time) *Job {
	backoff, ttl := int32(scanBackoffLimit), int32(scanJobTTL)
	deadline := int64(libraryJobDeadline / time.Second)
	labels := workerLabels(library.Metadata.Name, plan.mode)
	annotations := map[string]string{jobCreatedAnnotation: created.UTC().Format(time.RFC3339Nano)}
	if len(plan.paths) > 0 {
		annotations[jobPathsAnnotation] = scanPathsValue(plan.paths)
	}
	return &Job{
		APIVersion: batchAPIVersion,
		Kind:       "Job",
		Metadata: ObjectMeta{
			Name:            libraryJobName(library.Metadata.Name, plan.mode, created),
			Namespace:       library.Metadata.Namespace,
			Labels:          labels,
			Annotations:     annotations,
			OwnerReferences: []OwnerReference{libraryOwner(library)},
		},
		Spec: JobSpec{
			BackoffLimit:            &backoff,
			ActiveDeadlineSeconds:   &deadline,
			TTLSecondsAfterFinished: &ttl,
			Template:                libraryPodTemplate(library, providers, languages, plan, images, bus),
		},
	}
}

// The names of the containers the close container waits for: the scan in
// walk mode, and every phase.
func (plan libraryJob) included() []string {
	var names []string
	if plan.mode == jobModeWalk {
		names = append(names, scanPhase)
	}
	for _, phase := range plan.phases {
		names = append(names, phase.name)
	}
	return names
}

// The pod the library Job runs.
func libraryPodTemplate(library *Library, providers providerSet, languages []string,
	plan libraryJob, images jobImages, bus busEndpoint) PodTemplateSpec {
	grace := int64(scannerGracePeriod)
	// No container holds a Kubernetes credential. Each reads its work from
	// the catalog and takes a provider key through a secretKeyRef, so
	// nothing in this pod reads the API server.
	noToken := false

	included := plan.included()
	var containers []Container
	if plan.mode == jobModeWalk {
		containers = append(containers, walkContainer(library, plan, languages, images.programs))
	}
	for _, phase := range plan.phases {
		containers = append(containers, phaseContainer(library, providers, languages, plan, phase,
			phaseNeedsOf(phase.name, included), images))
	}
	closing := enrichContainer(library, closeMode, closeMode, plan.paths, images.programs)
	withPhaseEnv(&closing, plan, included)
	if len(plan.subtitleLanguages) > 0 {
		closing.Env = append(closing.Env, EnvVar{Name: librarySubtitleLanguagesVariable,
			Value: strings.Join(plan.subtitleLanguages, ",")})
	}
	if facts := workListFacts(library); len(facts) > 0 {
		closing.Env = append(closing.Env, EnvVar{Name: libraryWorkListsVariable, Value: strings.Join(facts, ",")})
		closing.Env = append(closing.Env, bus.env()...)
	}
	if lengths := workListLengths(library); lengths != "" {
		closing.Env = append(closing.Env, EnvVar{Name: libraryWorkListLengthsVariable, Value: lengths})
	}
	containers = append(containers, closing)
	withWebhookEnv(library, plan, containers)

	spec := PodSpec{
		RestartPolicy:                 "Never",
		TerminationGracePeriodSeconds: &grace,
		AutomountServiceAccountToken:  &noToken,
		Containers:                    containers,
		Volumes:                       libraryJobVolumes(library, providers, included),
	}
	return PodTemplateSpec{
		Metadata: ObjectMeta{Labels: workerLabels(library.Metadata.Name, plan.mode),
			Annotations: subgenresAnnotations(plan.subgenres)},
		Spec: spec,
	}
}

// The heavy facts the Library runs, whose lists the close container
// publishes.
func workListFacts(library *Library) []string {
	var facts []string
	for _, worker := range factWorkers {
		if worker.enabled(library) {
			facts = append(facts, worker.fact)
		}
	}
	return facts
}

// The volumes of the pod. The scan container mounts the storage claim
// read-only, so a scanner a person supplies never writes the media. The
// phases write into the claim a screen reads. For movies and series that is
// the storage claim, beside the media, so the storage volume is read-write.
// For a franchises library it is the art claim, which the scan also writes
// the downloaded art into. No container of that Job writes the storage
// claim, so the storage volume is read-only, which a claim on git-csi-driver
// requires before its pod starts. A Job that runs
// the nfo phase also holds the cache of the IMDb dataset files, where the
// Library's sources name an imdb provider that has one.
func libraryJobVolumes(library *Library, providers providerSet, included []string) []Volume {
	volumes := []Volume{
		{Name: libraryVolumeName, PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{
			ClaimName: library.Spec.Storage.Claim,
			ReadOnly:  phaseVolumeOf(library) != libraryVolumeName,
		}},
		// The marks and the .nfo locks. An emptyDir is local to the node, so
		// flock reaches every container, and a retried pod starts clean.
		{Name: phasesVolumeName, EmptyDir: &EmptyDirVolumeSource{}},
	}
	if claim := library.Spec.artClaim(); claim != "" {
		volumes = append(volumes, Volume{
			Name:                  artVolumeName,
			PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{ClaimName: claim},
		})
	}
	if slices.Contains(included, nfoContainerName) {
		volumes = append(volumes, datasetsCacheVolumes(library, providers)...)
	}
	return volumes
}

// The volume the phases write into at the library mount: the art claim of a
// franchises library, which holds the files its screen reads, and the
// storage claim of every other kind.
func phaseVolumeOf(library *Library) string {
	if library.Spec.artClaim() != "" {
		return artVolumeName
	}
	return libraryVolumeName
}

// The scan container of a walk: the scanner, with the phases volume where it
// writes its mark.
func walkContainer(library *Library, plan libraryJob, languages []string, image string) Container {
	scan := scannerSidecar(library, plan.paths, image)
	scan.Env = append(scan.Env,
		EnvVar{Name: libraryPhasesVariable, Value: phasesMountPath},
		EnvVar{Name: walkedBeforeVariable, Value: strconv.FormatBool(plan.walked)},
		EnvVar{Name: syncTimeoutVariable, Value: defaultSyncTimeout.String()},
	)
	scan.Env = append(scan.Env, dialogueLanguagesEnv(library, plan, languages)...)
	scan.Env = append(scan.Env, subgenresEnv(plan.subgenres)...)
	scan.VolumeMounts = append(scan.VolumeMounts, VolumeMount{Name: phasesVolumeName, MountPath: phasesMountPath})
	return scan
}

// One phase's container. The phases that open a media file run on the ffmpeg
// image, and each takes the memory line its work needs.
func phaseContainer(library *Library, providers providerSet, languages []string, plan libraryJob,
	phase servedPhase, needs []string, images jobImages) Container {
	image := images.programs
	if phase.name == factProbe || phase.name == trailerFileContainerName {
		image = images.ffmpeg
	}
	container := factsContainer(library, phase.name, phase.served, plan.paths, image)
	// The nfo container alone mounts the cache of the IMDb dataset files.
	if phase.name == nfoContainerName {
		mountDatasetsCache(library, providers, &container)
	}
	// The source order, the keys, and the languages travel in one
	// environment, so a container asks its providers in the order
	// spec.sources names them and ranks by one list.
	container.Env = append(container.Env, providerEnv(library, providers, languages)...)
	container.Env = append(container.Env, dialogueLanguagesEnv(library, plan, languages)...)
	container.Env = append(container.Env, subgenresEnv(plan.subgenres)...)
	container.Env = append(container.Env, EnvVar{Name: libraryPhaseNeedsVariable, Value: strings.Join(needs, ",")})
	withPhaseEnv(&container, plan, nil)
	return container
}

// What every container but the scan shares: the worker its counts go under and
// the phases volume. The close container
// also names every phase it waits for.
func withPhaseEnv(container *Container, plan libraryJob, waits []string) {
	container.Env = append(container.Env,
		// Every container of the Job counts under one worker, because the
		// Job writes one runs row, under that worker.
		EnvVar{Name: libraryWorkerVariable, Value: workerEnrich},
		EnvVar{Name: libraryPhasesVariable, Value: phasesMountPath},
		EnvVar{Name: walkedBeforeVariable, Value: strconv.FormatBool(plan.walked)},
	)
	if waits != nil {
		container.Env = append(container.Env, EnvVar{Name: libraryPhaseNeedsVariable, Value: strings.Join(waits, ",")})
	}
	container.VolumeMounts = append(container.VolumeMounts,
		VolumeMount{Name: phasesVolumeName, MountPath: phasesMountPath})
}

// One container of the image of the programs. Its name is the phase and its
// command is the role, and it learns everything else from the environment,
// because it holds no credential to look a Library up with. The kind's own
// image is the scanner's alone: a scanner a person supplies runs no phase.
func enrichContainer(library *Library, name, role string, paths []string, image string) Container {
	return Container{
		Name:    name,
		Image:   image,
		Command: []string{programsBinary, role},
		Env: []EnvVar{
			{Name: libraryContainerVariable, Value: name},
			{Name: libraryNamespaceVariable, Value: library.Metadata.Namespace},
			{Name: libraryNameVariable, Value: library.Metadata.Name},
			{Name: libraryKindVariable, Value: library.Spec.Kind},
			{Name: libraryRootVariable, Value: library.Spec.Storage.Root},
			{Name: catalogDatabaseVariable, Value: databaseMountPath},
			{Name: libraryIgnoreVariable, Value: ignoreValue(library)},
			{Name: libraryRefreshVariable, Value: refreshValue(library)},
			{Name: scanPathsVariable, Value: scanPathsValue(paths)},
			{Name: handoffTimeoutVariable, Value: defaultHandoffTimeout.String()},
			{Name: syncTimeoutVariable, Value: defaultSyncTimeout.String()},
			{Name: jobNameVariable, ValueFrom: &EnvVarSource{
				FieldRef: &ObjectFieldSelector{FieldPath: jobNameFieldPath},
			}},
		},
		VolumeMounts: []VolumeMount{
			{Name: phaseVolumeOf(library), MountPath: libraryMountPath},
		},
		Resources:       library.Spec.containerResources(name),
		SecurityContext: unprivileged(),
	}
}

// A container that runs facts. Its name is the phase, and LIBRARY_FACTS names
// the facts it runs in order, so the pod reads as the work and one container
// fills more than one gap.
func factsContainer(library *Library, name string, facts []string, paths []string, image string) Container {
	container := enrichContainer(library, name, factsMode, paths, image)
	container.Env = append(container.Env,
		EnvVar{Name: libraryFactsVariable, Value: strings.Join(facts, ",")})
	return container
}

// The refresh and retry times travel as one JSON value, the way the
// ignore list does, so a fact of any name reaches the container whole. A
// Library that names none writes an empty value. The walk is not a fact
// and no container runs it, so it does not travel.
func refreshValue(library *Library) string {
	times := factReopenTimes(library)
	if len(times.Refresh) == 0 && len(times.Retry) == 0 {
		return ""
	}
	value, _ := json.Marshal(times)
	return string(value)
}

// The time of each fact a Library named in one of the two fields, and the
// zero time for every fact it did not.
type refreshTimes map[string]time.Time

// The times that reopen a gap: spec.refresh, which stops every attempt
// before its time from counting, and spec.retry, which stops only the
// attempts before its time that found nothing. Both travel as one value, so
// a container and the reporter read them together.
type reopenTimes struct {
	Refresh refreshTimes `json:"refresh,omitempty"`
	Retry   refreshTimes `json:"retry,omitempty"`
}

// The refresh and retry times of the facts a Library names, which the
// containers and the reporter read. The walk is not a fact, so it is in
// neither map.
func factReopenTimes(library *Library) reopenTimes {
	return reopenTimes{Refresh: containerFactTimes(library.Spec.Refresh),
		Retry: containerFactTimes(library.Spec.Retry)}
}

// The times of one of the two fields for the facts a Job's containers run.
// A field that names none of them reads as no map, so the JSON leaves it
// out.
func containerFactTimes(times map[string]time.Time) refreshTimes {
	var facts refreshTimes
	for name, at := range times {
		if isContainerFact(name) {
			if facts == nil {
				facts = refreshTimes{}
			}
			facts[name] = at
		}
	}
	return facts
}

// ffprobe and ffmpeg are child processes of the probe container, so their
// memory counts against the container's limit. ffprobe holds about 60 MB
// while it reads one file, whatever the file's size. To measure a video's
// active area, the probe runs ffmpeg once for each of 8 samples, one at a
// time, and each run decodes one frame on one thread. The decoder of a
// 3840x2160 HEVC frame allocates its reference frames, so the container
// needs more than 256Mi. Plan 102 has the measurement.
const probeMemoryLimit = "640Mi"
