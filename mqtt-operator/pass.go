package main

// A pass reads every Broker from the watch, writes the objects of each
// managed Broker that are not current, follows each external Broker with
// a connection, and writes each Broker's status when it changed.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// The conditions of a Broker. A managed Broker has Available, and an
// external Broker has Reachable.
const (
	conditionAvailable = "Available"
	conditionReachable = "Reachable"
)

// The reasons of the Available condition.
const (
	reasonDeploymentAvailable   = "DeploymentAvailable"
	reasonDeploymentUnavailable = "DeploymentUnavailable"
	reasonNameInUse             = "NameInUse"
	reasonSettingRefused        = "SettingRefused"
	reasonWriteRefused          = "WriteRefused"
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
	log       io.Writer

	brokers informer.Held
	owned   map[string]informer.View
	bundles informer.View
}

// pass brings every Broker to its spec once. It returns an error when a
// write failed, so the loop runs the pass again after a wait.
func (o *operator) pass() error {
	brokers := informer.CachedList[broker](o.brokers.View)
	trusted := o.trustedBundles()
	var external []*broker
	var failures []error
	for index := range brokers {
		b := &brokers[index]
		if b.DeletionTimestamp != nil {
			continue
		}
		var next brokerStatus
		if b.managed() {
			var err error
			next, err = o.runManaged(b, trusted)
			if err != nil {
				failures = append(failures, err)
			}
		} else {
			external = append(external, b)
			if err := o.removeManaged(b); err != nil {
				failures = append(failures, err)
			}
			next = o.externalStatus(b)
		}
		if err := o.writeStatus(b, next); err != nil {
			failures = append(failures, fmt.Errorf("writing the status of the Broker %s/%s: %w", b.Namespace, b.Name, err))
		}
	}
	o.connector.follow(o.ctx, external)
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
// and answers its status.
func (o *operator) runManaged(b *broker, trusted []string) (brokerStatus, error) {
	next := brokerStatus{
		ObservedGeneration: b.Generation,
		Address:            brokerAddress(b, "mqtts", b.port()),
		// A Broker that was external keeps no Reachable condition,
		// because the operator no longer connects to it.
		Conditions: slices.DeleteFunc(slices.Clone(b.Status.Conditions), func(c condition) bool { return c.Type == conditionReachable }),
	}
	if b.Spec.PlaintextPort != nil {
		next.PlaintextAddress = brokerAddress(b, "mqtt", *b.Spec.PlaintextPort)
	}
	available := condition{Type: conditionAvailable, ObservedGeneration: b.Generation}
	objects, err := renderBroker(b, o.settings, trusted)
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
		{deployments, objects.deployment, &objects.deployment.ObjectMeta},
	}
	for _, write := range writes {
		err := ensure(o.client, write.kind, o.stored(write.kind, b.Namespace, b.Name), b, write.object, write.meta)
		var refused *applyError
		switch {
		case err == nil:
			continue
		case errors.Is(err, errNameInUse):
			available.Status, available.Reason = conditions.False, reasonNameInUse
			available.Message = fmt.Sprintf("The %s %s is in the namespace, and mqtt-operator did not create it; rename the Broker, or delete the %s",
				write.kind.kind, b.Name, write.kind.kind)
			conditions.Set(&next.Conditions, available)
			// The watches select only the operator's own objects, so the
			// deletion of the other object posts no event. The error makes
			// the loop try the pass again after retryDelay, which is the
			// wait before a retry of the refused create.
			return next, err
		case errors.As(err, &refused):
			available.Status, available.Reason = conditions.False, reasonWriteRefused
			available.Message = "The API server refused the write: " + err.Error()
			conditions.Set(&next.Conditions, available)
			return next, err
		default:
			return next, err
		}
	}
	deployment := o.stored(deployments, b.Namespace, b.Name)
	if deployment != nil && deployment.Status.AvailableReplicas > 0 {
		available.Status, available.Reason = conditions.True, reasonDeploymentAvailable
		available.Message = fmt.Sprintf("The broker pod of the Deployment %s is available at %s", b.Name, next.Address)
	} else {
		available.Status, available.Reason = conditions.False, reasonDeploymentUnavailable
		available.Message = fmt.Sprintf("The Deployment %s has no available broker pod yet", b.Name)
	}
	conditions.Set(&next.Conditions, available)
	return next, nil
}

// removeManaged deletes the objects that the operator created for a
// Broker that is now external.
func (o *operator) removeManaged(b *broker) error {
	var failures []error
	for _, kind := range ownedKinds {
		stored := o.stored(kind, b.Namespace, b.Name)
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
