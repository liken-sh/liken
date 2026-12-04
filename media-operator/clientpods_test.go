package main

// These tests cover what the operator gives each pod that connects to the
// bus, and the BusReady condition of the objects whose pods wait.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// plaintextBroker is the Broker of the bus with an mqtt:// address, as
// an external Broker in plaintext has it.
func plaintextBroker() *mqtt.Broker {
	return &mqtt.Broker{
		ObjectMeta: metav1.ObjectMeta{Name: testBroker.name, Namespace: testBroker.namespace},
		Status:     mqtt.BrokerStatus{Address: testBusAddress},
	}
}

// managedTrust is the status.trustBundle of a managed Broker.
func managedTrust() *mqtt.TrustBundle {
	return &mqtt.TrustBundle{
		SignerName:    mqtt.SignerName,
		LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"}},
	}
}

// managedBroker is the Broker of the bus as mqtt-operator runs it.
func managedBroker() *mqtt.Broker {
	return &mqtt.Broker{
		ObjectMeta: metav1.ObjectMeta{Name: testBroker.name, Namespace: testBroker.namespace},
		Status: mqtt.BrokerStatus{
			Address:     "mqtts://bus.liken-system.svc:8883",
			TrustBundle: managedTrust(),
		},
	}
}

// withoutBusReady removes BusReady from a status's conditions, for a
// test of another part of the status. It returns nil when no other
// condition remains, as the status has no conditions then.
func withoutBusReady(list []conditions.Condition) []conditions.Condition {
	var rest []conditions.Condition
	for _, condition := range list {
		if condition.Type != busReadyCondition {
			rest = append(rest, condition)
		}
	}
	return rest
}

// namespaceOf returns the namespace in an API path.
func namespaceOf(path string) string {
	_, rest, _ := strings.Cut(path, "/namespaces/")
	namespace, _, _ := strings.Cut(rest, "/")
	return namespace
}

// createClientObject stores a ServiceAccount or a RoleBinding, and
// answers 409 for a name that is taken, as the API server does.
func (f *fakeCluster) createClientObject(w http.ResponseWriter, r *http.Request, into map[string]*clientObject) {
	object := &clientObject{}
	_ = json.NewDecoder(r.Body).Decode(object)
	key := object.Metadata.Namespace + "/" + object.Metadata.Name
	if _, taken := into[key]; taken {
		w.WriteHeader(http.StatusConflict)
		return
	}
	into[key] = object
	_ = json.NewEncoder(w).Encode(object)
}

// clientPodCase builds one pod that connects to the bus, after the test
// set the Broker, and names the container whose client connects.
type clientPodCase struct {
	name      string
	container string
	created   func(t *testing.T, media *operator, cluster *fakeCluster) *Pod
}

// clientPodCases are the pods that the operator creates and that connect
// to the bus: the command sidecar of a playback pod, an idle pod, and a
// Remote's pod. Each one reads the Broker through a pass.
var clientPodCases = []clientPodCase{
	{
		name:      "the command sidecar of a playback pod",
		container: commandContainer,
		created: func(t *testing.T, media *operator, cluster *fakeCluster) *Pod {
			cluster.plays["movie"] = housePlay("nfs://nas/movies/film.mkv")
			cluster.players["theater"] = housePlayer()
			media.pass()
			return cluster.pods["movie-playback"]
		},
	},
	{
		name:      "an idle pod",
		container: idleContainer,
		created: func(t *testing.T, media *operator, cluster *fakeCluster) *Pod {
			media.idleDisplayClass = "display-draw"
			media.followBroker()
			mustSucceed(t, media.reconcileIdle(playerWithDisplay(), "", nil))
			return cluster.pods["theater-idle"]
		},
	},
	{
		name:      "a Remote's pod",
		container: remoteReaderContainer,
		created: func(t *testing.T, media *operator, cluster *fakeCluster) *Pod {
			media.followBroker()
			mustSucceed(t, media.reconcileRemote(remoteWithController(), claimRead{}))
			return cluster.pods["sofa-remote"]
		},
	},
}

// brokerCluster is a cluster whose Broker of the bus is broker.
func brokerCluster(broker *mqtt.Broker) *fakeCluster {
	cluster := newFakeCluster()
	cluster.brokers[testBroker.String()] = broker
	return cluster
}

