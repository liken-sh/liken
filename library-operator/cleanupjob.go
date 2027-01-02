package main

// The cleanup Job is what a deleting Library becomes on its way
// out: it runs the image of the programs in its cleanup role on the
// catalog's Database, and it mounts no media volume, because it reads no media.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// The mode of the program that deletes a departed Library's rows out of the
// namespace's catalog. A pod does this work and the operator cannot, because
// only a pod mounts the Database. The Job exits zero only when its deletes are
// safe on other machines, and the operator releases the Library's finalizer on
// that exit.
const cleanupMode = "cleanup"

// The Job one departure becomes, named from the Library, so
// every pass names the same Job and the report names it back.
func cleanupJobName(library string) string {
	return library + "-cleanup"
}

// The Job that sweeps one library's rows, built from the Library
// and the operator's own settings alone.
func buildCleanupJob(library *Library, programsImage string) *Job {
	backoff, ttl := int32(scanBackoffLimit), int32(scanJobTTL)
	deadline := int64(libraryJobDeadline / time.Second)
	return &Job{
		APIVersion: batchAPIVersion,
		Kind:       "Job",
		Metadata: ObjectMeta{
			Name:            cleanupJobName(library.Metadata.Name),
			Namespace:       library.Metadata.Namespace,
			Labels:          workerLabels(library.Metadata.Name, workerCleanup),
			OwnerReferences: []OwnerReference{libraryOwner(library)},
		},
		Spec: JobSpec{
			BackoffLimit:            &backoff,
			ActiveDeadlineSeconds:   &deadline,
			TTLSecondsAfterFinished: &ttl,
			Template: workerPodTemplate(library, workerCleanup,
				cleanupSidecar(library, programsImage)),
		},
	}
}

// The container that runs the sweep. It learns its library from
// its environment alone, and the Job's own name reaches it through
// the downward API, because it writes that name into the runs row.
func cleanupSidecar(library *Library, image string) Container {
	return Container{
		Name:    cleanupContainer,
		Image:   image,
		Command: []string{programsBinary, cleanupMode},
		Env: []EnvVar{
			{Name: libraryNamespaceVariable, Value: library.Metadata.Namespace},
			{Name: libraryNameVariable, Value: library.Metadata.Name},
			{Name: catalogDatabaseVariable, Value: databaseMountPath},
			{Name: jobNameVariable, ValueFrom: &EnvVarSource{
				FieldRef: &ObjectFieldSelector{FieldPath: jobNameFieldPath},
			}},
		},
		Resources:       library.Spec.containerResources(cleanupContainer),
		SecurityContext: unprivileged(),
	}
}

// The cleanup Job that stands after this pass. There is no
// template hash here, the one departure from every other object this
// operator stands: the Job exists for one teardown, and a rebuild would
// restart the sweep it is running. A Job that failed is deleted on a
// backoff and created again, because its name is fixed and a new Job
// takes the name only after the failed one is gone.
func (o *operator) standCleanupJob(ctx context.Context, library *Library, jobs []Job) (*Job, error) {
	namespace, name := library.Metadata.Namespace, library.Metadata.Name
	live := cleanupJobOf(jobs, namespace, name)
	if live == nil {
		if !o.mayStandCleanup(libraryKey(namespace, name)) {
			return nil, nil
		}
		job := buildCleanupJob(library, o.programsImage)
		mountCatalog(job, o.databases[namespace].catalog.name)
		created, err := o.createJob(ctx, job)
		if errors.Is(err, apiclient.ErrConflict) {
			// Another writer created it first, which is the state this
			// create was for; the next pass reads it.
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		o.logf("library %s/%s is deleting: created the job %s to sweep its rows from the catalog",
			namespace, name, created.Metadata.Name)
		return created, nil
	}
	if live.Metadata.DeletionTimestamp != "" {
		return live, nil
	}
	if live.gaveUp() {
		if err := o.deleteJob(ctx, namespace, cleanupJobName(name)); err != nil {
			return nil, err
		}
	}
	return live, nil
}

// The cleanup Job of one Library out of the Jobs the pass
// listed, or nil when none stands.
func cleanupJobOf(jobs []Job, namespace, library string) *Job {
	held := jobsOf(jobs, namespace, library, workerCleanup)
	if len(held) == 0 {
		return nil
	}
	return &held[0]
}

// The sentence a person acts on when a cleanup Job will not
// finish, in the cluster's own counts.
func cleanupBlocker(job *Job) string {
	if job == nil || !job.gaveUp() {
		return ""
	}
	return fmt.Sprintf("the cleanup job %s failed after %d attempts",
		job.Metadata.Name, job.Status.Failed)
}

// The recreate backoff for a cleanup Job that keeps failing. The
// first stand is immediate, and each later one waits double the last,
// up to the cap, the same shape the kubelet's own crash backoff has.
var (
	cleanupBackoffBase = 10 * time.Second
	cleanupBackoffCap  = 5 * time.Minute
)

// cleanupStand is one departing library's stand count and the
// earliest time it may stand its cleanup Job again.
type cleanupStand struct {
	count int
	next  time.Time
}

// mayStandCleanup never answers no forever: the wait grows to the
// cap and stops there, so the pass keeps trying for as long as the
// Library is deleting.
func (o *operator) mayStandCleanup(key string) bool {
	now := time.Now()
	state := o.cleanupStands[key]
	if now.Before(state.next) {
		return false
	}
	state.count++
	state.next = now.Add(cleanupBackoffDelay(state.count))
	o.cleanupStands[key] = state
	return true
}

// cleanupBackoffDelay is the base doubled once per stand, capped, so
// a long run of failures never overflows the duration.
func cleanupBackoffDelay(count int) time.Duration {
	delay := cleanupBackoffBase
	for range count - 1 {
		delay *= 2
		if delay >= cleanupBackoffCap {
			return cleanupBackoffCap
		}
	}
	return delay
}

// The departing Library's rows are gone once its cleanup Job exited
// zero. The Job exits zero only after its deletes were safe on other
// machines, so the catalog holds no row of the library.
func cleanupComplete(job *Job) bool {
	return job != nil && job.Status.Succeeded > 0
}

// The cleanup Job of a released Library goes with its pods.
func (o *operator) retireCleanupJob(ctx context.Context, namespace, library string) error {
	return o.deleteJob(ctx, namespace, cleanupJobName(library))
}
