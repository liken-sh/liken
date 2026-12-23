package main

// what these tests read: the pod template a scan Job runs. It is the
// whole of what a Library becomes at run time, so what it carries is
// worth reading field by field: the mount that makes the volume
// read-only, the environment the scanner learns its Library from, and
// the address the catalog agent gossips on. The pod requests the client
// makes are tested here too.

import (
	"net/http"
	"strings"
	"testing"
)

// The images the tests stamp, named once so a change to one reads in
// one place.
const (
	testScannerImage     = "ghcr.io/liken-sh/library-operator:test"
	testCorrosionImage   = "ghcr.io/liken-sh/library-operator-corrosion:test"
	testBrowserImage     = "ghcr.io/liken-sh/library-operator-media-browser:test"
	testFFmpegImage      = "ghcr.io/liken-sh/library-operator-ffmpeg:test"
	testAppearancesImage = "ghcr.io/liken-sh/library-operator-appearances:test"
	testTitlesImage      = "ghcr.io/liken-sh/library-operator-titles:test"
	testBusAddress       = "mqtt://bus.liken-system.svc:1883"
)

// StudioMovies is the Library every test in this package starts from: a
// movies library over a claim in the house namespace.
func studioMovies() *Library {
	return &Library{
		Metadata: ObjectMeta{
			Name:            "movies",
			Namespace:       "house",
			UID:             "library-uid",
			Generation:      3,
			ResourceVersion: "9",
		},
		Spec: LibrarySpec{
			Storage: LibraryStorage{Claim: "movies", Root: "/movies"},
			Kind:    libraryKindMovies,
			Movies:  &LibrarySettings{},
		},
	}
}

// TestScanPod is the pod a walk Job would run, as a Pod, so the tests
// below read one object the way the kubelet would.
func testScanPod(library *Library) *Pod {
	return scanPodOf(library, "")
}

func scanPodOf(library *Library, path string) *Pod {
	template := testEnrichJob(library, path).Spec.Template
	return &Pod{Metadata: template.Metadata, Spec: template.Spec}
}

// the marks are what tie the pod to its Library: the name label one
// list of this operator's Jobs selects on, the library and worker it
// belongs to, and the member label that makes its agent a peer of the
// namespace's catalog cluster.
func TestScanPodCarriesItsLibrarysMarks(t *testing.T) {
	labels := testScanPod(studioMovies()).Metadata.Labels

	want := map[string]string{
		scannerLabelKey: workerLabelValue,
		libraryLabelKey: "movies",
		workerLabelKey:  jobModeWalk,
		memberLabelKey:  memberLabelValue,
	}
	for key, value := range want {
		if labels[key] != value {
			t.Errorf("labels[%s] = %q, want %q", key, labels[key], value)
		}
	}
	if len(labels) != len(want) {
		t.Errorf("labels = %v, want exactly %d", labels, len(want))
	}
}

// a Job's pod runs to completion, so it never restarts in place, and
// the grace period is long enough for the catalog agent to finish its
// exit.
func TestScanPodRunsToCompletionAndStopsSlowly(t *testing.T) {
	pod := testScanPod(studioMovies())

	if pod.Spec.RestartPolicy != "Never" {
		t.Errorf("restartPolicy = %q, want Never", pod.Spec.RestartPolicy)
	}
	if pod.Spec.TerminationGracePeriodSeconds == nil {
		t.Fatal("terminationGracePeriodSeconds is unset")
	}
	if *pod.Spec.TerminationGracePeriodSeconds != scannerGracePeriod {
		t.Errorf("terminationGracePeriodSeconds = %d, want %d",
			*pod.Spec.TerminationGracePeriodSeconds, scannerGracePeriod)
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("automountServiceAccountToken is not false; the scanner holds no credential")
	}
}

