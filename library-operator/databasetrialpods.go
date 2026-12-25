package main

// databasetrialpods.go moves the pods of a trial (databasetrial.go) onto the
// Database. It changes what the builders made, so the builders know nothing of
// a trial, and a pod outside one is as before.

import (
	"context"
	"path"
	"slices"
	"time"
)

// The volume of the Database in a pod. The socket in it needs a short path.
const (
	databaseVolumeName = "catalog-database"
	databaseMountPath  = "/var/lib/library-catalog"
	databaseDriver     = "sqlite.liken.sh"
)

// databaseWait is how long a pod waits for the rows on a machine that never had
// a copy. The volume then comes up without them. Programs that need the rows
// ask the agent.
const databaseWait = "30s"

// walkMarksFile is on the volume of the phases, which ends with the pod.
const walkMarksFile = "walk-marks.sqlite"

func trialVolume(database string) Volume {
	return Volume{Name: databaseVolumeName, CSI: &CSIVolumeSource{Driver: databaseDriver,
		VolumeAttributes: map[string]string{"database": database, "waitForData": databaseWait}}}
}

func annotated(annotations map[string]string, database string) map[string]string {
	marked := map[string]string{catalogDatabaseAnnotation: database}
	for key, value := range annotations {
		marked[key] = value
	}
	return marked
}