// podVolume returns the pod's volume of that name, or nil.
func podVolume(pod *Pod, name string) *Volume {
	for index := range pod.Spec.Volumes {
		if pod.Spec.Volumes[index].Name == name {
			return &pod.Spec.Volumes[index]
		}
	}
	return nil
}

// mountPaths maps each volume that the container mounts to its path.
func mountPaths(container Container) map[string]string {
	paths := map[string]string{}
	for _, mount := range container.VolumeMounts {
		if !mount.ReadOnly {
			paths[mount.Name] = "writable " + mount.MountPath
			continue
		}
		paths[mount.Name] = mount.MountPath
	}
	return paths
}

// For a managed Broker, each client pod runs as media-client and gets
// the Broker's address, a certificate from mqtt-operator's signer, and
// the CA that the Broker's status.trustBundle selects.
func TestAClientPodOfAManagedBrokerGetsACertificateAndTheCA(t *testing.T) {
	for _, each := range clientPodCases {
		t.Run(each.name, func(t *testing.T) {
			cluster := brokerCluster(managedBroker())
			media := testOperator(t, cluster, make(chan struct{}, 1))

			pod := each.created(t, media, cluster)

			if pod == nil {
				t.Fatalf("the operator created no pod, requests were %v", cluster.requests)
			}
			container := podContainer(t, pod, each.container)
			mustMatch(t, envValue(container, busAddressVariable), "mqtts://bus.liken-system.svc:8883")
			mustMatch(t, pod.Spec.ServiceAccountName, clientServiceAccount)
			mustMatch(t, mountPaths(container)[certificateVolumeName], "/var/run/mqtt/certificate")
			mustMatch(t, mountPaths(container)[trustVolumeName], "/var/run/mqtt/trust")
			certificate := podVolume(pod, certificateVolumeName).Projected.Sources[0].PodCertificate
			mustMatch(t, *certificate, PodCertificateProjection{
				SignerName:           "mqtt.liken.sh/client",
				KeyType:              "ECDSAP384",
				CertificateChainPath: "tls.crt",
				KeyPath:              "tls.key",
			})
			trust := podVolume(pod, trustVolumeName).Projected.Sources[0].ClusterTrustBundle
			mustMatch(t, trust.SignerName, "mqtt.liken.sh/client")
			mustMatch(t, trust.LabelSelector.MatchLabels["mqtt.liken.sh/client-ca"], "true")
			mustMatch(t, trust.Name, "")
			mustMatch(t, trust.Path, "ca.crt")
		})
	}
}

// A Broker in plaintext gives each client pod only the address: no
// ServiceAccount of the operator's and no volume for TLS.
func TestAClientPodOfAPlaintextBrokerGetsOnlyTheAddress(t *testing.T) {
	for _, each := range clientPodCases {
		t.Run(each.name, func(t *testing.T) {
			cluster := brokerCluster(plaintextBroker())
			media := testOperator(t, cluster, make(chan struct{}, 1))

			pod := each.created(t, media, cluster)

			if pod == nil {
				t.Fatalf("the operator created no pod, requests were %v", cluster.requests)
			}
			mustMatch(t, envValue(podContainer(t, pod, each.container), busAddressVariable), testBusAddress)
			mustMatch(t, pod.Spec.ServiceAccountName, "")
			mustMatch(t, podVolume(pod, certificateVolumeName) == nil, true)
			mustMatch(t, podVolume(pod, trustVolumeName) == nil, true)
			mustMatch(t, len(cluster.accounts)+len(cluster.bindings), 0)
		})
	}
}

// An external Broker with TLS and no CA of its own has no trustBundle,
// so a client pod gets a certificate and no trust volume, and checks the
// broker against the CAs of its image.
func TestAClientPodOfABrokerWithNoTrustBundleGetsNoTrustVolume(t *testing.T) {
	broker := managedBroker()
	broker.Status.TrustBundle = nil
	cluster := brokerCluster(broker)
	media := testOperator(t, cluster, make(chan struct{}, 1))

	pod := clientPodCases[2].created(t, media, cluster)

	mustMatch(t, podVolume(pod, certificateVolumeName) != nil, true)
	mustMatch(t, podVolume(pod, trustVolumeName) == nil, true)
	_, mounted := mountPaths(podContainer(t, pod, remoteReaderContainer))[trustVolumeName]
	mustMatch(t, mounted, false)
}

