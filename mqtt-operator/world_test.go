package main

// The environment that tests run the operator in: the fake API server,
// the fake MQTT brokers that external Brokers name, and the operator's
// loop with its signer. Every connection is in memory, so a test runs
// in a synctest bubble and a wait takes no real time.

import (
	"context"
	"io"
	"net"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The resources as the fake API server names them.
const (
	brokersStore         = "mqtt.liken.sh/v1alpha1/brokers"
	serviceAccountsStore = "v1/serviceaccounts"
	roleBindingsStore    = "rbac.authorization.k8s.io/v1/rolebindings"
	configMapsStore      = "v1/configmaps"
	servicesStore        = "v1/services"
	deploymentsStore     = "apps/v1/deployments"
	statefulSetsStore    = "apps/v1/statefulsets"
	requestsStore        = "certificates.k8s.io/v1/podcertificaterequests"
	bundlesStore         = "certificates.k8s.io/v1/clustertrustbundles"
	secretsStore         = "v1/secrets"
	podsStore            = "v1/pods"
)

const (
	operatorNamespace = "liken-system"
	mosquittoImage    = "registry.example/mosquitto:test"
)

// pipeNetwork gives each dial one end of a net.Pipe, with the fake
// broker of the address on the other end. An address with no broker
// refuses the connection, the way a closed port does.
type pipeNetwork struct {
	mu      sync.Mutex
	brokers map[string]func(net.Conn)
	dials   map[string]int
	// unanswered counts the next dials to each address that get no
	// answer, as a SYN to the address of a deleted pod gets none. Such
	// a dial returns only when its context ends.
	unanswered map[string]int
}

func (n *pipeNetwork) listen(address string, serve func(net.Conn)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.brokers[address] = serve
}

// answerNone makes the next dial to the address get no answer.
func (n *pipeNetwork) answerNone(address string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.unanswered[address]++
}

func (n *pipeNetwork) dial(ctx context.Context, network, address string) (net.Conn, error) {
	n.mu.Lock()
	serve, found := n.brokers[address]
	n.dials[address]++
	unanswered := n.unanswered[address] > 0
	if unanswered {
		n.unanswered[address]--
	}
	n.mu.Unlock()
	if unanswered {
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Net: network, Err: ctx.Err()}
	}
	if !found {
		return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
	}
	client, server := net.Pipe()
	go serve(server)
	return client, nil
}

func (n *pipeNetwork) dialCount(address string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.dials[address]
}

// world is one running operator and the fakes it talks to.
type world struct {
	api *fakeAPI
	log *apiservertest.Log
	// passes has the lines of the operator's own log.
	passes   apiservertest.Log
	network  *pipeNetwork
	settings settings
	cancel   context.CancelFunc
	done     chan struct{}
}

func testSettings() settings {
	return settings{certificates: defaultCertificateSettings(), mosquittoImage: mosquittoImage}
}

// startWorld runs the operator until the test ends. The caller must be
// in a synctest bubble.
func startWorld(t *testing.T) *world {
	w := newWorld(t)
	w.start(t)
	return w
}

// newWorld builds the fakes and the settings, and starts no operator, so
// a test can change the settings before it calls start.
func newWorld(t *testing.T) *world {
	return &world{api: startFakeAPI(t), network: &pipeNetwork{brokers: map[string]func(net.Conn){}, dials: map[string]int{}, unanswered: map[string]int{}},
		settings: testSettings()}
}

// start runs a new copy of the operator against the world's fakes, with
// the world's settings.
func (w *world) start(t *testing.T) {
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(t.Context())
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("building the dynamic client: %v", err)
	}
	recorder := events.New(t.Context(), client, component, events.Options{Log: io.Discard})
	o := &operator{client: client, recorder: recorder, settings: w.settings, log: &w.passes, namespace: operatorNamespace,
		connector: newConnector(client, w.network.dial, nil)}
	logged, log := apiservertest.CaptureLog(t)
	w.log = log
	ctx, cancel := context.WithCancel(logged)
	w.cancel, w.done = cancel, make(chan struct{})
	done := w.done
	go func() {
		defer close(done)
		o.run(ctx, watcher)
	}()
	t.Cleanup(func() { cancel(); <-done })
	w.waitForIdle()
}

// authority reads the CAs from the CA's Secret, as a replica of the
// operator that does not lead reads them.
func (w *world) authority(t *testing.T) *podcertificates.Authority {
	t.Helper()
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(t.Context())
	authority, err := podcertificates.ReadAuthority(t.Context(), client, operatorNamespace, caSecretName,
		w.settings.certificates.LeafLifetime)
	if err != nil {
		t.Fatalf("reading the CA from the Secret %s: %v", caSecretName, err)
	}
	return authority
}

// stop ends the running copy of the operator and waits for it.
func (w *world) stop() {
	w.cancel()
	<-w.done
}

// waitForIdle advances the fake clock by one second, then waits until
// the operator is idle.
func (w *world) waitForIdle() {
	time.Sleep(time.Second)
	synctest.Wait()
}

func (w *world) putBroker(b broker) {
	b.APIVersion, b.Kind = brokerAPIVersion, brokerKind
	if b.Namespace == "" {
		b.Namespace = "media"
	}
	w.api.put(brokersStore, b)
}

func (w *world) broker(t *testing.T, namespace, name string) broker {
	t.Helper()
	var out broker
	if !w.api.stored(t, brokersStore, namespace, name, &out) {
		t.Fatalf("the Broker %s/%s is not stored", namespace, name)
	}
	return out
}

func managedBroker(name string) broker {
	return broker{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "media"}}
}

func externalBrokerAt(name, address string) broker {
	b := managedBroker(name)
	b.Spec.External = &externalBroker{Address: address}
	return b
}

// conditionOf answers a condition of the Broker, and fails the test when
// it has none.
func conditionOf(t *testing.T, b broker, conditionType string) condition {
	t.Helper()
	for _, c := range b.Status.Conditions {
		if c.Type == conditionType {
			return c
		}
	}
	t.Fatalf("the Broker %s has no %s condition; its conditions are %+v", b.Name, conditionType, b.Status.Conditions)
	return condition{}
}