// onDatabase puts the containers of a pod that talk to the catalog's agent on
// the Database, and takes the agent and its volume away.
func onDatabase(spec *PodSpec, database string) {
	spec.InitContainers = slices.DeleteFunc(spec.InitContainers, func(container Container) bool {
		return container.Name == catalogContainer
	})
	spec.Volumes = append(slices.DeleteFunc(spec.Volumes, func(volume Volume) bool {
		return volume.Name == catalogVolumeName
	}), trialVolume(database))
	for index := range spec.Containers {
		container := &spec.Containers[index]
		at := slices.IndexFunc(container.Env, func(each EnvVar) bool { return each.Name == catalogAPIVariable })
		if at < 0 {
			continue
		}
		container.Env[at] = EnvVar{Name: catalogDatabaseVariable, Value: databaseMountPath}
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

// setEnv changes a variable where the container has it.
func setEnv(container *Container, name, value string) {
	for index := range container.Env {
		if container.Env[index].Name == name {
			container.Env[index].Value = value
		}
	}
}

// moveJob puts a Job on the Database of the trial, where there is one. named has
// the resources that the Library of the Job names itself.
func (d *trialDesk) moveJob(job *Job, named LibraryContainers) {
	if d == nil {
		return
	}
	job.Metadata.Annotations = annotated(job.Metadata.Annotations, d.database)
	job.Spec.Template.Metadata.Annotations = annotated(job.Spec.Template.Metadata.Annotations, d.database)
	onDatabase(&job.Spec.Template.Spec, d.database)
	for index := range job.Spec.Template.Spec.Containers {
		container := &job.Spec.Template.Spec.Containers[index]
		setEnv(container, handoffTimeoutVariable, trialHandoffTimeout.String())
		holdDatabase(container, containerRows[container.Name].named(named))
	}
}

// trialDialogueIndex is beside the index of the Corrosion catalog on the claim
// of the screen, so each catalog keeps its own.
const trialDialogueIndex = "dialogue-database.db"

// moveScreen puts the browser on the Database, where there is a trial. The
// screen keeps its claims: the progress agent and the browser's index use them,
// and the catalog's agent finds its file there when the trial ends.
func (d *trialDesk) moveScreen(pod *Pod) {
	if d == nil {
		return
	}
	pod.Metadata.Annotations = annotated(pod.Metadata.Annotations, d.database)
	pod.Spec.InitContainers = slices.DeleteFunc(pod.Spec.InitContainers, func(container Container) bool {
		return container.Name == catalogContainer
	})
	pod.Spec.Volumes = append(pod.Spec.Volumes, trialVolume(d.database))
	for index := range pod.Spec.Containers {
		browser := &pod.Spec.Containers[index]
		if browser.Name != browserContainer {
			continue
		}
		for at := 0; at+1 < len(browser.Args); at++ {
			switch browser.Args[at] {
			case "--catalog":
				browser.Args[at+1] = path.Join(databaseMountPath, storeFileName)
			case "--updates":
				browser.Args[at], browser.Args[at+1] = "--catalog-socket", path.Join(databaseMountPath, storeAgentName)
			}
		}
		browser.Args = append(browser.Args, "--dialogue-index", path.Join(catalogStatePath, trialDialogueIndex))
		setEnv(browser, libraryCatalogTotalsTopicVariable, catalogTotalsTopic(d.base, pod.Metadata.Namespace))
		browser.VolumeMounts = append(browser.VolumeMounts,
			VolumeMount{Name: databaseVolumeName, MountPath: databaseMountPath, ReadOnly: true})
	}
}

func trialReporterName(catalog *NamespaceCatalog) string {
	return catalogStoreName(catalog.Metadata.Name) + "-trial"
}

// buildTrialReporterPod is the reporter of the Database. The pod has no label
// of a store and none of a member, because it is no copy of the Corrosion
// catalog and runs no agent.
func buildTrialReporterPod(catalog *NamespaceCatalog, desk *trialDesk, image, busAddress string) *Pod {
	grace := int64(scannerGracePeriod)
	noToken := false
	name := trialReporterName(catalog)
	reporter := reporterSidecar(catalog, image, busAddress, desk.base)
	// The broker ends the connection of another client with the same
	// identifier, and the identifier has this name in it.
	setEnv(&reporter, catalogNameVariable, name)
	pod := &Pod{
		APIVersion: podAPIVersion,
		Kind:       "Pod",
		Metadata: ObjectMeta{
			Name:            name,
			Namespace:       catalog.Metadata.Namespace,
			Labels:          map[string]string{scannerLabelKey: catalogLabelValue},
			Annotations:     annotated(nil, desk.database),
			OwnerReferences: []OwnerReference{catalogObjectOwner(catalog)},
		},
		Spec: PodSpec{
			RestartPolicy:                 "Always",
			TerminationGracePeriodSeconds: &grace,
			AutomountServiceAccountToken:  &noToken,
			Containers:                    []Container{reporter},
		},
	}
	onDatabase(&pod.Spec, desk.database)
	holdDatabase(&pod.Spec.Containers[0], ContainerResources{})
	// The reporter only reads.
	for _, container := range pod.Spec.Containers {
		for at := range container.VolumeMounts {
			container.VolumeMounts[at].ReadOnly = true
		}
	}
	return pod
}

// standTrialReporter creates the reporter of a trial, and deletes it when the
// trial is over. Without a trial it sends no request, unless there is a pod to
// delete.
func (o *operator) standTrialReporter(ctx context.Context, catalog *NamespaceCatalog, now time.Time) error {
	namespace := catalog.Metadata.Namespace
	if desk := o.trialIn(namespace); desk != nil {
		_, err := o.standPod(ctx, buildTrialReporterPod(catalog, desk, o.scannerImage, o.broker.address), now)
		return err
	}
	if o.reads == nil {
		return nil
	}
	name := trialReporterName(catalog)
	live, held := o.reads.pods[libraryKey(namespace, name)]
	if !held || live.Metadata.DeletionTimestamp != "" {
		return nil
	}
	if err := DeletePod(ctx, o.client, namespace, name); err != nil {
		return err
	}
	o.forgetPod(namespace, name)
	return nil
}

// catalogAgents leaves the pods with an agent of the Corrosion catalog. The
// pods of a trial have none, and as peers they would only be addresses that
// nobody answers.
func catalogAgents(members []Pod) []Pod {
	var agents []Pod
	for _, pod := range members {
		if pod.Metadata.Annotations[catalogDatabaseAnnotation] == "" {
			agents = append(agents, pod)
		}
	}
	return agents
}