// The scanner runs this same image in its scan role, mounts the claim
// read-only beside the phases volume, and learns its Library from the
// environment alone. The volume itself is read-write, because the phases
// beside the scan write into it.
func TestScannerContainerReadsTheVolumeReadOnly(t *testing.T) {
	pod := testScanPod(studioMovies())

	scanner := pod.Spec.Containers[0]
	if scanner.Name != scannerContainer {
		t.Fatalf("first container = %q, want %s", scanner.Name, scannerContainer)
	}
	if scanner.Image != testScannerImage {
		t.Errorf("image = %q, want %q", scanner.Image, testScannerImage)
	}
	if strings.Join(scanner.Command, " ") != "/library-operator-pod scan" {
		t.Errorf("command = %v, want the scan role", scanner.Command)
	}
	if len(scanner.VolumeMounts) != 2 || scanner.VolumeMounts[1].Name != phasesVolumeName {
		t.Fatalf("volumeMounts = %v, want the library and the phases volume", scanner.VolumeMounts)
	}
	mount := scanner.VolumeMounts[0]
	if mount.MountPath != libraryMountPath || !mount.ReadOnly {
		t.Errorf("mount = %+v, want %s read-only", mount, libraryMountPath)
	}

	source := podVolume(t, pod, mount.Name)
	if source.PersistentVolumeClaim == nil {
		t.Fatalf("volume %s = %+v, want the Library's claim", mount.Name, source)
	}
	if source.PersistentVolumeClaim.ClaimName != "movies" {
		t.Errorf("claim = %+v, want movies", source.PersistentVolumeClaim)
	}
}

// The scanner answers on no port: the webhook is on the operator now,
// and the catalog agent's write API is loopback only. The catalog agent
// still declares its own metrics port, proved in
// TestCatalogContainerDeclaresItsMetricsPort.
func TestScanPodDeclaresNoPortOnTheScanner(t *testing.T) {
	scanner := podContainer(t, testScanPod(studioMovies()), scannerContainer)

	if len(scanner.Ports) != 0 {
		t.Errorf("%s declares %+v, want no port", scanner.Name, scanner.Ports)
	}
}

// The Job's own name reaches the scanner through the downward API,
// because the scanner writes that name into the runs row a catalog pod
// confirms.
func TestScannerContainerReadsItsJobName(t *testing.T) {
	scanner := testScanPod(studioMovies()).Spec.Containers[0]

	for _, variable := range scanner.Env {
		if variable.Name != jobNameVariable {
			continue
		}
		if variable.ValueFrom == nil || variable.ValueFrom.FieldRef == nil {
			t.Fatalf("%s = %+v, want a field reference", jobNameVariable, variable)
		}
		want := "metadata.labels['batch.kubernetes.io/job-name']"
		if variable.ValueFrom.FieldRef.FieldPath != want {
			t.Errorf("fieldPath = %q, want %q", variable.ValueFrom.FieldRef.FieldPath, want)
		}
		return
	}
	t.Fatalf("env = %+v, want %s", scanner.Env, jobNameVariable)
}

// a folder scan carries the one path to rescan, and a full walk carries
// an empty one.
func TestScannerContainerCarriesTheScanPath(t *testing.T) {
	cases := []struct{ name, path string }{
		{name: "a full walk", path: ""},
		{name: "one folder", path: "/library/movies/Landfall (2016)"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			pod := scanPodOf(studioMovies(), one.path)

			got := containerEnvironment(pod.Spec.Containers[0])
			if got[scanPathVariable] != one.path {
				t.Errorf("%s = %q, want %q", scanPathVariable, got[scanPathVariable], one.path)
			}
		})
	}
}