// A trustBundle that names one ClusterTrustBundle projects that bundle.
func TestATrustBundleWithANameProjectsThatBundle(t *testing.T) {
	broker := managedBroker()
	broker.Status.TrustBundle = &mqtt.TrustBundle{Name: "bus-ca"}
	cluster := brokerCluster(broker)
	media := testOperator(t, cluster, make(chan struct{}, 1))

	pod := clientPodCases[2].created(t, media, cluster)

	trust := podVolume(pod, trustVolumeName).Projected.Sources[0].ClusterTrustBundle
	mustMatch(t, trust.Name, "bus-ca")
	mustMatch(t, trust.SignerName, "")
	mustMatch(t, trust.LabelSelector == nil, true)
}

// For a managed Broker, the operator creates the ServiceAccount and the
// RoleBinding media-client in the namespace of each client pod, once.
func TestTheOperatorCreatesTheClientServiceAccountAndItsRoleBinding(t *testing.T) {
	cluster := brokerCluster(managedBroker())
	media := testOperator(t, cluster, make(chan struct{}, 1))

	clientPodCases[2].created(t, media, cluster)
	media.gates = nil
	mustSucceed(t, media.reconcileRemote(remoteWithController(), claimRead{}))

	account := cluster.accounts["house/media-client"]
	mustMatch(t, account.Kind, "ServiceAccount")
	mustMatch(t, account.Metadata.Labels[managedByLabel], "media-operator")
	mustMatch(t, *account.AutomountServiceAccountToken, false)
	binding := cluster.bindings["house/media-client"]
	mustMatch(t, *binding.RoleRef, roleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "mqtt-client"})
	mustMatch(t, len(binding.Subjects), 1)
	mustMatch(t, binding.Subjects[0], subject{Kind: "ServiceAccount", Name: "media-client", Namespace: "house"})
	mustMatchAll(t, clientCreates(cluster), []string{
		"POST /api/v1/namespaces/house/serviceaccounts",
		"POST /apis/rbac.authorization.k8s.io/v1/namespaces/house/rolebindings",
	})
}

// clientCreates lists the requests that created a ServiceAccount or a
// RoleBinding.
func clientCreates(cluster *fakeCluster) []string {
	var creates []string
	for _, request := range cluster.requests {
		if strings.HasPrefix(request, http.MethodPost) &&
			(strings.HasSuffix(request, "/serviceaccounts") || strings.HasSuffix(request, "/rolebindings")) {
			creates = append(creates, request)
		}
	}
	return creates
}

// A create that the view did not see yet gets a 409, and the operator
// reads the object to learn whether it created the object itself.
func TestACreateThatConflictsReadsTheObject(t *testing.T) {
	cases := []struct {
		name    string
		account *clientObject
		created bool
	}{
		{"the operator's own object", ptr(clientServiceAccountObject("house")), true},
		{"another writer's object", &clientObject{Metadata: ObjectMeta{Name: "media-client", Namespace: "house"}}, false},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			cluster := brokerCluster(managedBroker())
			cluster.accounts["house/media-client"] = each.account
			cluster.bindings["house/media-client"] = ptr(clientRoleBindingObject("house"))
			media := testOperator(t, cluster, make(chan struct{}, 1))
			// The view has not seen the objects yet.
			unseen := newFakeCluster().view()
			media.view.clientAccounts, media.view.clientBindings = unseen.clientAccounts, unseen.clientBindings
			media.followBroker()

			mustSucceed(t, media.reconcileRemote(remoteWithController(), claimRead{}))

			_, created := cluster.pods["sofa-remote"]
			mustMatch(t, created, each.created)
			mustMatch(t, slices.Contains(cluster.requests, "GET /api/v1/namespaces/house/serviceaccounts/media-client"), true)
		})
	}
}

