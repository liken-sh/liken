package main

// The tests of what a pod that connects to the broker gets, and of the
// pods that wait while none can start.

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// The Broker that the test operator names.
var testBrokerName = brokerName{namespace: "liken-system", name: "bus"}

// useBroker sets what the operator read of its Broker, for the pass that
// a test runs next and for a step that a test calls by hand.
func useBroker(o *operator, state brokerState) {
	o.brokerTarget.set(state)
	o.broker = state
}

// The state of a managed Broker that signs with the client signer.
func managedBroker(address string) brokerState {
	signer := mqttClientSigner
	return brokerState{found: true, address: address, trust: &ClusterTrustBundleProjection{
		SignerName:    &signer,
		LabelSelector: &LabelSelector{MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"}},
		Path:          "ca.crt",
	}}
}

const testSecureAddress = "mqtts://bus.liken-system.svc:8883"

// A house with a Library, its Catalog, and a Player whose idle screen the
// operator serves, so one pass builds a catalog copy with the reporter, a
// progress copy, a screen, and a walk Job whose close container publishes
// the list of the appearances worker.
func houseOfClients(t *testing.T, cluster *fakeCluster, state brokerState) *operator {
	t.Helper()
	boundHouse(cluster).Spec.Appearances.Enabled = true
	seedPlayer(cluster, "den", testLibraryNamespace, screenController).Status.Idle.Bus = &PlayerIdleBus{
		Address: "mqtt://ignored.liken-system.svc", StatusTopic: "liken/media/players/house/den/status"}
	operator := testOperator(t, cluster)
	useBroker(operator, state)
	return operator
}

// The pod specs the cluster holds, of pods and of the Jobs' templates, by
// a name that says which.
func clientSpecs(cluster *fakeCluster) map[string]PodSpec {
	specs := map[string]PodSpec{}
	for name, pod := range cluster.pods {
		specs["pod "+name] = pod.Spec
	}
	for name, job := range cluster.jobs {
		specs["job "+name] = job.Spec.Template.Spec
	}
	return specs
}

// Each pod and Job that connects to an mqtts:// broker gets a certificate
// from the client signer, the broker's CA, and the ServiceAccount
// library-client, and each of its containers that connects mounts both
// at the paths the client reads.
func TestEveryClientOfAnMQTTSBrokerGetsItsCertificateTheCAAndItsAccount(t *testing.T) {
	cluster := newFakeCluster()
	state := managedBroker(testSecureAddress)
	houseOfClients(t, cluster, state).pass()

	connecting := 0
	for name, spec := range clientSpecs(cluster) {
		if !podConnectsToBus(&spec) {
			continue
		}
		connecting++
		if spec.ServiceAccountName != clientAccountName {
			t.Errorf("%s runs as %q, want %s", name, spec.ServiceAccountName, clientAccountName)
		}
		if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
			t.Errorf("%s mounts a token, want none", name)
		}
		volumes := map[string]Volume{}
		for _, volume := range spec.Volumes {
			volumes[volume.Name] = volume
		}
		certificate := volumes[brokerCertificateVolume].Projected
		if certificate == nil || !reflect.DeepEqual(*certificate.Sources[0].PodCertificate, PodCertificateProjection{
			SignerName: "mqtt.liken.sh/client", KeyType: "ECDSAP384",
			CredentialBundlePath: "credentialbundle.pem"}) {
			t.Errorf("%s has the certificate volume %+v, want the client signer's, in one credential bundle", name, certificate)
		}
		trust := volumes[brokerTrustVolume].Projected
		if trust == nil || !reflect.DeepEqual(trust.Sources[0].ClusterTrustBundle, state.trust) {
			t.Errorf("%s has the trust volume %+v, want the Broker's trust bundle", name, trust)
		}
		for _, container := range append(slices.Clone(spec.InitContainers), spec.Containers...) {
			mounts := map[string]string{}
			for _, mount := range container.VolumeMounts {
				mounts[mount.Name] = mount.MountPath
			}
			connects := connectsToBus(&container)
			if got := mounts[brokerCertificateVolume] == "/var/run/mqtt/certificate" &&
				mounts[brokerTrustVolume] == "/var/run/mqtt/trust"; got != connects {
				t.Errorf("%s: the container %s mounts %v, want the two volumes only where it connects (%v)",
					name, container.Name, mounts, connects)
			}
			if address := envValue(container.Env, busAddressVariable) + envValue(container.Env, mediaBusAddressVariable); connects && address != testSecureAddress {
				t.Errorf("%s: the container %s dials %q, want %s", name, container.Name, address, testSecureAddress)
			}
		}
	}
	// The catalog copy with the reporter, the progress copy, the screen,
	// and the walk Job.
	if connecting != 4 {
		t.Errorf("%d pods and Jobs connect to the broker, want 4: %v", connecting, slices.Sorted(maps.Keys(clientSpecs(cluster))))
	}
}

