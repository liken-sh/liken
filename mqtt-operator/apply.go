package main

// The writes of a managed Broker's objects. The operator creates an
// object that its watch does not have, and applies an object whose
// applied annotation differs from the digest of what it would write now.
// So a pass that finds every object current sends no request.
//
// An object of the same name that the operator did not create stays as
// it is: the create gets 409, a read shows that the object has no owner
// reference to the Broker, and the Broker reports NameInUse.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// fieldManager names the operator in each object's managedFields.
const fieldManager = "mqtt-operator"

// ownedKind is one kind of object that the operator creates for a
// managed Broker.
type ownedKind struct {
	kind     string
	resource schema.GroupVersionResource
	// suffix follows the Broker's name in the object's name.
	suffix string
	// selector is the label selector of the kind's watch. Empty selects
	// the objects that the operator created, by managedByLabel.
	selector string
}

var (
	serviceAccounts = ownedKind{kind: "ServiceAccount", resource: schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}}
	roleBindings    = ownedKind{kind: "RoleBinding", resource: schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"}}
	configMaps      = ownedKind{kind: "ConfigMap", resource: schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}}
	services        = ownedKind{kind: "Service", resource: schema.GroupVersionResource{Version: "v1", Resource: "services"}}
	deployments     = ownedKind{kind: "Deployment", resource: schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}}
	// The watch of Secrets selects every Secret with the label
	// mqtt.liken.sh/broker: the Secret <broker>-bridges that the
	// operator writes, and each credentials Secret of an external
	// Broker, which the operator uses only with that label.
	secrets = ownedKind{kind: "Secret", resource: secretsResource, suffix: "-bridges", selector: brokerLabel}
)

// ownedKinds is every kind, in the order the operator writes them: the
// Deployment last, so its pod finds its ServiceAccount, its RoleBinding,
// its ConfigMap, and its Secret.
var ownedKinds = []ownedKind{serviceAccounts, roleBindings, configMaps, services, secrets, deployments}

// name is the name of the kind's object for the Broker.
func (k ownedKind) name(b *broker) string { return b.Name + k.suffix }

// labelSelector is the label selector of the kind's watch.
func (k ownedKind) labelSelector() string {
	if k.selector != "" {
		return k.selector
	}
	return managedByLabel + "=" + managedByValue
}

// collectionPath is the path of the kind's objects in a namespace.
func (k ownedKind) collectionPath(namespace string) string {
	prefix := "/api/" + k.resource.Version
	if k.resource.Group != "" {
		prefix = "/apis/" + k.resource.Group + "/" + k.resource.Version
	}
	return prefix + "/namespaces/" + namespace + "/" + k.resource.Resource
}

// ownedObject is the part of a stored object that the operator reads.
// The status is a Deployment's, and other kinds have none.
type ownedObject struct {
	metav1.ObjectMeta `json:"metadata"`
	Status            struct {
		ObservedGeneration int64 `json:"observedGeneration,omitempty"`
		AvailableReplicas  int32 `json:"availableReplicas,omitempty"`
	} `json:"status,omitzero"`
}

func (o *ownedObject) GetObjectMeta() informer.Meta { return &o.ObjectMeta }

// ownedBy reports whether the object has an owner reference to the
// Broker.
func (o *ownedObject) ownedBy(b *broker) bool {
	for _, owner := range o.OwnerReferences {
		if owner.Kind == brokerKind && owner.UID == b.UID {
			return true
		}
	}
	return false
}

// errNameInUse is the error of an object that the operator did not
// create and does not change.
var errNameInUse = errors.New("the name is in use")

// applyError is a write the API server refused for one object.
type applyError struct {
	kind string
	name string
	err  error
}

func (e *applyError) Error() string {
	return fmt.Sprintf("writing the %s %s: %v", e.kind, e.name, e.err)
}

func (e *applyError) Unwrap() error { return e.err }

// ensure writes one object of the Broker when the store does not have
// it at the digest of what the operator would write now. object is the
// object to write, with no applied annotation yet.
func ensure(client *apiclient.Client, kind ownedKind, stored *ownedObject, b *broker, object any, meta *metav1.ObjectMeta) error {
	digest := hashOf(object)
	if stored != nil && stored.Annotations[appliedAnnotation] == digest && stored.ownedBy(b) {
		return nil
	}
	if meta.Annotations == nil {
		meta.Annotations = map[string]string{}
	}
	meta.Annotations[appliedAnnotation] = digest
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	collection := kind.collectionPath(b.Namespace)
	name := meta.Name
	if stored == nil {
		err = client.RequestJSON(http.MethodPost, collection, body, nil)
		if !errors.Is(err, apiclient.ErrConflict) {
			return wrapApply(kind, name, err)
		}
		// The store can lag behind the operator's own create, so a 409
		// is the operator's object as often as another's. A read tells
		// them apart.
		current, err := apiclient.Get[ownedObject](client, collection+"/"+name)
		if err != nil {
			return wrapApply(kind, name, err)
		}
		if !current.ownedBy(b) {
			return wrapApply(kind, name, errNameInUse)
		}
	} else if !stored.ownedBy(b) {
		return wrapApply(kind, name, errNameInUse)
	}
	path := collection + "/" + name + "?fieldManager=" + fieldManager + "&force=true"
	return wrapApply(kind, name, client.Request(http.MethodPatch, path, "application/apply-patch+yaml", body, nil))
}

func wrapApply(kind ownedKind, name string, err error) error {
	if err == nil {
		return nil
	}
	return &applyError{kind: kind.kind, name: name, err: err}
}

// remove deletes one object that the operator created for a Broker that
// is now external.
func remove(client *apiclient.Client, kind ownedKind, stored *ownedObject) error {
	err := client.RequestJSON(http.MethodDelete, kind.collectionPath(stored.Namespace)+"/"+stored.Name, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return wrapApply(kind, stored.Name, err)
}