// An object named media-client that another writer created is left
// alone, and the operator creates no client pod in that namespace.
func TestAnotherWritersMediaClientStopsTheClientPods(t *testing.T) {
	for _, kind := range []string{"ServiceAccount", "RoleBinding"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := brokerCluster(managedBroker())
				cluster.remotes["sofa"] = remoteWithController()
				foreign := &clientObject{Kind: kind, Metadata: ObjectMeta{Name: "media-client", Namespace: "house"}}
				if kind == "ServiceAccount" {
					cluster.accounts["house/media-client"] = foreign
				} else {
					cluster.bindings["house/media-client"] = foreign
				}
				media := testOperator(t, cluster, make(chan struct{}, 1))

				media.pass()

				_, created := cluster.pods["sofa-remote"]
				mustMatch(t, created, false)
				mustMatch(t, cluster.accounts["house/media-client"].Metadata.Labels[managedByLabel] == "", kind == "ServiceAccount")
				condition, _ := conditions.Find(cluster.remotes["sofa"].Status.Conditions, busReadyCondition)
				mustMatch(t, condition.Status, conditions.False)
				mustMatch(t, condition.Reason, reasonNameInUse)
				mustMatch(t, condition.Message, "The "+kind+" media-client in the namespace house was not created by media-operator, so the operator creates no pod that connects to the bus. Delete it or rename it")
				mustMatchAll(t, reasonsOn(cluster, "Remote", "sofa"), []string{"Warning NameInUse"})
			})
		})
	}
}

// busReady returns an object's BusReady condition.
func busReady(t *testing.T, list []conditions.Condition) conditions.Condition {
	t.Helper()
	condition, found := conditions.Find(list, busReadyCondition)
	if !found {
		t.Fatalf("the conditions are %+v, want BusReady", list)
	}
	return condition
}

// While the Broker has no address, the operator creates no pod that
// connects to the bus. The Play waits in Pending, and the Play, its
// Player, and the Remote each report the reason.
func TestABrokerWithNoAddressStopsNewClientPods(t *testing.T) {
	cases := []struct {
		name    string
		broker  *mqtt.Broker
		message string
	}{
		{
			name:    "no Broker",
			message: "The Broker liken-system/bus that MEDIA_BROKER names does not exist, so the operator creates no pod that connects to the bus",
		},
		{
			name:    "a Broker with no address",
			broker:  &mqtt.Broker{ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "liken-system"}},
			message: "The Broker liken-system/bus has no status.address yet, so the operator creates no pod that connects to the bus",
		},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				delete(cluster.brokers, testBroker.String())
				if each.broker != nil {
					cluster.brokers[testBroker.String()] = each.broker
				}
				cluster.plays["movie"] = housePlay("nfs://nas/movies/film.mkv")
				cluster.players["theater"] = housePlayer()
				cluster.remotes["sofa"] = remoteWithController()
				media := testOperator(t, cluster, make(chan struct{}, 1))

				media.pass()

				mustMatch(t, len(cluster.pods), 0)
				play := cluster.plays["movie"].Status
				mustMatch(t, play.Phase, phasePending)
				mustMatch(t, play.Message, each.message)
				for _, list := range [][]conditions.Condition{
					play.Conditions,
					cluster.players["theater"].Status.Conditions,
					cluster.remotes["sofa"].Status.Conditions,
				} {
					condition := busReady(t, list)
					mustMatch(t, condition.Status, conditions.False)
					mustMatch(t, condition.Reason, reasonBrokerUnavailable)
					mustMatch(t, condition.Message, each.message)
				}
				for _, kind := range []string{"Play", "Remote"} {
					name := map[string]string{"Play": "movie", "Remote": "sofa"}[kind]
					mustMatchAll(t, reasonsOn(cluster, kind, name), []string{"Warning BrokerUnavailable"})
				}
				mustMatch(t, slices.Contains(reasonsOn(cluster, "Player", "theater"), "Warning BrokerUnavailable"), true)
			})
		})
	}
}

// A pod that runs keeps running when the Broker loses its address, so a
// film that plays does not stop.
func TestABrokerThatLosesItsAddressKeepsThePodsThatRun(t *testing.T) {
	cluster := runningCluster(housePlayer())
	remote := remoteWithController()
	cluster.remotes["sofa"] = remote
	media := testOperator(t, cluster, make(chan struct{}, 1))
	claim := buildRemoteClaim(remote)
	seedPersistent(t, cluster, claim, media.resources.apply(
		buildRemotePod(remote, claim, media.sidecarImage, testBus, media.topicBase)))
	cluster.brokers[testBroker.String()].Status.Address = ""

	media.pass()

	mustMatch(t, countRequests(cluster, http.MethodDelete, "pods"), 0)
	mustMatch(t, cluster.plays["movie"].Status.Phase, phaseRunning)
	mustMatch(t, busReady(t, cluster.plays["movie"].Status.Conditions).Reason, reasonBrokerUnavailable)
}