func TestScannerContainerCarriesTheLibrarysEnvironment(t *testing.T) {
	pod := testScanPod(studioMovies())

	want := map[string]string{
		libraryNamespaceVariable: "house",
		libraryNameVariable:      "movies",
		libraryKindVariable:      libraryKindMovies,
		libraryRootVariable:      "/movies",
		catalogAPIVariable:       defaultCatalogAPI,
		libraryIgnoreVariable:    "null",
		libraryArtVariable:       "",
		scanPathVariable:         "",
		scanPathsVariable:        "",
		jobNameVariable:          "",
		libraryPhasesVariable:    phasesMountPath,
		// The walk opens the dialogue gap of a video for a language that is new.
		libraryDialogueLanguagesVariable: defaultLanguage,
		// Every walk's scan waits for the write its copy must hold before it
		// names the outputs of gone videos, and a first walk has none.
		syncActorVariable:   "",
		syncVersionVariable: "0",
		syncTimeoutVariable: defaultSyncTimeout.String(),
		// No Catalog in the plan read every copy caught up.
		copiesCaughtUpVariable: "false",
		// The Go runtime collects garbage before the heap reaches this
		// soft limit, which sits under the container's limit, so the
		// kernel does not kill a walk for garbage the collector frees.
		goMemoryLimitVariable: "96MiB",
	}
	got := containerEnvironment(pod.Spec.Containers[0])
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
	if len(got) != len(want) {
		t.Errorf("environment = %v, want exactly %d variables", got, len(want))
	}
}

// A settings block that names an image runs that image, which is how a
// person supplies a scanner of their own.
func TestScannerContainerPrefersTheSettingsImage(t *testing.T) {
	library := studioMovies()
	library.Spec.Movies.Image = "registry.example/my-scanner:1"

	pod := testScanPod(library)

	if pod.Spec.Containers[0].Image != "registry.example/my-scanner:1" {
		t.Errorf("image = %q, want the settings block's own", pod.Spec.Containers[0].Image)
	}
}

// The ignore list travels as one JSON value, so the scanner reads the
// folders to skip whole, whatever characters a folder name holds.
func TestScannerContainerCarriesTheIgnoreList(t *testing.T) {
	library := studioMovies()
	library.Spec.Ignore = []string{"#recycle", ".incoming"}

	pod := testScanPod(library)

	got := containerEnvironment(pod.Spec.Containers[0])
	if got[libraryIgnoreVariable] != `["#recycle",".incoming"]` {
		t.Errorf("%s = %q, want the JSON-encoded list", libraryIgnoreVariable, got[libraryIgnoreVariable])
	}
}

// The catalog agent announces the pod's own address to its peers, and
// nothing knows that address until the kubelet assigns it, so the
// downward API reads it into POD_IP and the gossip address is built
// from that variable.
func TestCatalogContainerGossipsOnThePodsAddress(t *testing.T) {
	pod := testScanPod(studioMovies())

	catalog := catalogSidecarOf(t, pod)
	if catalog.Image != testCorrosionImage {
		t.Errorf("image = %q, want %q", catalog.Image, testCorrosionImage)
	}
	if len(catalog.Env) != 2 {
		t.Fatalf("env = %v, want the address and the gossip variable", catalog.Env)
	}
	if catalog.Env[0].Name != podIPVariable {
		t.Errorf("env[0] = %+v, want %s first", catalog.Env[0], podIPVariable)
	}
	if catalog.Env[0].ValueFrom == nil || catalog.Env[0].ValueFrom.FieldRef == nil {
		t.Fatalf("env[0] = %+v, want a field reference", catalog.Env[0])
	}
	if catalog.Env[0].ValueFrom.FieldRef.FieldPath != "status.podIP" {
		t.Errorf("fieldPath = %q, want status.podIP", catalog.Env[0].ValueFrom.FieldRef.FieldPath)
	}
	if catalog.Env[1].Name != gossipAddressVariable {
		t.Errorf("env[1] = %+v, want %s second", catalog.Env[1], gossipAddressVariable)
	}
	if catalog.Env[1].Value != "$(POD_IP):8787" {
		t.Errorf("gossip address = %q, want $(POD_IP):8787", catalog.Env[1].Value)
	}
}

