package main

// recorderpod.go builds the recorder's pod, one for each Catalog. It is the only
// writer of the namespace's watch history: it writes to the progress Database
// what the bus says about each Play. Its program is the mode progress of
// programs/.
//
// The pod holds no Kubernetes credential. The operator is the only API
// client, and everything the store records about a Play crosses the bus
// on the topics progressbus.go names.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const recorderContainer = "recorder"

// The recorder needs 10 MiB while a film plays.
const recorderMemoryRequest = "16Mi"

// The mode of the program that records.
const progressMode = "progress"

const (
	// The directory of the Database in the pod, and its name.
	progressDatabaseVariable     = "LIBRARY_PROGRESS_DATABASE"
	progressDatabaseNameVariable = "LIBRARY_PROGRESS_DATABASE_NAME"
	// "true" while the claim of an earlier release's store is there. The
	// recorder then records nothing until the Database has a play, because the
	// watch history can be in that claim still.
	progressWaitsVariable = "LIBRARY_PROGRESS_WAITS_FOR_IMPORT"
)

// progressStoreReport says on the bus that the recorder has the Database open,
// and whether it waits for the watch history. The operator makes the Catalog's
// Ready condition of it.
type progressStoreReport struct {
	Database       string `json:"database"`
	WaitsForImport bool   `json:"waitsForImport"`
}

func recorderPodName(catalog string) string { return catalog + "-recorder" }

// buildRecorderPod is a function of its arguments, as buildReporterPod is. waits
// tells the recorder to record nothing before the Database has a play.
func buildRecorderPod(catalog *NamespaceCatalog, database storeDatabase, waits bool, image, busAddress, topicBase, mediaBase string) *Pod {
	container := Container{
		Name:    recorderContainer,
		Image:   image,
		Command: []string{programsBinary, progressMode},
		Env: []EnvVar{
			{Name: libraryNamespaceVariable, Value: catalog.Metadata.Namespace},
			{Name: catalogNameVariable, Value: catalog.Metadata.Name},
			{Name: busAddressVariable, Value: busAddress},
			{Name: topicBaseVariable, Value: topicBase},
			{Name: mediaTopicBaseVariable, Value: mediaBase},
			{Name: progressDatabaseVariable, Value: progressDatabaseMountPath},
			{Name: progressDatabaseNameVariable, Value: database.name},
		},
		VolumeMounts: []VolumeMount{{Name: progressDatabaseVolumeName, MountPath: progressDatabaseMountPath}},
		Resources: ResourceRequirements{
			Requests: map[string]string{"cpu": scannerCPURequest, "memory": recorderMemoryRequest},
			Limits:   map[string]string{"memory": scannerMemoryLimit},
		},
		SecurityContext: unprivileged(),
	}
	if waits {
		container.Env = append(container.Env, EnvVar{Name: progressWaitsVariable, Value: "true"})
	}
	return buildStorePod(catalog, recorderPodName(catalog.Metadata.Name), progressLabelValue, database,
		progressDatabaseVolumeName, container)
}

// standRecorder returns the pod after this pass, as standReporter does.
func (o *operator) standRecorder(ctx context.Context, catalog *NamespaceCatalog, databases catalogDatabases, now time.Time) (*Pod, error) {
	namespace, name := catalog.Metadata.Namespace, recorderPodName(catalog.Metadata.Name)
	if !databases.stand() {
		return o.keptPod(ctx, namespace, name)
	}
	waits, err := o.oldProgressClaim(ctx, catalog)
	if err != nil {
		return nil, err
	}
	return o.standPod(ctx, buildRecorderPod(catalog, databases.progress, waits, o.programsImage,
		o.broker.address, o.topicBase, o.mediaTopicBase), now)
}

// oldProgressClaim says whether the claim is there on which release
// 2026.12.25-002 and older ones kept the watch history. The operator reads
// nothing from it and never deletes it.
func (o *operator) oldProgressClaim(ctx context.Context, catalog *NamespaceCatalog) (bool, error) {
	_, err := o.readClaim(ctx, catalog.Metadata.Namespace, oldProgressClaimName(catalog.Metadata.Name))
	if errors.Is(err, apiclient.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func oldProgressClaimName(catalog string) string { return catalog + "-progress" }

// progressStoreDesk holds the newest report of each recorder, by its
// namespace. The bus handler writes it on a goroutine of its own.
type progressStoreDesk struct {
	wake    chan<- struct{}
	mutex   sync.Mutex
	reports map[string]progressStoreReport
}

func newProgressStoreDesk(wake chan<- struct{}) *progressStoreDesk {
	return &progressStoreDesk{wake: wake, reports: map[string]progressStoreReport{}}
}

// foldProgressStore says whether the topic is one of these reports.
func (o *operator) foldProgressStore(topic string, payload []byte) bool {
	namespace, ok := parseProgressStoreTopic(o.topicBase, topic)
	if !ok {
		return false
	}
	foldMark("the report of the progress store in "+namespace, payload, func(report *progressStoreReport) {
		if report == nil {
			return
		}
		desk := o.progressStores
		desk.mutex.Lock()
		changed := desk.reports[namespace] != *report
		desk.reports[namespace] = *report
		desk.mutex.Unlock()
		if changed {
			poke(desk.wake)
		}
	})
	return true
}

// reportOn answers false when the recorder has said nothing of this Database.
func (d *progressStoreDesk) reportOn(namespace, database string) (waitsForImport, reported bool) {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	report, held := d.reports[namespace]
	return report.WaitsForImport, held && report.Database == database
}

// recorderBlocker is why the recorder records nothing now, from its own report.
func (o *operator) recorderBlocker(catalog *NamespaceCatalog, database string, oldClaim bool) blocker {
	waits, reported := o.progressStores.reportOn(catalog.Metadata.Namespace, database)
	switch {
	case waits && oldClaim:
		return blocker{reason: catalogReasonProgressNotImported, message: fmt.Sprintf(
			"Nothing is recorded: the Database %s has no watch history, and the PersistentVolumeClaim %s of an earlier release is still there. "+
				"Import the history with release 2026.12.25-002 of library-operator first, or delete the claim to start with no history",
			database, oldProgressClaimName(catalog.Metadata.Name))}
	case !reported:
		return blocker{reason: catalogReasonCatchingUp, message: "The recorder has not opened the Database " + database +
			" yet, and nothing is recorded until it has"}
	}
	return blocker{}
}

// The media operator's topic base, as the environment states it, or
// media-operator's own default when it states none.
func mediaTopicBaseOf(stated string) string {
	if stated == "" {
		return defaultMediaTopicBase
	}
	return stated
}