func envValue(variables []EnvVar, name string) string {
	for _, variable := range variables {
		if variable.Name == name {
			return variable.Value
		}
	}
	return ""
}

// A Broker that is external and names no CA has no trust bundle, and its
// clients check it against the CAs of their image, so a pod gets the
// certificate and no trust volume.
func TestAClientOfABrokerWithNoTrustBundleGetsNoTrustVolume(t *testing.T) {
	cluster := newFakeCluster()
	houseOfClients(t, cluster, brokerState{found: true, address: "mqtts://mqtt.example.net"}).pass()

	for name, spec := range clientSpecs(cluster) {
		if !podConnectsToBus(&spec) {
			continue
		}
		if slices.ContainsFunc(spec.Volumes, func(volume Volume) bool { return volume.Name == brokerTrustVolume }) {
			t.Errorf("%s has a trust volume, want none", name)
		}
		if !slices.ContainsFunc(spec.Volumes, func(volume Volume) bool { return volume.Name == brokerCertificateVolume }) {
			t.Errorf("%s has no certificate volume", name)
		}
	}
}

// A pod of an mqtt:// broker gets the URL alone: no certificate, no CA,
// and the namespace's default account.
func TestAClientOfAnMQTTBrokerGetsTheURLAlone(t *testing.T) {
	cluster := newFakeCluster()
	houseOfClients(t, cluster, brokerState{found: true, address: testBusAddress}).pass()

	for name, spec := range clientSpecs(cluster) {
		if spec.ServiceAccountName != "" || slices.ContainsFunc(spec.Volumes, func(volume Volume) bool {
			return volume.Name == brokerCertificateVolume || volume.Name == brokerTrustVolume
		}) {
			t.Errorf("%s has a client account or volume of mqtts://, want the URL alone", name)
		}
	}
	if len(cluster.busClients.accounts) != 0 {
		t.Errorf("the pass created the ServiceAccounts %v, want none for a plaintext broker", slices.Collect(maps.Keys(cluster.busClients.accounts)))
	}
}

// Before the first client pod of an mqtts:// broker in a namespace, the
// operator creates the ServiceAccount library-client there and binds it
// to the ClusterRole mqtt-client, so the signer issues its certificate.
func TestTheOperatorCreatesTheClientAccountAndItsBindingInTheNamespace(t *testing.T) {
	cluster := newFakeCluster()
	houseOfClients(t, cluster, managedBroker(testSecureAddress)).pass()

	account := cluster.busClients.accounts["house/library-client"]
	if account == nil {
		t.Fatal("the pass created no ServiceAccount library-client in house")
	}
	if account.AutomountServiceAccountToken == nil || *account.AutomountServiceAccountToken {
		t.Error("the ServiceAccount mounts a token, want none")
	}
	binding := cluster.busClients.bindings["house/library-client"]
	if binding == nil {
		t.Fatal("the pass created no RoleBinding library-client in house")
	}
	want := RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "mqtt-client"}
	if binding.RoleRef != want || len(binding.Subjects) != 1 ||
		binding.Subjects[0] != (RoleSubject{Kind: "ServiceAccount", Name: "library-client", Namespace: "house"}) {
		t.Errorf("the RoleBinding binds %+v to %+v, want library-client to mqtt-client", binding.Subjects, binding.RoleRef)
	}
}

