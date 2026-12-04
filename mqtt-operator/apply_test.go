package main

// The owner of each field of the objects that the operator writes. A
// server-side apply removes a field that the operator stops sending
// only when no other manager owns the field, so every field of an
// object must belong to the operator's Apply entry.

import (
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// managersOf answers the manager and the operation of each entry of an
// object's managedFields.
func managersOf(t *testing.T, w *world, resource, namespace, name string) []string {
	t.Helper()
	var object metav1.PartialObjectMetadata
	if !w.api.stored(t, resource, namespace, name, &object) {
		t.Fatalf("the operator wrote no %s named %s", resource, name)
	}
	var managers []string
	for _, entry := range object.ManagedFields {
		managers = append(managers, entry.Manager+" "+string(entry.Operation))
	}
	return managers
}

func TestEachFieldOfACreatedObjectBelongsToTheOperatorsApply(t *testing.T) {
	cases := []struct {
		resource, namespace, name string
	}{
		{serviceAccountsStore, "media", "bus"},
		{roleBindingsStore, "media", "bus"},
		{configMapsStore, "media", "bus"},
		{servicesStore, "media", "bus"},
		{secretsStore, "media", "bus-bridges"},
		{deploymentsStore, "media", "bus"},
		{bundlesStore, "", houseBundleName},
	}
	for _, c := range cases {
		t.Run(c.resource, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.putCAConfigMap(newTestCA(t))
				w.putBroker(managedBroker("bus"))
				w.putBroker(tlsBroker("house"))
				w.waitForIdle()
				got := managersOf(t, w, c.resource, c.namespace, c.name)
				if len(got) != 1 || got[0] != fieldManager+" Apply" {
					t.Errorf("the managers of the fields are %q, want %q alone", got, fieldManager+" Apply")
				}
			})
		})
	}
}

// writeAsAnEarlierRelease writes the object as each earlier release
// did: a create with no field manager, which the API server records
// under the client's User-Agent, Go-http-client, and then a
// server-side apply as the operator.
func writeAsAnEarlierRelease(t *testing.T, w *world, collection string, object any) {
	t.Helper()
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithContext(t.Context())
	body, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("encoding the object: %v", err)
	}
	if err := client.RequestJSON(http.MethodPost, collection, body, nil); err != nil {
		t.Fatalf("creating the object: %v", err)
	}
	var meta struct {
		metav1.ObjectMeta `json:"metadata"`
	}
	_ = json.Unmarshal(body, &meta)
	path := collection + "/" + meta.Name + "?fieldManager=" + fieldManager + "&force=true"
	if err := client.Request(http.MethodPatch, path, "application/apply-patch+yaml", body, nil); err != nil {
		t.Fatalf("applying the object: %v", err)
	}
}

// A Deployment that an earlier release created probed Mosquitto's port
// with tcpSocket, and the current probe is exec. Unless the operator
// owns tcpSocket alone, its apply leaves tcpSocket in place, and the API
// server refuses a probe with two handlers.
func TestABrokersDeploymentFromAnEarlierReleaseTakesTheCurrentProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.stop()
		var deployment appsv1.Deployment
		w.api.stored(t, deploymentsStore, "media", "bus", &deployment)
		w.api.remove(deploymentsStore, "media", "bus")
		deployment.ObjectMeta = metav1.ObjectMeta{Name: "bus", Namespace: "media", Labels: deployment.Labels,
			OwnerReferences: deployment.OwnerReferences, Annotations: map[string]string{appliedAnnotation: "an earlier release"}}
		deployment.Status = appsv1.DeploymentStatus{}
		deployment.Spec.Template.Spec.Containers[0].ReadinessProbe.ProbeHandler = corev1.ProbeHandler{
			TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(deployment.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort)}}
		writeAsAnEarlierRelease(t, w, deployments.collectionPath("media"), deployment)

		w.start(t)
		// A change to another kind wakes a pass over every Broker, so
		// the test does not depend on when the first pass of the new
		// copy of the operator runs.
		w.api.put(configMapsStore, corev1.ConfigMap{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}, ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "media",
			Labels: map[string]string{managedByLabel: managedByValue}}})
		w.waitForIdle()

		var healed appsv1.Deployment
		w.api.stored(t, deploymentsStore, "media", "bus", &healed)
		if probe := healed.Spec.Template.Spec.Containers[0].ReadinessProbe; probe.TCPSocket != nil || probe.Exec == nil {
			t.Errorf("the readiness probe is %+v, want exec alone", probe.ProbeHandler)
		}
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Reason == reasonWriteRefused {
			t.Errorf("Available is %s %s %q, want the Deployment written", c.Status, c.Reason, c.Message)
		}
		if got := managersOf(t, w, deploymentsStore, "media", "bus"); len(got) != 1 || got[0] != fieldManager+" Apply" {
			t.Errorf("the managers of the fields are %q, want %q alone", got, fieldManager+" Apply")
		}
	})
}
