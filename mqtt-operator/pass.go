package main

// A pass reads every Broker and every Bridge from the watches, writes
// the objects of each managed Broker that are not current, follows each
// external Broker with a connection, follows the state of the bridges
// in each managed Broker that has one, and writes each status that
// changed.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"

	appsv1 "k8s.io/api/apps/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The conditions of a Broker. A managed Broker has Available, and an
// external Broker has Reachable.
const (
	conditionAvailable = "Available"
	conditionReachable = "Reachable"
)

// The reasons of the Available condition.
const (
	reasonStatefulSetAvailable   = "StatefulSetAvailable"
	reasonStatefulSetUnavailable = "StatefulSetUnavailable"
	reasonPreviousPodStopping    = "PreviousPodStopping"
	reasonNameInUse              = "NameInUse"
	reasonSettingRefused         = "SettingRefused"
	reasonWriteRefused           = "WriteRefused"
)

// operator is the state of one elected copy: its client, its watches,
// and the connections to the external Brokers.
type operator struct {
	// ctx ends when the copy stops leading. Each connection to an
	// external Broker runs under it.
	ctx       context.Context
	client    *apiclient.Client
	recorder  *events.Recorder
	settings  settings
	connector *connector
	// states keeps the connection to each managed Broker that runs a
	// bridge, which reports the state of its bridges.
	states *stateConnector
	// configMaps watches the CA ConfigMap of each external Broker.
	configMaps *configMapWatches
	log        io.Writer

	brokers informer.Held
	bridges informer.Held
	owned   map[string]informer.View
	bundles informer.View
	// caBundles are the ClusterTrustBundles that the operator publishes
	// for the CAs of external Brokers (trustbundle.go).
	caBundles informer.View
	// namespace is the operator's own namespace, which has the CA's
	// Secret.
	namespace string
	// caSecret answers the CA's Secret from its watch.
	caSecret func() (*corev1.Secret, bool)
}