// The catalog agent declares the port Corrosion's own configuration
// opens for its Prometheus metrics, so the catalog PodMonitor has a
// named port to scrape, the same way every liken process names its own.
func TestCatalogContainerDeclaresItsMetricsPort(t *testing.T) {
	pod := testScanPod(studioMovies())

	catalog := catalogSidecarOf(t, pod)
	if len(catalog.Ports) != 1 {
		t.Fatalf("ports = %v, want one", catalog.Ports)
	}
	port := catalog.Ports[0]
	if port.Name != catalogMetricsPortName || port.ContainerPort != catalogMetricsPort {
		t.Errorf("port = %+v, want %s on %d", port, catalogMetricsPortName, catalogMetricsPort)
	}
}

// the catalog agent writes its database on a durable claim, so a run
// starts from the catalog its claim holds rather than re-syncing the
// whole namespace over gossip. The claim is mounted writable, and it is
// the Library's own catalog claim.
func TestCatalogContainerWritesToItsDurableClaim(t *testing.T) {
	pod := testScanPod(studioMovies())

	catalog := catalogSidecarOf(t, pod)
	if len(catalog.VolumeMounts) != 1 {
		t.Fatalf("volumeMounts = %v, want one", catalog.VolumeMounts)
	}
	mount := catalog.VolumeMounts[0]
	if mount.MountPath != catalogStatePath || mount.ReadOnly {
		t.Errorf("mount = %+v, want %s writable", mount, catalogStatePath)
	}
	source := podVolume(t, pod, mount.Name).PersistentVolumeClaim
	if source == nil {
		t.Fatalf("volume %s is not a claim", mount.Name)
	}
	if source.ClaimName != "movies-catalog" {
		t.Errorf("claimName = %q, want the Library's catalog claim", source.ClaimName)
	}
	if source.ReadOnly {
		t.Error("the catalog claim is mounted read-only, but the agent writes it")
	}
}

// the catalog agent is a native sidecar: an initContainer with
// restartPolicy Always, so the kubelet starts it and passes its
// startupProbe before it starts the scanner. The scanner is the only
// ordinary container, so its first walk cannot race a catalog API that
// is not listening.
func TestCatalogContainerIsANativeSidecar(t *testing.T) {
	pod := testScanPod(studioMovies())

	if len(pod.Spec.InitContainers) != 1 {
		t.Fatalf("initContainers = %v, want the catalog agent alone", pod.Spec.InitContainers)
	}
	catalog := pod.Spec.InitContainers[0]
	if catalog.Name != catalogContainer {
		t.Errorf("initContainer = %q, want %s", catalog.Name, catalogContainer)
	}
	if catalog.RestartPolicy != "Always" {
		t.Errorf("restartPolicy = %q, want Always", catalog.RestartPolicy)
	}
	if len(pod.Spec.Containers) == 0 || pod.Spec.Containers[0].Name != scannerContainer {
		t.Errorf("containers = %v, want the scanner first", pod.Spec.Containers)
	}
}

// the startupProbe and the livenessProbe run a query inside the
// container, because the catalog agent's API binds loopback alone and
// nothing the kubelet dials over the pod network reaches it. The
// startupProbe gates the worker's start, and the livenessProbe covers
// the agent's running life.
func TestCatalogContainerProbesWithAnExecQuery(t *testing.T) {
	catalog := catalogSidecarOf(t, testScanPod(studioMovies()))

	cases := []struct {
		name             string
		probe            *Probe
		period           int
		failureThreshold int
	}{
		{"startup", catalog.StartupProbe, 3, 30},
		{"liveness", catalog.LivenessProbe, 30, 3},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			if one.probe == nil {
				t.Fatal("the probe is unset")
			}
			if one.probe.Exec == nil {
				t.Fatalf("probe = %+v, want an exec query", one.probe)
			}
			if strings.Join(one.probe.Exec.Command, " ") != "/corrosion query SELECT 1" {
				t.Errorf("command = %v, want the catalog query", one.probe.Exec.Command)
			}
			if one.probe.PeriodSeconds != one.period {
				t.Errorf("periodSeconds = %d, want %d", one.probe.PeriodSeconds, one.period)
			}
			if one.probe.FailureThreshold != one.failureThreshold {
				t.Errorf("failureThreshold = %d, want %d", one.probe.FailureThreshold, one.failureThreshold)
			}
		})
	}
}