// A person's ServiceAccount or RoleBinding of the same name is left
// alone. The namespace gets no new client pod, and the Library and the
// Catalog give the reason NameInUse.
func TestAClientAccountNameThatAPersonUsesHoldsTheNamespacesClients(t *testing.T) {
	cases := []struct {
		name string
		seed func(*fakeCluster)
		kind string
	}{
		{"a ServiceAccount", func(cluster *fakeCluster) {
			cluster.busClients.accounts["house/library-client"] = &ServiceAccount{
				Metadata: ObjectMeta{Name: "library-client", Namespace: "house"}}
		}, "ServiceAccount"},
		{"a RoleBinding", func(cluster *fakeCluster) {
			cluster.busClients.bindings["house/library-client"] = &RoleBinding{
				Metadata: ObjectMeta{Name: "library-client", Namespace: "house"},
				RoleRef:  RoleRef{Kind: "ClusterRole", Name: "admin"}}
		}, "RoleBinding"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			one.seed(cluster)
			houseOfClients(t, cluster, managedBroker(testSecureAddress)).pass()

			for name, spec := range clientSpecs(cluster) {
				if podConnectsToBus(&spec) {
					t.Errorf("the pass created %s, which connects to the broker", name)
				}
			}
			ready := conditionOf(t, cluster.heldLibrary("movies").Status, conditionReady)
			if ready.Reason != reasonNameInUse || !strings.Contains(ready.Message, one.kind+" library-client") {
				t.Errorf("Ready is %s: %q, want NameInUse naming the %s", ready.Reason, ready.Message, one.kind)
			}
			catalog := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
			if catalog.Reason != reasonNameInUse {
				t.Errorf("the Catalog's Ready is %s, want NameInUse", catalog.Reason)
			}
			if one.kind == "RoleBinding" && cluster.busClients.bindings["house/library-client"].RoleRef.Name != "admin" {
				t.Error("the pass changed the person's RoleBinding")
			}
		})
	}
}

func catalogConditionOf(t *testing.T, catalog *NamespaceCatalog, conditionType string) Condition {
	t.Helper()
	for _, condition := range catalog.Status.Conditions {
		if condition.Type == conditionType {
			return condition
		}
	}
	t.Fatalf("the Catalog carries no %s condition: %+v", conditionType, catalog.Status.Conditions)
	return Condition{}
}

// While the Broker does not exist or has no address, the operator creates
// no pod and no Job that connects to it, and the Library and the Catalog
// give the reason BrokerUnavailable, with one Event for the transition.
func TestNoClientStartsWhileTheBrokerHasNoAddress(t *testing.T) {
	cases := []struct {
		name  string
		state brokerState
		want  string
	}{
		{"no Broker", brokerState{}, "does not exist"},
		{"a Broker with no address", brokerState{found: true}, "has no status.address"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				houseOfClients(t, cluster, one.state).pass()

				for name, spec := range clientSpecs(cluster) {
					if podConnectsToBus(&spec) {
						t.Errorf("the pass created %s, which connects to the broker", name)
					}
				}
				ready := conditionOf(t, cluster.heldLibrary("movies").Status, conditionReady)
				if ready.Reason != reasonBrokerUnavailable || !strings.Contains(ready.Message, one.want) ||
					!strings.Contains(ready.Message, "liken-system/bus") {
					t.Errorf("Ready is %s: %q, want BrokerUnavailable saying the Broker liken-system/bus %s",
						ready.Reason, ready.Message, one.want)
				}
				catalog := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
				if catalog.Reason != reasonBrokerUnavailable {
					t.Errorf("the Catalog's Ready is %s: %q, want BrokerUnavailable", catalog.Reason, catalog.Message)
				}
				events := postedAbout(cluster, "Library", "movies")
				if !slices.ContainsFunc(events, func(event posted) bool { return event.Reason == reasonBrokerUnavailable }) {
					t.Errorf("the Library's Events are %+v, want one for BrokerUnavailable", events)
				}
			})
		})
	}
}

// A pod that already runs keeps running while the Broker has no address,
// though the pass would now build it another way.
func TestARunningClientKeepsRunningWhileTheBrokerHasNoAddress(t *testing.T) {
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, managedBroker(testSecureAddress))
	operator.pass()
	before := slices.Sorted(maps.Keys(clientSpecs(cluster)))

	useBroker(operator, brokerState{found: true})
	operator.pass()

	if after := slices.Sorted(maps.Keys(clientSpecs(cluster))); !slices.Equal(after, before) {
		t.Errorf("after the address went, the cluster holds %v, want %v", after, before)
	}
}