// When the Broker gets a new address, the operator replaces each
// Remote's pod, so it connects to the new address. A playback pod keeps
// its address until its run ends.
func TestANewBrokerAddressReplacesARemotesPodAndNotAPlaybackPod(t *testing.T) {
	cluster := runningCluster(housePlayer())
	remote := remoteWithController()
	cluster.remotes["sofa"] = remote
	media := testOperator(t, cluster, make(chan struct{}, 1))
	claim := buildRemoteClaim(remote)
	seedPersistent(t, cluster, claim, media.resources.apply(
		buildRemotePod(remote, claim, media.sidecarImage, testBus, media.topicBase)))
	cluster.brokers[testBroker.String()] = managedBroker()

	media.pass()

	_, kept := cluster.pods["sofa-remote"]
	mustMatch(t, kept, false)
	playback := podContainer(t, cluster.pods["movie-playback"], commandContainer)
	mustMatch(t, envValue(playback, busAddressVariable), testBusAddress)

	media.pass()

	replacement, created := cluster.pods["sofa-remote"]
	if !created {
		t.Fatalf("no Remote pod was created again, requests were %v", cluster.requests)
	}
	mustMatch(t, envValue(podContainer(t, replacement, remoteReaderContainer), busAddressVariable),
		"mqtts://bus.liken-system.svc:8883")
}

// When the Broker gets a new address, the operator replaces the idle
// pod and keeps its claim.
func TestANewBrokerAddressReplacesTheIdlePod(t *testing.T) {
	cluster := brokerCluster(managedBroker())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.idleDisplayClass = "display-draw"
	player := playerWithDisplay()
	claim := buildIdleClaim(player, media.idleDisplayClass)
	seedPersistent(t, cluster, claim, media.resources.apply(
		plainIdlePod(player, claim, testBus, media.topicBase, "")))
	media.followBroker()

	mustSucceed(t, media.reconcileIdle(player, "", nil))

	_, kept := cluster.pods["theater-idle"]
	mustMatch(t, kept, false)
	_, claimKept := cluster.claims["theater-idle-devices"]
	mustMatch(t, claimKept, true)
}

// The operator's own client dials the Broker's address, and a pass
// that reads a new address gives the client the new target.
func TestThePassRetargetsTheOperatorsClient(t *testing.T) {
	cluster := newFakeCluster()
	var log bytes.Buffer
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.log = &log
	media.busFollowed = false

	media.pass()
	target, _ := media.bus.currentTarget()
	mustMatch(t, target.address, testBusAddress)

	cluster.brokers[testBroker.String()] = managedBroker()
	media.pass()
	media.pass()
	target, _ = media.bus.currentTarget()
	mustMatch(t, target.address, "mqtts://bus.liken-system.svc:8883")
	mustMatch(t, target.tls.serverName, "bus.liken-system.svc")

	delete(cluster.brokers, testBroker.String())
	media.pass()
	target, _ = media.bus.currentTarget()
	mustMatch(t, target == nil, true)

	mustMatchAll(t, strings.Split(strings.TrimSpace(log.String()), "\n"), []string{
		"media.liken.sh: dialing mqtt://bus.media.svc:1883, the address of the Broker liken-system/bus",
		"media.liken.sh: dialing mqtts://bus.liken-system.svc:8883, the address of the Broker liken-system/bus",
		"media.liken.sh: the bus has no broker to dial: The Broker liken-system/bus that MEDIA_BROKER names does not exist",
	})
}

// An address that is not a bus URL leaves the operator with no broker
// to dial, and the condition names the fault.
func TestABrokerAddressThatIsNotABusURLStopsNewClientPods(t *testing.T) {
	cluster := newFakeCluster()
	cluster.brokers[testBroker.String()].Status.Address = "bus.liken-system.svc:1883"
	cluster.remotes["sofa"] = remoteWithController()
	media := testOperator(t, cluster, make(chan struct{}, 1))

	media.pass()

	condition := busReady(t, cluster.remotes["sofa"].Status.Conditions)
	mustMatch(t, condition.Reason, reasonBrokerUnavailable)
	mustMatch(t, strings.HasPrefix(condition.Message, "The status.address of the Broker liken-system/bus: the bus address is not"), true)
}