// Neither container needs a capability, and neither may gain one.
func TestBothContainersDropEveryCapability(t *testing.T) {
	pod := testScanPod(studioMovies())
	both := append(append([]Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
	for _, container := range both {
		t.Run(container.Name, func(t *testing.T) {
			security := container.SecurityContext
			if security == nil || security.Capabilities == nil {
				t.Fatalf("securityContext = %+v, want the capabilities dropped", security)
			}
			if strings.Join(security.Capabilities.Drop, ",") != "ALL" {
				t.Errorf("drop = %v, want ALL", security.Capabilities.Drop)
			}
			if security.AllowPrivilegeEscalation == nil || *security.AllowPrivilegeEscalation {
				t.Errorf("allowPrivilegeEscalation = %+v, want false", security.AllowPrivilegeEscalation)
			}
		})
	}
}

// the scanner walks a volume and the catalog agent holds a database,
// so the two ask for different room. The requests are what the
// scheduler places the pod by, and the limits are what the kubelet
// holds each container to.
func TestContainersAskForTheirOwnRoom(t *testing.T) {
	cases := []struct {
		container   string
		cpuRequest  string
		memoryLimit string
	}{
		{container: scannerContainer, cpuRequest: "10m", memoryLimit: "128Mi"},
		{container: catalogContainer, cpuRequest: "10m", memoryLimit: "1Gi"},
	}
	pod := testScanPod(studioMovies())
	for _, one := range cases {
		t.Run(one.container, func(t *testing.T) {
			resources := podContainer(t, pod, one.container).Resources
			if resources.Requests["cpu"] != one.cpuRequest {
				t.Errorf("cpu request = %q, want %q", resources.Requests["cpu"], one.cpuRequest)
			}
			if resources.Limits["memory"] != one.memoryLimit {
				t.Errorf("memory limit = %q, want %q", resources.Limits["memory"], one.memoryLimit)
			}
			if resources.Requests["memory"] == "" {
				t.Error("memory request is unset")
			}
			if _, capped := resources.Limits["cpu"]; capped {
				t.Errorf("limits = %v, want no cpu limit", resources.Limits)
			}
		})
	}
}

// A screen's catalog agent syncs and applies on the slower idle settings,
// because it only reads. A durable copy and a Job's agent keep the
// image's settings, because a Job's hand-off waits on a durable copy
// that syncs every 15 seconds. An empty value is a variable the pod does
// not set.
func TestEachRolesCatalogAgentSyncsOnItsOwnSchedule(t *testing.T) {
	cases := []struct {
		name         string
		pod          *Pod
		syncCeiling  string
		applyTimeout string
	}{
		{name: "a screen", pod: testScreenPod(denScreen(), houseLibraries()),
			syncCeiling: "60", applyTimeout: "1000"},
		{name: "a durable copy", pod: testCatalogPod(housekeepingCatalog(), 0)},
		{name: "a Library's Job", pod: testScanPod(studioMovies())},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			environment := containerEnvironment(podContainer(t, one.pod, catalogContainer))

			if got := environment["PERF__MAX_SYNC_BACKOFF"]; got != one.syncCeiling {
				t.Errorf("PERF__MAX_SYNC_BACKOFF = %q, want %q", got, one.syncCeiling)
			}
			if got := environment["PERF__APPLY_QUEUE_TIMEOUT"]; got != one.applyTimeout {
				t.Errorf("PERF__APPLY_QUEUE_TIMEOUT = %q, want %q", got, one.applyTimeout)
			}
		})
	}
}