// A new address replaces each long-lived pod, so it connects to the new
// broker. A Job keeps the address it started with until it ends, because
// a replacement would stop its work.
func TestANewAddressReplacesTheLongLivedPodsAndNotTheJobs(t *testing.T) {
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, managedBroker(testSecureAddress))
	cluster.heldCatalog("house").Spec.Jellyfin = jellyfinCatalog().Spec.Jellyfin
	operator.pass()
	jobs := slices.Sorted(maps.Keys(cluster.jobs))
	longLived := []string{"den-media-browser", "house-catalog-0", "house-progress-0", "house-jellyfin"}
	for _, name := range longLived {
		if pod := cluster.heldPod(name); pod == nil || !podConnectsToBus(&pod.Spec) {
			t.Fatalf("the first pass stood no %s that connects: %v", name, slices.Sorted(maps.Keys(clientSpecs(cluster))))
		}
	}
	if len(jobs) == 0 {
		t.Fatal("the first pass created no Job")
	}

	useBroker(operator, managedBroker("mqtts://bus.media.svc:8883"))
	operator.pass()
	operator.pass()

	for _, name := range longLived {
		pod := cluster.heldPod(name)
		if pod == nil {
			t.Errorf("no %s stands after the address changed, want its replacement", name)
			continue
		}
		for _, container := range append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...) {
			address := envValue(container.Env, busAddressVariable) + envValue(container.Env, mediaBusAddressVariable)
			if connectsToBus(&container) && address != "mqtts://bus.media.svc:8883" {
				t.Errorf("the container %s of %s dials %q, want the new address", container.Name, name, address)
			}
		}
	}
	if after := slices.Sorted(maps.Keys(cluster.jobs)); !slices.Equal(after, jobs) {
		t.Errorf("the Jobs are %v, want %v as they were", after, jobs)
	}
	for _, name := range jobs {
		for _, container := range cluster.jobs[name].Spec.Template.Spec.Containers {
			if address := envValue(container.Env, busAddressVariable); address != "" && address != testSecureAddress {
				t.Errorf("the Job %s dials %q, want the address it started with", name, address)
			}
		}
	}
}

// LIBRARY_BROKER names a Broker as <namespace>/<name>.
func TestTheBrokerSetting(t *testing.T) {
	cases := []struct {
		value string
		want  brokerName
		ok    bool
	}{
		{"liken-system/bus", brokerName{"liken-system", "bus"}, true},
		{"bus", brokerName{}, false},
		{"/bus", brokerName{}, false},
		{"liken-system/", brokerName{}, false},
		{"a/b/c", brokerName{}, false},
	}
	for _, one := range cases {
		t.Run(one.value, func(t *testing.T) {
			got, err := parseBrokerName(one.value)
			if got != one.want || (err == nil) != one.ok {
				t.Errorf("parseBrokerName(%q) = %v, %v, want %v", one.value, got, err, one.want)
			}
			if err != nil && !strings.Contains(err.Error(), brokerVariable) {
				t.Errorf("err = %v, want it to name %s", err, brokerVariable)
			}
		})
	}
}

// The signer and the role that this operator names are mqtt-operator's.
func TestTheClientSignerAndRoleAreMQTTOperators(t *testing.T) {
	if mqttClientSigner != mqtt.SignerName || mqttClientRole != mqtt.ClientClusterRole {
		t.Errorf("the operator names %s and %s, want mqtt-operator's %s and %s",
			mqttClientSigner, mqttClientRole, mqtt.SignerName, mqtt.ClientClusterRole)
	}
}

// While the Broker has no address, the stand of a client pod answers the
// pod that runs, so the Catalog and the endpoints report it as before.
func TestAClientPodThatRunsIsTheStandingPodWhileTheBrokerHasNoAddress(t *testing.T) {
	cases := []struct {
		name  string
		stand func(*operator, *Pod) (*Pod, error)
	}{
		{"a pod", func(o *operator, desired *Pod) (*Pod, error) { return o.standPod(t.Context(), desired, testNow) }},
		{"a copy of a store of several copies", func(o *operator, desired *Pod) (*Pod, error) {
			stood, _, err := o.standCopy(t.Context(), desired, testNow)
			return stood, err
		}},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			operator := testOperator(t, cluster)
			running := testCatalogPod(housekeepingCatalog(), 0)
			running.Status.Phase = podRunning
			cluster.pods[running.Metadata.Name] = running
			useBroker(operator, brokerState{})

			stood, err := one.stand(operator, testCatalogPod(housekeepingCatalog(), 0))

			if err != nil || stood == nil || stood.Status.Phase != podRunning {
				t.Errorf("the stand answered %v, %v, want the pod that runs", stood, err)
			}
		})
	}
}

