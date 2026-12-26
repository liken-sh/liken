package main

// progressdatabasepod.go is the operator's part of a progress store in a
// Database (plan 122). An annotation on the Catalog names the Database. The
// recorder then uses it, and the screens follow once the recorder says that it
// has the rows. The pods of the store in Corrosion stay, without a recorder, so
// their volumes keep what they had, and a person goes back when they remove the
// annotation.

import (
	"fmt"
	"path"
	"slices"
	"sync"
	"time"
)

// progressDatabaseAnnotation on a Catalog has the name of a Database in its
// namespace. The Database has the tables of
// corrosion/progress-schema/progress.sql.
const progressDatabaseAnnotation = "library.liken.sh/progress-database"

// progressDatabase is empty for a store in Corrosion, and for no Catalog.
func (c *NamespaceCatalog) progressDatabase() string {
	if c == nil {
		return ""
	}
	return c.Metadata.Annotations[progressDatabaseAnnotation]
}

// The volume of the Database in a pod. The socket in it needs a short path.
const (
	progressDatabaseVolumeName = "progress-database"
	progressDatabaseMountPath  = "/var/lib/library-progress"
)

func progressVolume(database string) Volume {
	volume := trialVolume(database)
	volume.Name = progressDatabaseVolumeName
	return volume
}

// recordInDatabase puts the recorder of a pod on the Database. The agent of
// Corrosion stays beside it, because the import and a comparison read it.
func recordInDatabase(pod *Pod, database string) {
	for index := range pod.Spec.Containers {
		recorder := &pod.Spec.Containers[index]
		if database == "" || recorder.Name != recorderContainer {
			continue
		}
		pod.Spec.Volumes = append(pod.Spec.Volumes, progressVolume(database))
		recorder.Env = append(recorder.Env,
			EnvVar{Name: progressDatabaseVariable, Value: progressDatabaseMountPath},
			EnvVar{Name: progressDatabaseNameVariable, Value: database})
		recorder.VolumeMounts = append(recorder.VolumeMounts,
			VolumeMount{Name: progressDatabaseVolumeName, MountPath: progressDatabaseMountPath})
		holdDatabase(recorder, ContainerResources{})
	}
}

// progressStoreDesk holds the newest report of each recorder on a Database, by
// its namespace. The bus handler writes it on a goroutine of its own.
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
func (d *progressStoreDesk) reportOn(namespace, database string) (imported, reported bool) {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	report, held := d.reports[namespace]
	return report.Imported, held && report.Database == database
}

const (
	catalogConditionProgressDatabase = "ProgressInDatabase"
	catalogReasonProgressImported    = "Imported"
	catalogReasonProgressNotImported = "ImportNeeded"
	catalogReasonProgressNoReport    = "RecorderNotReady"
)

// withProgressStore sets the condition on a Catalog with a Database, and takes
// it away from one without.
func (o *operator) withProgressStore(catalog *NamespaceCatalog, conditions []Condition, now time.Time) []Condition {
	database := catalog.progressDatabase()
	if database == "" {
		return slices.DeleteFunc(conditions, func(each Condition) bool { return each.Type == catalogConditionProgressDatabase })
	}
	condition := Condition{Type: catalogConditionProgressDatabase, ObservedGeneration: catalog.Metadata.Generation}
	switch imported, reported := o.progressStores.reportOn(catalog.Metadata.Namespace, database); {
	case !reported:
		condition.Status, condition.Reason = ConditionUnknown, catalogReasonProgressNoReport
		condition.Message = fmt.Sprintf("The recorder has not opened the Database %s yet, and nothing is recorded until it has", database)
	case !imported:
		condition.Status, condition.Reason = ConditionFalse, catalogReasonProgressNotImported
		condition.Message = fmt.Sprintf("Nothing is recorded until the watch history is in the Database %s. Import it with: "+
			"kubectl exec -n %s %s -c %s -- %s %s", database, catalog.Metadata.Namespace,
			progressStoreOf(catalog).replicaName(0), recorderContainer, podBinary, progressImportMode)
	default:
		condition.Status, condition.Reason = ConditionTrue, catalogReasonProgressImported
		condition.Message = fmt.Sprintf("The recorder and the screens use the Database %s", database)
	}
	return SetCondition(conditions, condition, now)
}

// progressForScreen is the Database from which a screen reads the progress, and
// empty for the store in Corrosion. Without a word from the recorder, as after a
// start of the operator, a screen keeps what it has.
func (o *operator) progressForScreen(catalog *NamespaceCatalog, live *Pod) string {
	database := catalog.progressDatabase()
	if database == "" {
		return ""
	}
	imported, reported := o.progressStores.reportOn(catalog.Metadata.Namespace, database)
	if imported && reported || !reported && progressDatabaseOf(live) == database {
		return database
	}
	return ""
}

func progressDatabaseOf(pod *Pod) string {
	if pod == nil {
		return ""
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == progressDatabaseVolumeName && volume.CSI != nil {
			return volume.CSI.VolumeAttributes["database"]
		}
	}
	return ""
}

// readProgressFrom puts a screen on the Database. The screen keeps its claims,
// and the agent of the progress store finds its file there after a way back.
func readProgressFrom(pod *Pod, database string) {
	if database == "" {
		return
	}
	pod.Spec.InitContainers = slices.DeleteFunc(pod.Spec.InitContainers, func(container Container) bool {
		return container.Name == progressContainer
	})
	delete(pod.Metadata.Labels, progressMemberLabelKey)
	pod.Spec.Volumes = append(pod.Spec.Volumes, progressVolume(database))
	for index := range pod.Spec.Containers {
		browser := &pod.Spec.Containers[index]
		if browser.Name != browserContainer {
			continue
		}
		for at := 0; at+1 < len(browser.Args); at++ {
			switch browser.Args[at] {
			case "--progress":
				browser.Args[at+1] = path.Join(progressDatabaseMountPath, storeFileName)
			case "--progress-updates":
				browser.Args[at], browser.Args[at+1] = "--progress-socket", path.Join(progressDatabaseMountPath, storeAgentName)
			}
		}
		browser.VolumeMounts = append(browser.VolumeMounts,
			VolumeMount{Name: progressDatabaseVolumeName, MountPath: progressDatabaseMountPath, ReadOnly: true})
	}
}