// PodContainer reads one container the pod carries by name, across the
// scanner in containers and the catalog agent in initContainers, so a
// test names a container and never an index into either list.
func podContainer(t *testing.T, pod *Pod, name string) Container {
	t.Helper()
	both := append(append([]Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
	for _, container := range both {
		if container.Name == name {
			return container
		}
	}
	t.Fatalf("the pod carries no container named %s", name)
	return Container{}
}

// CatalogSidecarOf reads the catalog agent, which the pod carries as a
// native sidecar in initContainers.
func catalogSidecarOf(t *testing.T, pod *Pod) Container {
	t.Helper()
	return podContainer(t, pod, catalogContainer)
}

// PodVolume reads the pod volume one mount names, so a test proves the
// mount and the source it points at together.
func podVolume(t *testing.T, pod *Pod, name string) Volume {
	t.Helper()
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == name {
			return volume
		}
	}
	t.Fatalf("the pod carries no volume named %s", name)
	return Volume{}
}

// ContainerEnvironment reads a container's literal environment, the
// variables with a value the operator wrote itself.
func containerEnvironment(container Container) map[string]string {
	environment := map[string]string{}
	for _, variable := range container.Env {
		environment[variable.Name] = variable.Value
	}
	return environment
}

func TestGetPodReadsOnePodByName(t *testing.T) {
	client, recorded := recordingAPI(t, Pod{
		Metadata: ObjectMeta{Name: "movies-scanner", Namespace: "house"},
		Status: PodStatus{
			Phase:             podRunning,
			ContainerStatuses: []ContainerStatus{{Name: "scanner", Ready: true}},
		},
	})

	pod, err := GetPod(t.Context(), client, "house", "movies-scanner")
	if err != nil {
		t.Fatal(err)
	}

	expectRequest(t, recorded, http.MethodGet, "/api/v1/namespaces/house/pods/movies-scanner")
	if pod.Status.Phase != podRunning || !pod.Status.ContainerStatuses[0].Ready {
		t.Errorf("status = %+v, want the running pod with its ready container", pod.Status)
	}
}

func TestCreatePodPostsIntoTheLibrarysNamespace(t *testing.T) {
	client, recorded := recordingAPI(t, Pod{Metadata: ObjectMeta{Name: "movies-scanner", Namespace: "house"}})

	created, err := CreatePod(t.Context(), client, &Pod{
		APIVersion: podAPIVersion,
		Kind:       "Pod",
		Metadata: ObjectMeta{
			Name:      "movies-scanner",
			Namespace: "house",
			Labels:    map[string]string{scannerLabelKey: catalogLabelValue},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	expectRequest(t, recorded, http.MethodPost, "/api/v1/namespaces/house/pods")
	if !strings.Contains(recorded.body, `"name":"movies-scanner"`) {
		t.Errorf("body = %s, want the pod the operator built", recorded.body)
	}
	if created.Metadata.Name != "movies-scanner" {
		t.Errorf("name = %q, want the pod the server wrote back", created.Metadata.Name)
	}
}

// A pod the operator already removed, or one Kubernetes removed first,
// leaves nothing to do, so an absent pod is success. Any other failure
// is reported.
func TestDeletePodTreatsAnAbsentPodAsDone(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{name: "the pod was there", status: http.StatusOK},
		{name: "the pod was already gone", status: http.StatusNotFound},
		{name: "the server refused", status: http.StatusForbidden, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var path string
			client := testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				w.WriteHeader(testCase.status)
			}))

			err := DeletePod(t.Context(), client, "house", "movies-scanner")

			if (err != nil) != testCase.wantErr {
				t.Fatalf("err = %v, want an error: %v", err, testCase.wantErr)
			}
			if path != "/api/v1/namespaces/house/pods/movies-scanner" {
				t.Errorf("path = %q, want the pod's own path", path)
			}
		})
	}
}