// createJob refuses a Job whose pod connects to the broker while no such
// pod can start, whichever step of the pass asks for it.
func TestNoJobThatConnectsStartsWhileTheBrokerHasNoAddress(t *testing.T) {
	cluster := newFakeCluster()
	operator := testOperator(t, cluster)
	useBroker(operator, brokerState{})
	plan := libraryJob{mode: jobModeGaps, phases: servedPhases(spreadAppearances(1), providerSet{})[:1]}
	job := buildLibraryJob(spreadAppearances(1), providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

	_, err := operator.createJob(t.Context(), job)

	if !errors.Is(err, errClientsBlocked) {
		t.Errorf("err = %v, want %v", err, errClientsBlocked)
	}
	if got := cluster.countRequests(http.MethodPost, "jobs"); got != 0 {
		t.Errorf("the operator posted %d Jobs, want none", got)
	}
}

// While the Broker has no address, the operator still stops what a
// Library turned off: a worker of a fact that is off, and a titles Job
// of a Library whose titles are off. Only the creates wait.
func TestTurningAFactOffStopsItsWorkerWhileTheBrokerHasNoAddress(t *testing.T) {
	cluster := newFakeCluster()
	boundHouse(cluster)
	worker := heldTrickplayWorker(cluster, 1, JobStatus{Active: 1})
	fit := titlesFitJobOn("120", JobStatus{Active: 1})
	cluster.jobs["house/"+fit.Metadata.Name] = &fit
	operator := testOperator(t, cluster)
	useBroker(operator, brokerState{})

	operator.pass()

	for _, name := range []string{worker.Metadata.Name, fit.Metadata.Name} {
		if cluster.heldJob("house", name) != nil {
			t.Errorf("the Job %s still runs, want it deleted", name)
		}
	}
}

// podContainerNames are the names of a pod's containers, its native
// sidecars first.
func podContainerNames(pod *Pod) []string {
	return strings.Fields(containerNames(append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...)))
}

// While no client pod can start, the first copy of each store starts
// without the container that connects to the broker, so the namespace
// keeps a durable copy of its catalog and of its progress. When the
// Broker has an address again, the pass replaces the copy with the whole
// pod, as for any change of the pod it builds.
func TestTheFirstCopyOfAStoreStartsWithoutItsBrokerClientWhileTheBrokerHasNoAddress(t *testing.T) {
	cases := []struct {
		name   string
		pod    string
		client string
	}{
		{"the catalog", "house-catalog-0", reporterContainer},
		{"the progress store", "house-progress-0", recorderContainer},
	}
	for _, one := range cases {
		for _, ended := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a copy that ended %v", one.name, ended), func(t *testing.T) {
				firstCopyWithoutItsClient(t, one.pod, one.client, ended)
			})
		}
	}
}

// firstCopyWithoutItsClient runs the case of the test above: passes with
// no Broker, with no copy or with a copy that the kubelet ended, and then
// the passes after the Broker has an address.
func firstCopyWithoutItsClient(t *testing.T, name, client string, ended bool) {
	t.Helper()
	cluster := newFakeCluster()
	boundHouse(cluster)
	operator := testOperator(t, cluster)
	if ended {
		useBroker(operator, managedBroker(testSecureAddress))
		operator.pass()
		cluster.heldPod(name).Status.Phase = podFailed
	}
	useBroker(operator, brokerState{})

	// A copy that ended is deleted at once, because the copy without its
	// client is another pod, and the next pass creates that copy.
	operator.pass()
	operator.pass()

	copied := cluster.heldPod(name)
	if copied == nil {
		t.Fatalf("the passes left no %s, want the copy without its broker client", name)
	}
	if names := podContainerNames(copied); slices.Contains(names, client) || podConnectsToBus(&copied.Spec) {
		t.Errorf("the copy runs %v, want no %s and no container that connects", names, client)
	}
	// The API server refuses a pod with no container that is not a native
	// sidecar.
	if len(copied.Spec.Containers) == 0 {
		t.Errorf("the copy has the native sidecars %v and no container", podContainerNames(copied))
	}
	catalog := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
	if catalog.Reason != reasonBrokerUnavailable {
		t.Errorf("the Catalog's Ready is %s, want BrokerUnavailable while the copy runs without its %s",
			catalog.Reason, client)
	}

	useBroker(operator, managedBroker(testSecureAddress))
	operator.pass()
	operator.pass()

	whole := cluster.heldPod(name)
	if whole == nil || !slices.Contains(podContainerNames(whole), client) {
		t.Errorf("after the Broker has an address, the copy is %v, want it with its %s", whole, client)
	}
}