// A refused create of the ServiceAccount stops new client pods in the
// namespace, and the next pass tries again.
func TestARefusedServiceAccountCreateIsTriedAgain(t *testing.T) {
	cluster := brokerCluster(managedBroker())
	cluster.remotes["sofa"] = remoteWithController()
	cluster.fails["/api/v1/namespaces/house/serviceaccounts"] = true
	media := testOperator(t, cluster, make(chan struct{}, 1))

	media.pass()

	_, created := cluster.pods["sofa-remote"]
	mustMatch(t, created, false)
	condition := busReady(t, cluster.remotes["sofa"].Status.Conditions)
	mustMatch(t, condition.Reason, reasonServiceAccountNotCreated)

	delete(cluster.fails, "/api/v1/namespaces/house/serviceaccounts")
	media.pass()

	_, created = cluster.pods["sofa-remote"]
	mustMatch(t, created, true)
	mustMatch(t, busReady(t, cluster.remotes["sofa"].Status.Conditions).Reason, reasonBrokerAvailable)
}

func TestParseBrokerReference(t *testing.T) {
	reference, err := parseBrokerReference("liken-system/bus")
	mustSucceed(t, err)
	mustMatch(t, reference, brokerReference{namespace: "liken-system", name: "bus"})
	for _, value := range []string{"", "bus", "/bus", "liken-system/", "a/b/c"} {
		t.Run(value, func(t *testing.T) {
			_, err := parseBrokerReference(value)
			mustFail(t, err)
		})
	}
}

// A new trustBundle at the same address gives the operator's client a
// new target, so it reads the new CA at its next connection.
func TestANewTrustBundleRetargetsTheOperatorsClient(t *testing.T) {
	cluster := brokerCluster(managedBroker())
	var log bytes.Buffer
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.log = &log
	media.busFollowed = false
	media.pass()

	cluster.brokers[testBroker.String()].Status.TrustBundle = &mqtt.TrustBundle{Name: "bus-ca"}
	media.pass()

	mustMatch(t, strings.Count(log.String(), "media.liken.sh: dialing mqtts://bus.liken-system.svc:8883"), 2)
}

// While the gate is closed, an idle pod and a Remote's pod that run keep
// running, and the operator creates neither when it is missing.
func TestAClosedGateKeepsTheLongLivedPodsAndCreatesNone(t *testing.T) {
	cluster := newFakeCluster()
	delete(cluster.brokers, testBroker.String())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.idleDisplayClass = "display-draw"
	player, remote := playerWithDisplay(), remoteWithController()
	idleClaim, remoteClaim := buildIdleClaim(player, media.idleDisplayClass), buildRemoteClaim(remote)
	media.followBroker()

	mustSucceed(t, media.reconcileIdle(player, "", nil))
	mustSucceed(t, media.reconcileRemote(remote, claimRead{}))
	mustMatch(t, len(cluster.pods)+len(cluster.claims), 0)

	// Pods from before, built for another address, stay.
	seedPersistent(t, cluster, idleClaim, media.resources.apply(
		plainIdlePod(player, idleClaim, testBus, media.topicBase, "")))
	seedPersistent(t, cluster, remoteClaim, media.resources.apply(
		buildRemotePod(remote, remoteClaim, media.sidecarImage, busClient{address: "mqtt://old.example"}, media.topicBase)))

	mustSucceed(t, media.reconcileIdle(player, "", nil))
	mustSucceed(t, media.reconcileRemote(remote, claimRead{}))
	mustMatch(t, countRequests(cluster, http.MethodDelete, "pods"), 0)
	mustMatch(t, len(cluster.pods), 2)
}

// A playback pod that the view still has and the API server no longer
// has is not created again while the gate is closed.
func TestAClosedGateCreatesNoPlaybackPodAfterTheViewLags(t *testing.T) {
	cluster := runningCluster(housePlayer())
	delete(cluster.brokers, testBroker.String())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	// The view still has the failed pod that the API server deleted, so
	// the pass reads the API server.
	lagging := runningCluster(housePlayer())
	lagging.pods["movie-playback"].Status.Phase = podFailed
	media.view.pods = lagging.view().pods
	delete(cluster.pods, "movie-playback")

	media.pass()

	_, created := cluster.pods["movie-playback"]
	mustMatch(t, created, false)
}