// studioFranchises is a Library of franchises: a claim that holds the
// checkout, and a claim of its own for the art the scan derives from it.
func studioFranchises() *Library {
	return &Library{
		Metadata: ObjectMeta{Name: "franchises", Namespace: "house", UID: "franchises-uid"},
		Spec: LibrarySpec{
			Storage: LibraryStorage{Claim: "franchises", Root: "/orders"},
			Kind:    libraryKindFranchises,
			Franchises: &LibraryFranchises{
				Art: LibraryArt{Claim: "franchise-art"},
			},
		},
	}
}

// A franchises scan mounts its storage claim read-only, because the
// checkout is the truth it walks, and its art claim writable beside it,
// because the scan downloads the art each franchise.yaml links to.
func TestTheFranchisesScanPodMountsTheCheckoutAndTheArtClaim(t *testing.T) {
	pod := testScanPod(studioFranchises())

	volumes := map[string]Volume{}
	for _, volume := range pod.Spec.Volumes {
		volumes[volume.Name] = volume
	}
	claim := volumes[libraryVolumeName].PersistentVolumeClaim
	if claim == nil || claim.ClaimName != "franchises" {
		t.Errorf("the library volume is %+v, want the checkout claim", volumes[libraryVolumeName])
	}
	art := volumes[artVolumeName].PersistentVolumeClaim
	if art == nil || art.ClaimName != "franchise-art" || art.ReadOnly {
		t.Errorf("the art volume is %+v, want the art claim, writable", volumes[artVolumeName])
	}
	mounts := pod.Spec.Containers[0].VolumeMounts
	if len(mounts) != 3 {
		t.Fatalf("volumeMounts = %+v, want the checkout, the art claim, and the phases", mounts)
	}
	if mounts[0].MountPath != libraryMountPath || !mounts[0].ReadOnly {
		t.Errorf("mount = %+v, want %s read-only", mounts[0], libraryMountPath)
	}
	if mounts[1].MountPath != artMountPath || mounts[1].Name != artVolumeName || mounts[1].ReadOnly {
		t.Errorf("mount = %+v, want the art claim at %s, writable", mounts[1], artMountPath)
	}
}

// A movies or series scan mounts its claim read-only and no art claim,
// because it reads a volume and downloads nothing into one.
func TestTheMoviesScanPodMountsItsClaimAlone(t *testing.T) {
	pod := testScanPod(studioMovies())

	for _, volume := range pod.Spec.Volumes {
		if volume.Name == artVolumeName {
			t.Errorf("volumes = %+v, want no art claim for a library that names none",
				pod.Spec.Volumes)
		}
	}
	mounts := pod.Spec.Containers[0].VolumeMounts
	if len(mounts) != 2 || !mounts[0].ReadOnly || mounts[1].Name != phasesVolumeName {
		t.Errorf("volumeMounts = %+v, want the claim read-only and the phases volume", mounts)
	}
}

// The scanner learns where the art claim is mounted from its environment
// alone, because the pod holds no API credential to read the Library with.
func TestTheFranchisesScannerReadsTheArtMountFromItsEnvironment(t *testing.T) {
	environment := map[string]string{}
	for _, variable := range testScanPod(studioFranchises()).Spec.Containers[0].Env {
		environment[variable.Name] = variable.Value
	}

	want := map[string]string{
		libraryKindVariable: libraryKindFranchises,
		libraryArtVariable:  artMountPath,
	}
	for name, value := range want {
		if environment[name] != value {
			t.Errorf("%s = %q, want %q", name, environment[name], value)
		}
	}
}

// A library that names no art claim carries no art mount in its environment.
func TestTheMoviesScannerCarriesNoArtMount(t *testing.T) {
	for _, variable := range testScanPod(studioMovies()).Spec.Containers[0].Env {
		if variable.Name == libraryArtVariable && variable.Value != "" {
			t.Errorf("%s = %q, want none for a library that names no art claim",
				variable.Name, variable.Value)
		}
	}
}
