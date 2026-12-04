package main

// The ServiceAccount of the operator's MQTT clients in one namespace
// (mqtt-operator plan 03). The signer mqtt.liken.sh/client issues a
// certificate only to a pod whose ServiceAccount may use the signer, and
// the ClusterRole mqtt-client grants that. So before the operator creates
// a pod that connects to an mqtts:// broker in a namespace, it creates
// the ServiceAccount library-client there, and a RoleBinding of the same
// name to mqtt-client. The certificate then names the component, as in
// system:serviceaccount:house:library-client.
//
// An object of the same name that the operator did not create is left
// alone, because it can be a person's, and the pods of that namespace
// wait with the reason NameInUse.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// The name of the ServiceAccount and of its RoleBinding, and the label
// that marks each as the operator's.
const (
	clientAccountName       = "library-client"
	clientAccountLabelValue = "library-client"
	clientAccountSelector   = scannerLabelKey + "=" + clientAccountLabelValue
)

// The ClusterRole that grants use of the signer, from mqtt-operator's
// deploy base. The operator's own ClusterRole may bind this role and no
// other.
const mqttClientRole = "mqtt-client"

const rbacAPIVersion = "rbac.authorization.k8s.io/v1"

// ServiceAccount is the part of a ServiceAccount that the operator
// writes. A pod of the account mounts no token, because a pod
// certificate needs none.
type ServiceAccount struct {
	APIVersion                   string     `json:"apiVersion,omitempty"`
	Kind                         string     `json:"kind,omitempty"`
	Metadata                     ObjectMeta `json:"metadata"`
	AutomountServiceAccountToken *bool      `json:"automountServiceAccountToken,omitempty"`
}

// RoleBinding is the part of a RoleBinding that the operator writes.
type RoleBinding struct {
	APIVersion string        `json:"apiVersion,omitempty"`
	Kind       string        `json:"kind,omitempty"`
	Metadata   ObjectMeta    `json:"metadata"`
	RoleRef    RoleRef       `json:"roleRef"`
	Subjects   []RoleSubject `json:"subjects,omitempty"`
}

type RoleRef struct {
	APIGroup string `json:"apiGroup"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
}

type RoleSubject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
}

func serviceAccountsPath(namespace string) string {
	return corePrefix + namespace + "/serviceaccounts"
}

func roleBindingsPath(namespace string) string {
	return "/apis/" + rbacAPIVersion + "/namespaces/" + namespace + "/rolebindings"
}

// The two objects of one namespace, as the operator creates them.
func clientServiceAccount(namespace string) *ServiceAccount {
	noToken := false
	return &ServiceAccount{APIVersion: "v1", Kind: "ServiceAccount",
		Metadata: ObjectMeta{Name: clientAccountName, Namespace: namespace,
			Labels: map[string]string{scannerLabelKey: clientAccountLabelValue}},
		AutomountServiceAccountToken: &noToken}
}

func clientRoleBinding(namespace string) *RoleBinding {
	return &RoleBinding{APIVersion: rbacAPIVersion, Kind: "RoleBinding",
		Metadata: ObjectMeta{Name: clientAccountName, Namespace: namespace,
			Labels: map[string]string{scannerLabelKey: clientAccountLabelValue}},
		RoleRef:  RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: mqttClientRole},
		Subjects: []RoleSubject{{Kind: "ServiceAccount", Name: clientAccountName, Namespace: namespace}}}
}

// standClientAccount creates the ServiceAccount and the RoleBinding of a
// namespace where either is missing. It answers a blocker with the reason
// NameInUse when an object of the name is not the operator's. The answer
// of a namespace is kept for the rest of the pass, so the pass reads the
// two objects once in each namespace.
func (o *operator) standClientAccount(ctx context.Context, namespace string) (blocker, error) {
	if verdict, done := o.clientAccounts[namespace]; done {
		return verdict, nil
	}
	verdict, err := o.standClientObjects(ctx, namespace)
	if err != nil {
		// A refused create, or a read that failed, holds the namespace's
		// client pods for this pass, and the next pass tries again.
		fmt.Fprintf(os.Stderr, "standing the ServiceAccount and the RoleBinding %s in %s: %v\n",
			clientAccountName, namespace, err)
		verdict = blocker{reason: reasonServiceAccountNotCreated, message: fmt.Sprintf(
			"creating the ServiceAccount and the RoleBinding %s in %s: %v, so the operator creates no pod that connects to the broker there",
			clientAccountName, namespace, err)}
	}
	if o.clientAccounts == nil {
		o.clientAccounts = map[string]blocker{}
	}
	o.clientAccounts[namespace] = verdict
	return verdict, nil
}

func (o *operator) standClientObjects(ctx context.Context, namespace string) (blocker, error) {
	account, err := o.watched.readServiceAccount(ctx, namespace, clientAccountName)
	if errors.Is(err, apiclient.ErrNotFound) {
		account, err = createOrRead(ctx, o.client, serviceAccountsPath(namespace), clientServiceAccount(namespace))
	}
	if err != nil {
		return blocker{}, fmt.Errorf("standing the ServiceAccount %s: %w", clientAccountName, err)
	}
	if !ownedClientObject(account.Metadata) {
		return nameInUse("ServiceAccount", namespace), nil
	}
	binding, err := o.watched.readRoleBinding(ctx, namespace, clientAccountName)
	if errors.Is(err, apiclient.ErrNotFound) {
		binding, err = createOrRead(ctx, o.client, roleBindingsPath(namespace), clientRoleBinding(namespace))
	}
	if err != nil {
		return blocker{}, fmt.Errorf("standing the RoleBinding %s: %w", clientAccountName, err)
	}
	if !ownedClientObject(binding.Metadata) {
		return nameInUse("RoleBinding", namespace), nil
	}
	return blocker{}, nil
}

// createOrRead creates the object, and reads the object of the same name
// when one exists already. The watch selects the operator's label, so an
// object without it is found only here.
func createOrRead[T any](ctx context.Context, c *apiclient.Client, collection string, object *T) (*T, error) {
	body, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	created := new(T)
	err = c.WithContext(ctx).RequestJSON(http.MethodPost, collection, body, created)
	if errors.Is(err, apiclient.ErrConflict) {
		return apiclient.Get[T](c.WithContext(ctx), collection+"/"+clientAccountName)
	}
	if err != nil {
		return nil, err
	}
	return created, nil
}

func ownedClientObject(metadata ObjectMeta) bool {
	return metadata.Labels[scannerLabelKey] == clientAccountLabelValue
}

// The reason of a pod that waits because the API server refused the create
// of the ServiceAccount or the RoleBinding, or a read of them failed.
const reasonServiceAccountNotCreated = "ServiceAccountNotCreated"

// The reason of a pod that waits because a person's object has the name
// of the operator's ServiceAccount or RoleBinding.
const reasonNameInUse = "NameInUse"

func nameInUse(kind, namespace string) blocker {
	return blocker{reason: reasonNameInUse, message: fmt.Sprintf(
		"the %s %s in %s was not created by library-operator, so the operator creates no pod that connects to the broker there",
		kind, clientAccountName, namespace)}
}
