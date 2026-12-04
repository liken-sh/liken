package mqtt

import (
	"encoding/json"
	"testing"
)

// A client decodes the status that mqtt-operator writes, with the
// fields that it does not read left out.
func TestAClientReadsTheAddressAndTheTrustOfABroker(t *testing.T) {
	body := `{"apiVersion":"mqtt.liken.sh/v1alpha1","kind":"Broker",
		"metadata":{"name":"bus","namespace":"liken-system"},
		"spec":{"port":8883},
		"status":{"address":"mqtts://bus.liken-system.svc:8883",
			"plaintextAddress":"mqtt://bus.liken-system.svc:1883",
			"trustBundle":{"signerName":"mqtt.liken.sh/client",
				"labelSelector":{"matchLabels":{"mqtt.liken.sh/client-ca":"true"}}}}}`
	var broker Broker
	if err := json.Unmarshal([]byte(body), &broker); err != nil {
		t.Fatalf("decoding the Broker: %v", err)
	}
	if broker.Status.Address != "mqtts://bus.liken-system.svc:8883" {
		t.Errorf("status.address is %q, want the mqtts:// URL", broker.Status.Address)
	}
	trust := broker.Status.TrustBundle
	if trust == nil || trust.SignerName != SignerName || trust.LabelSelector.MatchLabels["mqtt.liken.sh/client-ca"] != "true" {
		t.Errorf("status.trustBundle is %+v, want the signer and its label", trust)
	}
}
