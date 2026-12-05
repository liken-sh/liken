package main

// The writes of a managed Broker's objects. The operator creates an
// object that its watch does not have, and applies an object whose
// applied annotation differs from the digest of what it would write now.
// So a pass that finds every object current sends no request.
//
// An object of the same name that the operator did not create stays as
// it is: the create gets 409, a read shows that the object has no owner
// reference to the Broker, and the Broker reports NameInUse.
//
// Every field of an object must belong to the operator's Apply entry
// in managedFields. A server-side apply removes a field that the
// applier no longer sends only when no other manager owns the field.
// A create is an Update in managedFields, so the manager of the create
// keeps each field that it set. When a version of the operator stops
// sending a field, such as a probe's tcpSocket that exec replaces, the
// field then stays, and the API server can refuse the merged object.
// So moveToApply moves the fields of the Update entries to the Apply
// entry, after each create and before each apply. It uses csaupgrade,
// which kubectl apply --server-side also uses to take over the fields
// of a client-side apply.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/util/csaupgrade"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// fieldManager names the operator in each object's managedFields.
const fieldManager = "mqtt-operator"

// updateManagers are the managers whose Update entries own fields that
// the operator applies: its own create, and the create of an operator
// that named no field manager, which the API server records under the
// client's User-Agent.
var updateManagers = sets.New(fieldManager, "Go-http-client")

// moveToApply moves the fields of the Update entries of updateManagers
// into the operator's Apply entry, and reports whether the object's
// fields are the Apply entry's now. It sends no request when the object
// has no such entry. The patch also replaces the resourceVersion, so
// the API server refuses it with 409 when meta is not the stored
// version, such as when the store has not yet received the object's
// last write. moveToApply then reports false with no error, because
// the watch delivers the newer version and wakes the next pass, which
// moves the fields from that version.
func moveToApply(client *apiclient.Client, path string, meta metav1.ObjectMeta) (bool, error) {
	patch, err := csaupgrade.UpgradeManagedFieldsPatch(&metav1.PartialObjectMetadata{ObjectMeta: meta}, updateManagers, fieldManager)
	if err != nil || patch == nil {
		return err == nil, err
	}
	err = client.Request(http.MethodPatch, path+"?fieldManager="+fieldManager, "application/json-patch+json", patch, nil)
	if errors.Is(err, apiclient.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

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
	statefulSets    = ownedKind{kind: "StatefulSet", resource: schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}}
	// The watch of Secrets selects every Secret with the label
	// mqtt.liken.sh/broker: the Secret <broker>-bridges that the
	// operator writes, and each credentials Secret of an external
	// Broker, which the operator uses only with that label.
	secrets = ownedKind{kind: "Secret", resource: secretsResource, suffix: "-bridges", selector: brokerLabel}
)

// ownedKinds is every kind that the operator writes, in the order the
// operator writes them: the StatefulSet last, so its pod finds its
// ServiceAccount, its RoleBinding, its ConfigMap, and its Secret.
var ownedKinds = []ownedKind{serviceAccounts, roleBindings, configMaps, services, secrets, statefulSets}

// earlierKinds are the kinds that an earlier release wrote for a managed
// Broker, and that the operator now deletes before it writes the kind
// that replaces them. An earlier release ran each broker as a
// Deployment. The operator watches these kinds too, so that it creates
// the StatefulSet only after the Deployment and its pod are gone.
var earlierKinds = []ownedKind{deployments}

// watchedKinds is every kind whose objects of a managed Broker the
// operator watches.
var watchedKinds = append(slices.Clone(ownedKinds), earlierKinds...)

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
// The pod template, the claim templates, and the status are a
// StatefulSet's or a Deployment's, and other kinds have none.
type ownedObject struct {
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations,omitempty"`
			} `json:"metadata"`
		} `json:"template"`
		VolumeClaimTemplates []corev1.PersistentVolumeClaim `json:"volumeClaimTemplates,omitempty"`
	} `json:"spec,omitzero"`
	Status struct {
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
	path := collection + "/" + name
	if stored == nil {
		// The create, unlike an apply, fails on an object that exists,
		// so the operator never changes an object of the same name that
		// another writer created between a read and the write.
		var created ownedObject
		err = client.RequestJSON(http.MethodPost, collection+"?fieldManager="+fieldManager, body, &created)
		if err == nil {
			_, err = moveToApply(client, path, created.ObjectMeta)
			return wrapApply(kind, name, err)
		}
		if !errors.Is(err, apiclient.ErrConflict) {
			return wrapApply(kind, name, err)
		}
		// The store can lag behind the operator's own create, so a 409
		// is the operator's object as often as another's. A read tells
		// them apart.
		stored, err = apiclient.Get[ownedObject](client, path)
		if err != nil {
			return wrapApply(kind, name, err)
		}
	}
	if !stored.ownedBy(b) {
		return wrapApply(kind, name, errNameInUse)
	}
	if moved, err := moveToApply(client, path, stored.ObjectMeta); !moved || err != nil {
		return wrapApply(kind, name, err)
	}
	if stored.Annotations[appliedAnnotation] == digest {
		return nil
	}
	path += "?fieldManager=" + fieldManager + "&force=true"
	return wrapApply(kind, name, client.Request(http.MethodPatch, path, "application/apply-patch+yaml", body, nil))
}

func wrapApply(kind ownedKind, name string, err error) error {
	if err == nil {
		return nil
	}
	return &applyError{kind: kind.kind, name: name, err: err}
}

// removeFirst deletes the object of a managed Broker's pod that the
// operator replaces, a Deployment of an earlier release or a StatefulSet
// whose claim templates changed. With the propagation policy Foreground,
// the API server keeps the object, with a deletionTimestamp, until the
// garbage collector has deleted its pod, and a pod is gone from the API
// server only after the kubelet has stopped its containers. So when the
// watch reports the object gone, the old Mosquitto has stopped, and the
// operator creates the StatefulSet.
func removeFirst(client *apiclient.Client, kind ownedKind, stored *ownedObject) error {
	path := kind.collectionPath(stored.Namespace) + "/" + stored.Name + "?propagationPolicy=Foreground"
	err := client.RequestJSON(http.MethodDelete, path, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return wrapApply(kind, stored.Name, err)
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