// BusReady keeps its lastTransitionTime while its status stays the same.
func TestBusReadyKeepsItsTransitionTimeWhileItsStatusStays(t *testing.T) {
	cluster := newFakeCluster()
	remote := remoteWithController()
	earlier := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	remote.Status.Conditions = []conditions.Condition{{
		Type: busReadyCondition, Status: conditions.True, Reason: reasonBrokerAvailable,
		Message: "Pods connect to mqtt://old.example, the address of the Broker liken-system/bus", LastTransitionTime: earlier,
	}}
	cluster.remotes["sofa"] = remote
	media := testOperator(t, cluster, make(chan struct{}, 1))

	media.pass()

	condition := busReady(t, cluster.remotes["sofa"].Status.Conditions)
	mustMatch(t, condition.Message, "Pods connect to mqtt://bus.media.svc:1883, the address of the Broker liken-system/bus")
	mustMatch(t, condition.LastTransitionTime.Equal(earlier), true)
}

// The operator decides the gate of a namespace once in a pass, so two
// Remotes in a namespace that the view has not caught up with cause one
// create of each object.
func TestTheGateOfANamespaceIsDecidedOncePerPass(t *testing.T) {
	cluster := brokerCluster(managedBroker())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	unseen := newFakeCluster().view()
	media.view.clientAccounts, media.view.clientBindings = unseen.clientAccounts, unseen.clientBindings
	media.followBroker()
	other := remoteWithController()
	other.Metadata.Name = "den"

	mustSucceed(t, media.reconcileRemote(remoteWithController(), claimRead{}))
	mustSucceed(t, media.reconcileRemote(other, claimRead{}))

	mustMatch(t, len(clientCreates(cluster)), 2)
}

// A playback pod that fails while the gate is closed is deleted, and no
// new pod is created until the Broker has an address again. The run
// then resumes in a new pod that has the address.
func TestAFailedPlaybackPodWaitsForTheGateBeforeItIsRecreated(t *testing.T) {
	cluster := runningCluster(housePlayer())
	delete(cluster.brokers, testBroker.String())
	cluster.pods["movie-playback"].Status.Phase = podFailed
	media := testOperator(t, cluster, make(chan struct{}, 1))

	media.pass()

	_, created := cluster.pods["movie-playback"]
	mustMatch(t, created, false)
	mustMatch(t, busReady(t, cluster.plays["movie"].Status.Conditions).Reason, reasonBrokerUnavailable)

	cluster.brokers[testBroker.String()] = plaintextBroker()
	media.pass()

	pod, created := cluster.pods["movie-playback"]
	if !created {
		t.Fatalf("no playback pod was created after the Broker got its address, requests were %v", cluster.requests)
	}
	mustMatch(t, envValue(podContainer(t, pod, commandContainer), busAddressVariable), testBusAddress)
}

// An install that set MEDIA_BUS_ADDRESS for a broker of its own would
// lose that broker without a word after an upgrade, so the operator
// refuses to start while the variable is set.
func TestTheOperatorRefusesTheOldBusAddressSetting(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		want      string
	}{
		{
			name:      "MEDIA_BUS_ADDRESS beside MEDIA_BROKER",
			variables: map[string]string{"MEDIA_BROKER": "liken-system/bus", "MEDIA_BUS_ADDRESS": "mosquitto.home.svc:1883"},
			want: `MEDIA_BUS_ADDRESS is "mosquitto.home.svc:1883", but media-operator takes the bus address from the Broker that MEDIA_BROKER names, such as liken-system/bus. ` +
				"Remove MEDIA_BUS_ADDRESS from the media-operator Deployment. For a broker of your own, declare an external Broker and name it in MEDIA_BROKER",
		},
		{
			name:      "an empty MEDIA_BUS_ADDRESS",
			variables: map[string]string{"MEDIA_BROKER": "liken-system/bus", "MEDIA_BUS_ADDRESS": ""},
			want: `MEDIA_BUS_ADDRESS is "", but media-operator takes the bus address from the Broker that MEDIA_BROKER names, such as liken-system/bus. ` +
				"Remove MEDIA_BUS_ADDRESS from the media-operator Deployment. For a broker of your own, declare an external Broker and name it in MEDIA_BROKER",
		},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			_, err := readBrokerSetting(lookupIn(each.variables))

			mustFail(t, err)
			mustMatch(t, err.Error(), each.want)
		})
	}
}

func TestTheOperatorReadsMEDIA_BROKER(t *testing.T) {
	reference, err := readBrokerSetting(lookupIn(map[string]string{"MEDIA_BROKER": "media/bus"}))

	mustSucceed(t, err)
	mustMatch(t, reference, brokerReference{namespace: "media", name: "bus"})
}

// lookupIn answers os.LookupEnv from a map.
func lookupIn(variables map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, found := variables[name]
		return value, found
	}
}