// A copy that runs with its broker client keeps running while the Broker
// has no address, because a replacement without the client would stop
// the copy for nothing.
func TestARunningFirstCopyKeepsItsBrokerClientWhileTheBrokerHasNoAddress(t *testing.T) {
	cluster := newFakeCluster()
	operator := houseOfClients(t, cluster, managedBroker(testSecureAddress))
	operator.pass()
	for _, pod := range cluster.pods {
		pod.Status.Phase = podRunning
	}

	useBroker(operator, brokerState{})
	operator.pass()

	for _, name := range []string{"house-catalog-0", "house-progress-0"} {
		if pod := cluster.heldPod(name); pod == nil || !podConnectsToBus(&pod.Spec) {
			t.Errorf("the copy %s is %v, want the running copy with its broker client", name, pod)
		}
	}
	if got := cluster.countRequests(http.MethodDelete, "pods"); got != 0 {
		t.Errorf("the pass deleted %d pods, want none", got)
	}
}

// A refused create of the ServiceAccount or the RoleBinding holds the
// namespace's client pods with the reason ServiceAccountNotCreated, and
// the next pass tries again.
func TestARefusedCreateOfTheClientAccountIsTriedAgain(t *testing.T) {
	cluster := newFakeCluster()
	cluster.broken[serviceAccountsPath("house")] = http.StatusForbidden
	operator := houseOfClients(t, cluster, managedBroker(testSecureAddress))

	operator.pass()

	ready := conditionOf(t, cluster.heldLibrary("movies").Status, conditionReady)
	if ready.Reason != reasonServiceAccountNotCreated {
		t.Errorf("Ready is %s: %q, want ServiceAccountNotCreated", ready.Reason, ready.Message)
	}
	if pod := cluster.heldPod("den-media-browser"); pod != nil {
		t.Error("the pass created the screen, which connects to the broker")
	}

	delete(cluster.broken, serviceAccountsPath("house"))
	operator.pass()

	if cluster.busClients.accounts["house/library-client"] == nil {
		t.Error("the next pass created no ServiceAccount")
	}
}

// While the Broker has no address, the Jellyfin backfill waits with no
// line in the log and no step of its retry wait, so it starts at the
// first pass after the Broker has an address.
func TestTheJellyfinBackfillWaitsForTheBrokerWithoutABackoff(t *testing.T) {
	catalog := jellyfinCatalog()
	cluster := newFakeCluster()
	operator, logged := loggingOperator(t, cluster)
	useBroker(operator, brokerState{})

	for range 3 {
		operator.standJellyfinBackfill(t.Context(), catalog, nil, []*Pod{readyProgressPod(catalog)}, testNow)
	}

	if logged.Len() != 0 {
		t.Errorf("logged %q, want nothing while the Broker has no address", logged)
	}
	useBroker(operator, brokerState{found: true, address: testBusAddress})
	status := operator.standJellyfinBackfill(t.Context(), catalog, nil, []*Pod{readyProgressPod(catalog)}, testNow)
	if status == nil || status.Backfill != backfillRunning {
		t.Errorf("the backfill is %+v after the Broker has an address, want it running", status)
	}
}

// The scheme of a broker URL is read in any case, as the URL standard
// says, so MQTTS:// is a secure address.
func TestASecureAddressInAnyCase(t *testing.T) {
	if !secureAddress("MQTTS://bus.liken-system.svc") || secureAddress("mqtt://bus.liken-system.svc") {
		t.Error("secureAddress reads the scheme by its case")
	}
}
