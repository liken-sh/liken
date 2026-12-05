package main

// The names of Brokers and Bridges. The operator names other objects
// and the keys of a Secret after them, and the API server has stricter
// rules for those than for the name of a custom resource, which can be
// any DNS subdomain of up to 253 characters. So each CRD refuses a name
// that the operator could not use, and these tests compare the CRD's
// answer with the API server's rules for what the operator writes.

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// brokerObjectNamed is a Broker as kubectl sends it, with the name and
// the spec given.
func brokerObjectNamed(name string, spec map[string]any) map[string]any {
	object := brokerObject(spec)
	object["metadata"].(map[string]any)["name"] = name
	return object
}

// nameRefusals answers what the API server refuses in the names and
// the labels of a managed Broker's objects. Kubernetes 1.37 accepts a
// DNS-1123 label as the name of a Service (KEP-5311), and liken runs
// 1.37.
func nameRefusals(objects brokerObjects) []string {
	refusals := validation.IsDNS1123Label(objects.service.Name)
	metas := []metav1.ObjectMeta{objects.serviceAccount.ObjectMeta, objects.roleBinding.ObjectMeta, objects.configMap.ObjectMeta,
		objects.service.ObjectMeta, objects.bridges.ObjectMeta, objects.statefulSet.ObjectMeta, objects.statefulSet.Spec.Template.ObjectMeta}
	for _, meta := range metas {
		if meta.Name != "" {
			refusals = append(refusals, validation.IsDNS1123Subdomain(meta.Name)...)
		}
		for key, value := range meta.Labels {
			for _, refusal := range validation.IsValidLabelValue(value) {
				refusals = append(refusals, "label "+key+": "+refusal)
			}
		}
	}
	return refusals
}

// The CRD admits the name of a managed Broker exactly when the API
// server accepts every object that the operator names after it. A
// Broker whose objects the API server refuses would report
// WriteRefused on every pass.
func TestEachObjectOfAManagedBrokerHasANameTheAPIServerAccepts(t *testing.T) {
	cases := []struct {
		description string
		name        string
	}{
		{"a name of letters", "bus"},
		{"a name that starts with a digit", "1bus"},
		{"a name with a dot", "mqtt.example"},
		{"a name of 63 characters", strings.Repeat("b", 63)},
		{"a name of 64 characters", strings.Repeat("b", 64)},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			_, errs := admit(t, brokerObjectNamed(c.name, map[string]any{}))
			b := managedBroker(c.name)
			objects, err := renderBroker(&b, testSettings(), nil, nil)
			if err != nil {
				t.Fatalf("rendering the Broker %q: %v", c.name, err)
			}
			refusals := nameRefusals(objects)
			if admitted, accepted := len(errs) == 0, len(refusals) == 0; admitted != accepted {
				t.Errorf("the CRD returns the errors %v for the Broker %q, and the API server refuses %v in its objects; want both to accept or both to refuse",
					errs, c.name, refusals)
			}
		})
	}
}

// An external Broker has no Service, so its name can have a dot, as a
// host name does. Its ClusterTrustBundle has the label
// mqtt.liken.sh/broker, so its name has at most 63 characters too.
func TestTheCRDAcceptsADotOnlyInTheNameOfAnExternalBroker(t *testing.T) {
	external := map[string]any{"external": map[string]any{"address": "mqtts://mqtt.example:8883"}}
	cases := []struct {
		description string
		name        string
		spec        map[string]any
		wantErr     bool
	}{
		{"an external Broker with a dot", "mqtt.example", external, false},
		{"an external Broker of 64 characters", strings.Repeat("b", 64), external, true},
		{"a managed Broker with a dot", "mqtt.example", map[string]any{}, true},
		{"a Broker with no spec and a dot", "mqtt.example", nil, true},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			_, errs := admit(t, brokerObjectNamed(c.name, c.spec))
			if got := len(errs) > 0; got != c.wantErr {
				t.Errorf("the API server returned the errors %v for the Broker %q, want errors: %v", errs, c.name, c.wantErr)
			}
		})
	}
}

// secretKeyRefusals answers what the API server refuses in the keys of
// the Secret <broker>-bridges.
func secretKeyRefusals(files map[string][]byte) []string {
	var refusals []string
	for key := range files {
		refusals = append(refusals, validation.IsConfigMapKey(key)...)
	}
	return refusals
}

// The operator writes the files of every Bridge of a local Broker into
// one Secret, so a key that the API server refuses would stop the
// files of each of them. The CRD refuses a name that would make such a
// key, and the operator refuses it too, for a Bridge that was stored
// before the CRD had the rule.
func TestEachKeyOfABridgeIsOneTheAPIServerAccepts(t *testing.T) {
	cases := []struct {
		description string
		name        string
		wantAccept  bool
	}{
		{"a name of 246 characters", strings.Repeat("b", 246), true},
		{"a name of 247 characters", strings.Repeat("b", 247), false},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			object := bridgeObject(map[string]any{"pattern": "#"})
			object["metadata"].(map[string]any)["name"] = c.name
			if _, errs := admitTo(t, bridgeCRD, object); (len(errs) == 0) != c.wantAccept {
				t.Errorf("the CRD returns the errors %v for a Bridge name of %d characters, want it accepted: %v", errs, len(c.name), c.wantAccept)
			}
			b := bridge{Spec: bridgeSpec{Topics: []bridgeTopic{{Pattern: "#"}}}}
			b.Name, b.Namespace = c.name, "media"
			rendered, err := renderBridge(&b, remoteEnd{address: "mqtts://broker.example:8883", caPEM: []byte(newTestCA(t).pem)}, "local-id", writtenConnection{})
			if (err == nil) != c.wantAccept {
				t.Errorf("the operator returns the error %v for a Bridge name of %d characters, want it written: %v", err, len(c.name), c.wantAccept)
			}
			if refusals := secretKeyRefusals(rendered.files); len(refusals) > 0 {
				t.Errorf("the operator wrote keys that the API server refuses: %v", refusals)
			}
		})
	}
}