// pass brings every Broker to its spec once. It returns an error when a
// write failed, so the loop runs the pass again after a wait.
func (o *operator) pass() error {
	brokers := informer.CachedList[broker](o.brokers.View)
	o.configMaps.follow(o.ctx, namedConfigMaps(brokers))
	byKey := map[string]*broker{}
	for index := range brokers {
		if brokers[index].DeletionTimestamp == nil {
			byKey[brokers[index].Namespace+"/"+brokers[index].Name] = &brokers[index]
		}
	}
	bridges := informer.CachedList[bridge](o.bridges.View)
	plan := o.planBridges(byKey, bridges)
	trusted := o.trustedBundles()
	// A Secret that the pass cannot read is a failure of the pass, so the
	// loop runs the pass again after retryDelay.
	var signsErr error
	signs := sync.OnceValue(func() bool {
		signing, err := o.caSigns(trusted)
		signsErr = err
		return signing
	})
	var external []*broker
	// available names each managed Broker whose StatefulSet has an
	// available pod, for the connections to the local Brokers.
	available := map[string]bool{}
	var failures []error
	trusts, err := o.publishExternalCAs(byKey)
	if err != nil {
		failures = append(failures, err)
	}
	for index := range brokers {
		b := &brokers[index]
		if b.DeletionTimestamp != nil {
			continue
		}
		key := b.Namespace + "/" + b.Name
		var next brokerStatus
		if b.managed() {
			var err error
			next, err = o.runManaged(b, o.podTrust(b, trusted, signs), plan.files[key], !plan.incomplete[key])
			if err != nil {
				failures = append(failures, err)
			}
			c, _ := conditions.Find(next.Conditions, conditionAvailable)
			available[key] = c.Status == conditions.True
		} else {
			external = append(external, b)
			if err := o.removeManaged(b); err != nil {
				failures = append(failures, err)
			}
			next = o.externalStatus(b)
		}
		applyTrust(&next, b, trusts[key])
		if err := o.writeStatus(b, next); err != nil {
			failures = append(failures, fmt.Errorf("writing the status of the Broker %s/%s: %w", b.Namespace, b.Name, err))
		}
	}
	if signsErr != nil {
		failures = append(failures, fmt.Errorf("reading the CA's Secret %s: %w", caSecretName, signsErr))
	}
	o.connector.follow(o.ctx, external)
	o.states.follow(o.ctx, plan.locals, available)
	if err := o.writeBridgeStatuses(bridges, plan); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// trustedBundles is the names of the signer's ClusterTrustBundles, which
// each broker pod's template carries, so a change to the set of trusted
// CAs replaces the broker's pod.
func (o *operator) trustedBundles() []string {
	var names []string
	for _, bundle := range informer.CachedList[certificatesv1.ClusterTrustBundle](o.bundles) {
		if bundle.Spec.SignerName == signerName {
			names = append(names, bundle.Name)
		}
	}
	slices.Sort(names)
	return names
}

// caSigns reports whether a CA signs certificates now, from the watch
// of the CA's Secret. No CA signs while the Secret is absent or has no
// issuing CA. A deleted Secret takes the old CA's key with it, so the
// new CA signs only after it has waited out the bundle propagation. A
// Secret that does not decode signs nothing either, and caSigns answers
// the error.
//
// The Secret and the bundles come from two watches, and either one can
// be behind the other. The signer writes the Secret before it publishes
// a bundle. So a bundle of a CA that the cached Secret does not name
// means that the Secret's watch is behind, and caSigns answers false
// until it catches up, and the Secret's event wakes the pass.
func (o *operator) caSigns(trusted []string) (bool, error) {
	secret, found := o.caSecret()
	if !found {
		return false, nil
	}
	authority, err := podcertificates.AuthorityFromSecret(secret, o.settings.certificates.LeafLifetime)
	if errors.Is(err, podcertificates.ErrNoCA) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	named := map[string]bool{}
	for _, cert := range authority.Trusted {
		named[podcertificates.BundleName(signerName, cert.SerialNumber.Text(16))] = true
	}
	for _, name := range trusted {
		if !named[name] {
			return false, nil
		}
	}
	return true, nil
}

// podTrust answers the bundle names that the broker's pod template
// carries. A change to them replaces the broker's pod, and the new pod
// waits in ContainerCreating until the signer issues its certificate.
// So while no CA signs, a broker that has a StatefulSet keeps the names
// of its template, and its running pod keeps serving with the
// certificate that it has. The pod is replaced when a CA signs again,
// and the new pod gets its certificate at once. podTrust calls signs
// only when the names would change.
func (o *operator) podTrust(b *broker, trusted []string, signs func() bool) []string {
	statefulSet := o.stored(statefulSets, b.Namespace, b.Name)
	if statefulSet == nil || !statefulSet.ownedBy(b) {
		return trusted
	}
	held, found := statefulSet.Spec.Template.Metadata.Annotations[trustedAnnotation]
	if !found || held == strings.Join(trusted, ",") || signs() {
		return trusted
	}
	if held == "" {
		return nil
	}
	return strings.Split(held, ",")
}

// stored answers the object of a kind that the operator created with the
// Broker's name, from the watch of that kind.
func (o *operator) stored(kind ownedKind, namespace, name string) *ownedObject {
	object, found := informer.Cached[ownedObject](o.owned[kind.resource.Resource], namespace+"/"+name)
	if !found {
		return nil
	}
	return object
}

// runManaged writes the objects of a managed Broker that are not current
// and answers its status. bridges is the files of its Bridges, which it
// writes only when writeBridges is true.
//
// The status gets the Broker's addresses only after every write
// succeeded, because a client dials them, and before that the Service at
// the address can be another writer's or not exist. A pass that ends
// early keeps the addresses of the last pass, whose objects still serve,
// and a pass that finds another writer's object clears them.
func (o *operator) runManaged(b *broker, trusted []string, bridges map[string][]byte, writeBridges bool) (brokerStatus, error) {
	next := brokerStatus{
		ObservedGeneration: b.Generation,
		Address:            b.Status.Address,
		PlaintextAddress:   b.Status.PlaintextAddress,
		TrustBundle:        managedTrustBundle(),
		// A Broker that was external keeps no Reachable condition,
		// because the operator no longer connects to it.
		Conditions: slices.DeleteFunc(slices.Clone(b.Status.Conditions), func(c condition) bool { return c.Type == conditionReachable }),
	}
	available := condition{Type: conditionAvailable, ObservedGeneration: b.Generation}
	objects, err := renderBroker(b, o.settings, trusted, bridges)
	if err != nil {
		available.Status, available.Reason, available.Message = conditions.False, reasonSettingRefused, upperFirst(err.Error())
		conditions.Set(&next.Conditions, available)
		return next, nil
	}
	writes := []struct {
		kind   ownedKind
		object any
		meta   *metav1.ObjectMeta
	}{
		{serviceAccounts, objects.serviceAccount, &objects.serviceAccount.ObjectMeta},
		{roleBindings, objects.roleBinding, &objects.roleBinding.ObjectMeta},
		{configMaps, objects.configMap, &objects.configMap.ObjectMeta},
		{services, objects.service, &objects.service.ObjectMeta},
		{secrets, objects.bridges, &objects.bridges.ObjectMeta},
		{statefulSets, objects.statefulSet, &objects.statefulSet.ObjectMeta},
	}
	nameInUse := func(kind ownedKind, name string, err error) (brokerStatus, error) {
		available.Status, available.Reason = conditions.False, reasonNameInUse
		available.Message = fmt.Sprintf("The %s %s is in the namespace, and mqtt-operator did not create it; rename the Broker, or delete the %s",
			kind.kind, name, kind.kind)
		conditions.Set(&next.Conditions, available)
		next.Address, next.PlaintextAddress = "", ""
		// The watches select only the operator's own objects, so the
		// deletion of the other object posts no event. The error makes
		// the loop try the pass again after retryDelay, which is the
		// wait before a retry of the refused create.
		return next, err
	}
	// The operator checks every name before it creates an object, so a
	// Broker whose name is in use owns nothing. The ServiceAccount and
	// the RoleBinding come first, and a pod that runs as that
	// ServiceAccount gets a certificate with the DNS names of the
	// Broker's Service, which can then be another writer's Service.
	for _, write := range writes {
		if o.stored(write.kind, b.Namespace, write.meta.Name) != nil {
			continue
		}
		other, err := apiclient.Get[ownedObject](o.client, write.kind.collectionPath(b.Namespace)+"/"+write.meta.Name)
		switch {
		case errors.Is(err, apiclient.ErrNotFound):
		case err != nil:
			return next, wrapApply(write.kind, write.meta.Name, err)
		case !other.ownedBy(b):
			return nameInUse(write.kind, write.meta.Name, wrapApply(write.kind, write.meta.Name, errNameInUse))
		}
	}
	stopping, err := o.stopPreviousPod(b, objects.statefulSet)
	if err != nil {
		available.Status, available.Reason = conditions.False, reasonWriteRefused
		available.Message = "The API server refused the write: " + err.Error()
		conditions.Set(&next.Conditions, available)
		return next, err
	}
	for _, write := range writes {
		if write.kind == secrets && !writeBridges {
			continue
		}
		if write.kind == statefulSets && stopping != "" {
			continue
		}
		err := ensure(o.client, write.kind, o.stored(write.kind, b.Namespace, write.meta.Name), b, write.object, write.meta)
		var refused *applyError
		switch {
		case err == nil:
			continue
		case errors.Is(err, errNameInUse):
			return nameInUse(write.kind, write.meta.Name, err)
		case errors.As(err, &refused):
			available.Status, available.Reason = conditions.False, reasonWriteRefused
			available.Message = "The API server refused the write: " + err.Error()
			conditions.Set(&next.Conditions, available)
			return next, err
		default:
			return next, err
		}
	}
	next.Address, next.PlaintextAddress = brokerAddress(b, "mqtts", b.port()), ""
	if b.Spec.PlaintextPort != nil {
		next.PlaintextAddress = brokerAddress(b, "mqtt", *b.Spec.PlaintextPort)
	}
	statefulSet := o.stored(statefulSets, b.Namespace, b.Name)
	switch {
	case stopping != "":
		available.Status, available.Reason, available.Message = conditions.False, reasonPreviousPodStopping, stopping
	case statefulSet != nil && statefulSet.Status.AvailableReplicas > 0:
		available.Status, available.Reason = conditions.True, reasonStatefulSetAvailable
		available.Message = fmt.Sprintf("The broker pod of the StatefulSet %s is available at %s", b.Name, next.Address)
	default:
		available.Status, available.Reason = conditions.False, reasonStatefulSetUnavailable
		available.Message = fmt.Sprintf("The StatefulSet %s has no available broker pod yet", b.Name)
	}
	conditions.Set(&next.Conditions, available)
	return next, nil
}

// stopPreviousPod deletes the object of the Broker's pod that the
// operator replaces, and answers the message of the Available condition
// while that object and its pod exist, or "" when the StatefulSet can be
// written. The object is a Deployment of an earlier release, or a
// StatefulSet whose claim templates differ from rendered's, because the
// API server refuses a change of the claim templates. Two Mosquittos
// with the same bridges would take over each other's bridge sessions
// on the remote end, so the operator writes the StatefulSet only after
// the old pod has stopped (removeFirst).
func (o *operator) stopPreviousPod(b *broker, rendered *appsv1.StatefulSet) (string, error) {
	var kind ownedKind
	var message string
	if deployment := o.stored(deployments, b.Namespace, b.Name); deployment != nil && deployment.ownedBy(b) {
		kind, message = deployments, fmt.Sprintf("The operator is deleting the Deployment %s of an earlier release, and creates the StatefulSet %s when its pod has stopped", b.Name, b.Name)
	} else if statefulSet := o.stored(statefulSets, b.Namespace, b.Name); statefulSet != nil && statefulSet.ownedBy(b) &&
		(statefulSet.DeletionTimestamp != nil || !sameClaims(statefulSet.Spec.VolumeClaimTemplates, rendered.Spec.VolumeClaimTemplates)) {
		kind, message = statefulSets, fmt.Sprintf("The StatefulSet %s is being deleted, and the operator creates it again with the Broker's storage when its pod has stopped", b.Name)
	} else {
		return "", nil
	}
	stored := o.stored(kind, b.Namespace, b.Name)
	if stored.DeletionTimestamp == nil {
		if err := removeFirst(o.client, kind, stored); err != nil {
			return "", err
		}
	}
	return message, nil
}

// sameClaims reports whether the stored claim templates ask for the
// claims that the rendered ones do: the same names and sizes, and the
// same class when the rendered template names one. The API server
// stores a quantity in its canonical form, so the sizes are compared as
// quantities. A rendered template with no class leaves the class to the
// cluster, so a class that an admission plugin filled in is no change,
// and does not delete the StatefulSet on every pass.
func sameClaims(stored, rendered []corev1.PersistentVolumeClaim) bool {
	return slices.EqualFunc(stored, rendered, func(s, r corev1.PersistentVolumeClaim) bool {
		sameClass := r.Spec.StorageClassName == nil ||
			s.Spec.StorageClassName != nil && *s.Spec.StorageClassName == *r.Spec.StorageClassName
		return s.Name == r.Name && s.Spec.Resources.Requests.Storage().Cmp(*r.Spec.Resources.Requests.Storage()) == 0 && sameClass
	})
}

// removeManaged deletes the objects that the operator created for a
// Broker that is now external.
func (o *operator) removeManaged(b *broker) error {
	var failures []error
	for _, kind := range watchedKinds {
		stored := o.stored(kind, b.Namespace, kind.name(b))
		if stored == nil || !stored.ownedBy(b) {
			continue
		}
		if err := remove(o.client, kind, stored); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// externalStatus answers the status of an external Broker from its
// connection's last report.
func (o *operator) externalStatus(b *broker) brokerStatus {
	next := brokerStatus{
		ObservedGeneration: b.Generation,
		Address:            b.Spec.External.Address,
		Conditions:         slices.DeleteFunc(slices.Clone(b.Status.Conditions), func(c condition) bool { return c.Type == conditionAvailable }),
	}
	report, found := o.connector.reachability(b.Namespace + "/" + b.Name)
	if !found || report.generation != b.Generation {
		report = reachability{reason: reasonConnecting, message: "The operator is connecting to " + b.Spec.External.Address}
	}
	next.TLS = report.tls
	if !report.reachable && found && report.generation == b.Generation {
		// The last connection's TLS stays in the status while the broker
		// is unreachable, so a person sees what it negotiated.
		next.TLS = b.Status.TLS
	}
	conditions.Set(&next.Conditions, reachableCondition(b, report))
	return next
}

// writeStatus writes the status when it differs from the stored one, and
// posts an Event for each condition that changed its status or reason.
func (o *operator) writeStatus(b *broker, next brokerStatus) error {
	before := b.Status.Conditions
	written, err := informer.SettleStatus(o.client, o.brokers.Versions, brokerPath(b.Namespace, b.Name), b, func(current *broker) bool {
		if reflect.DeepEqual(current.Status, next) {
			return false
		}
		before = current.Status.Conditions
		current.Status = next
		return true
	})
	if err != nil || !written {
		return err
	}
	for _, c := range next.Conditions {
		previous, found := conditions.Find(before, c.Type)
		if found && previous.Status == c.Status && previous.Reason == c.Reason {
			continue
		}
		o.recorder.Transition(brokerReference(b), c, conditions.False)
	}
	return nil
}

func brokerReference(b *broker) events.ObjectReference {
	return events.ObjectReference{APIVersion: brokerAPIVersion, Kind: brokerKind, Namespace: b.Namespace, Name: b.Name, UID: string(b.UID)}
}

// upperFirst starts a condition's message with a capital letter, as a
// message that is a field of its own does.
func upperFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
