package main

// The part of a pass that handles Bridges. It decides the connection and
// the files of each Bridge from the Brokers at both ends, collects them
// by local Broker for the Secret <broker>-bridges, and writes each
// Bridge's status from what Mosquitto reports on the local end.

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// bridgeOutcome is what a pass decided for one Bridge.
type bridgeOutcome struct {
	// reason and message say why the operator wrote no file for the
	// Bridge. Both are empty when it wrote one.
	reason  string
	message string
	// connection is the bridge's connection name.
	connection string
	// text is the connection in bridges.conf.
	text []byte
	// files are the Bridge's other files in the Secret of its local
	// Broker.
	files map[string][]byte
	// address is the remote end's address.
	address string
	// unknown is true when a ConfigMap that the Bridge needs has not
	// been read yet, so the operator does not know what to write.
	unknown bool
}

// bridgePlan is what a pass decided for every Bridge.
type bridgePlan struct {
	outcomes map[string]bridgeOutcome
	// files are the files of each local Broker's Secret, by the
	// Broker's namespace/name.
	files map[string]map[string][]byte
	// incomplete names each local Broker whose Secret the pass does
	// not write, because one of its Bridges is unknown. A write
	// without that Bridge would stop its running bridge.
	incomplete map[string]bool
	// locals are the managed Brokers that have at least one Bridge,
	// which the operator connects to for the bridges' state.
	locals map[string]*broker
}

// planBridges decides the files of every Bridge.
func (o *operator) planBridges(brokers map[string]*broker, bridges []bridge) bridgePlan {
	plan := bridgePlan{outcomes: map[string]bridgeOutcome{}, files: map[string]map[string][]byte{},
		incomplete: map[string]bool{}, locals: map[string]*broker{}}
	for index := range bridges {
		b := &bridges[index]
		if b.DeletionTimestamp != nil {
			continue
		}
		localKey := b.Namespace + "/" + b.Spec.Local.BrokerName
		outcome := o.planBridge(b, brokers)
		plan.outcomes[b.Namespace+"/"+b.Name] = outcome
		if local := brokers[localKey]; local != nil && local.managed() {
			plan.locals[localKey] = local
		}
		if outcome.unknown {
			plan.incomplete[localKey] = true
		}
	}
	refuseLoops(bridges, brokers, plan.outcomes)
	// The connections are in the order of the Bridges' names, so the
	// file and its digest do not depend on the order of the watch's
	// list.
	written := slices.SortedFunc(slices.Values(bridges), func(a, b bridge) int { return strings.Compare(a.Name, b.Name) })
	connections := map[string][][]byte{}
	for index := range written {
		b := &written[index]
		outcome, found := plan.outcomes[b.Namespace+"/"+b.Name]
		if !found || outcome.reason != "" || outcome.unknown {
			continue
		}
		localKey := b.Namespace + "/" + b.Spec.Local.BrokerName
		if plan.files[localKey] == nil {
			plan.files[localKey] = map[string][]byte{}
		}
		for name, content := range outcome.files {
			plan.files[localKey][name] = content
		}
		connections[localKey] = append(connections[localKey], outcome.text)
	}
	// A blank line separates the connections, so a person who reads the
	// file sees where each one starts.
	for localKey, texts := range connections {
		plan.files[localKey][bridgesFile] = bytes.Join(texts, []byte("\n"))
	}
	return plan
}

// planBridge decides one Bridge from the Brokers at its ends.
func (o *operator) planBridge(b *bridge, brokers map[string]*broker) bridgeOutcome {
	refused := func(reason, format string, args ...any) bridgeOutcome {
		return bridgeOutcome{reason: reason, message: fmt.Sprintf(format, args...)}
	}
	local := brokers[b.Namespace+"/"+b.Spec.Local.BrokerName]
	switch {
	case local == nil:
		return refused(reasonLocalNotManaged, "The Broker %s that spec.local.brokerName names does not exist in the namespace %s",
			b.Spec.Local.BrokerName, b.Namespace)
	case !local.managed():
		return refused(reasonLocalNotManaged, "The Broker %s that spec.local.brokerName names is external, and Mosquitto runs a bridge only in a managed Broker",
			b.Spec.Local.BrokerName)
	}
	remoteNamespace := b.remoteNamespace()
	remote := brokers[remoteNamespace+"/"+b.Spec.Remote.BrokerName]
	if remote == nil {
		return refused(reasonRemoteUnavailable, "The Broker %s that spec.remote names does not exist in the namespace %s",
			b.Spec.Remote.BrokerName, remoteNamespace)
	}
	if isLocal(local, remote) {
		return refused(reasonRemoteIsLocal, "The Broker %s/%s that spec.remote names is the local Broker, or has its address %s, and Mosquitto would copy each message back to the broker it came from without end",
			remoteNamespace, remote.Name, addressOf(local))
	}
	// The bridge sends an external Broker's credentials to its address,
	// so a Bridge reads them only from its own namespace. A person who
	// may create a Bridge in one namespace may not read another
	// namespace's Secrets.
	if !remote.managed() && remoteNamespace != b.Namespace {
		return refused(reasonRemoteNotAllowed, "The Broker %s/%s is external, and a Bridge connects to an external Broker only in its own namespace, %s",
			remoteNamespace, remote.Name, b.Namespace)
	}
	address := addressOf(remote)
	if address == "" {
		return refused(reasonRemoteUnavailable, "The Broker %s/%s has no address", remoteNamespace, remote.Name)
	}
	end := remoteEnd{address: address, managed: remote.managed()}
	if !remote.managed() {
		external := remote.Spec.External
		if external.CredentialsSecretName != "" {
			credentials, err := o.cachedCredentials(remote)
			if err != nil {
				return refused(reasonCredentialsUnavailable, "The Secret %s that the Broker %s names in spec.external.credentialsSecretName: %v",
					external.CredentialsSecretName, remote.Name, err)
			}
			end.credentials = credentials
		}
		if external.CertificateAuthority != nil {
			ca, known, err := o.externalCA(remote)
			if !known {
				return bridgeOutcome{unknown: true}
			}
			if err != nil {
				return refused(reasonCertificateAuthorityUnavailable, "The ConfigMap that the Broker %s names in spec.external.certificateAuthority: %v",
					remote.Name, err)
			}
			end.caPEM = podcertificates.EncodeCertificates(ca...)
		}
	}
	secret, found := o.bridgesSecret(b)
	written := writtenConnection{}
	if found {
		written = writtenConnectionOf(b, secret.Data[bridgesFile], secret.ResourceVersion)
	}
	rendered, err := renderBridge(b, end, o.localClientID(b), written)
	if err != nil {
		return refused(reasonSettingRefused, "%s", upperFirst(err.Error()))
	}
	return bridgeOutcome{connection: rendered.connection, text: rendered.text, files: rendered.files, address: address}
}

// localClientID answers the identifier of the bridge's client on the
// local broker. Mosquitto disconnects a client when another client
// connects with its identifier, and Mosquitto's default,
// local.<remote_clientid>, is in the Bridge's status, where a client of
// the broker can read it. So the identifier ends with 128 random bits.
// The Secret of the local Broker is where it is kept: the operator
// reads it from bridges.conf there, and makes a new one only for a
// Bridge whose connection does not have it yet. The prefix names the
// Bridge's namespace, name, and UID, so no other connection's line
// starts with it.
func (o *operator) localClientID(b *bridge) string {
	prefix := "local." + bridgeClientID(b) + "."
	secret, found := o.bridgesSecret(b)
	if found {
		for line := range strings.SplitSeq(string(secret.Data[bridgesFile]), "\n") {
			id, isID := strings.CutPrefix(line, localClientIDSetting+" ")
			if random, ours := strings.CutPrefix(id, prefix); isID && ours && len(random) == len(rand.Text()) && plainValue(id, "+#/") {
				return id
			}
		}
	}
	return prefix + rand.Text()
}

// bridgesSecret reads the Secret <broker>-bridges of the Bridge's local
// Broker from the watch.
func (o *operator) bridgesSecret(b *bridge) (*corev1.Secret, bool) {
	return informer.Cached[corev1.Secret](o.owned[secrets.resource.Resource], b.Namespace+"/"+b.Spec.Local.BrokerName+"-bridges")
}

// addressOf is the address that the pass writes in a Broker's
// status.address.
func addressOf(b *broker) string {
	if b.managed() {
		return brokerAddress(b, "mqtts", b.port())
	}
	return b.Spec.External.Address
}

// cachedCredentials reads the credentials Secret of an external Broker
// from the watch of Secrets, which selects each Secret with the label
// mqtt.liken.sh/broker. The label rule is the one that the operator's
// own connection follows (external.go): a Secret is used only when the
// label names the Broker. A Secret without the label is not in the
// watch.
func (o *operator) cachedCredentials(b *broker) (credentials, error) {
	name := b.Spec.External.CredentialsSecretName
	secret, found := informer.Cached[corev1.Secret](o.owned[secrets.resource.Resource], b.Namespace+"/"+name)
	if !found {
		return credentials{}, fmt.Errorf("it does not exist in the namespace %s, or it has no label %s; the operator uses a Secret only when that label names the Broker, %s",
			b.Namespace, brokerLabel, b.Name)
	}
	if secret.Labels[brokerLabel] != b.Name {
		return credentials{}, fmt.Errorf("its label %s is %q, and the operator uses a Secret only when the label names the Broker, %s",
			brokerLabel, secret.Labels[brokerLabel], b.Name)
	}
	out := credentials{username: string(secret.Data[usernameKey]), password: string(secret.Data[passwordKey]),
		version: string(secret.UID) + "/" + secret.ResourceVersion}
	// Mosquitto reads each value to the end of its line and drops the
	// spaces around it, so a line break would add a line of the
	// owner's to the configuration.
	if !lineValue(out.username) || !lineValue(out.password) {
		return credentials{}, fmt.Errorf("its %s or %s has a control character, or a space at its start or end, which a line of Mosquitto's configuration cannot contain",
			usernameKey, passwordKey)
	}
	return out, nil
}

// externalCA answers the CA certificates that an external Broker names,
// and whether the watch of its ConfigMap has read it yet.
func (o *operator) externalCA(b *broker) ([]*x509.Certificate, bool, error) {
	named := b.Spec.External.CertificateAuthority
	configMap, known := o.configMaps.read(b.Namespace + "/" + named.ConfigMapName)
	if !known {
		return nil, false, nil
	}
	if configMap == nil {
		return nil, true, fmt.Errorf("the ConfigMap %s does not exist in the namespace %s", named.ConfigMapName, b.Namespace)
	}
	key := named.Key
	if key == "" {
		key = defaultCAKey
	}
	certs, err := decodeCerts([]byte(configMap.Data[key]))
	if err != nil || len(certs) == 0 {
		return nil, true, fmt.Errorf("the key %s of the ConfigMap %s contains no PEM certificate", key, named.ConfigMapName)
	}
	return certs, true, nil
}

// decodeCerts reads every CERTIFICATE block.
func decodeCerts(text []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, text = pem.Decode(text)
		if block == nil {
			return certs, nil
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
	}
}

// namedConfigMaps is the CA ConfigMap of each external Broker, as
// namespace/name, for the watches of cawatch.go.
func namedConfigMaps(brokers []broker) map[string]bool {
	keys := map[string]bool{}
	for _, b := range brokers {
		if b.DeletionTimestamp == nil && !b.managed() && b.Spec.External.CertificateAuthority != nil {
			keys[b.Namespace+"/"+b.Spec.External.CertificateAuthority.ConfigMapName] = true
		}
	}
	return keys
}

// writeBridgeStatuses writes the status of each Bridge whose outcome is
// known.
func (o *operator) writeBridgeStatuses(bridges []bridge, plan bridgePlan) error {
	var failures []error
	for index := range bridges {
		b := &bridges[index]
		outcome, found := plan.outcomes[b.Namespace+"/"+b.Name]
		if !found || outcome.unknown {
			continue
		}
		next := bridgeStatus{
			ObservedGeneration: b.Generation,
			ClientID:           bridgeClientID(b),
			Connection:         outcome.connection,
			Conditions:         slices.Clone(b.Status.Conditions),
		}
		conditions.Set(&next.Conditions, o.connectedCondition(b, outcome))
		if err := o.writeBridgeStatus(b, next); err != nil {
			failures = append(failures, fmt.Errorf("writing the status of the Bridge %s/%s: %w", b.Namespace, b.Name, err))
		}
	}
	return errors.Join(failures...)
}

// connectedCondition is the Connected condition of a Bridge: the
// reason that the operator wrote no file, or what Mosquitto reports.
func (o *operator) connectedCondition(b *bridge, outcome bridgeOutcome) condition {
	c := condition{Type: conditionConnected, ObservedGeneration: b.Generation}
	if outcome.reason != "" {
		c.Status, c.Reason, c.Message = conditions.False, outcome.reason, outcome.message
		return c
	}
	local := b.Namespace + "/" + b.Spec.Local.BrokerName
	logs := fmt.Sprintf("kubectl logs --namespace %s statefulset/%s --container %s", b.Namespace, b.Spec.Local.BrokerName, mosquittoContainer)
	report := o.states.report(local)
	state := report.states[outcome.connection]
	// The condition that the status contains is about this connection
	// when the status names it. The connection name of new settings is
	// one that Mosquitto has not run (bridgeconfig.go), so a condition
	// about another name says nothing about this one.
	stored, found := conditions.Find(b.Status.Conditions, conditionConnected)
	stored.ObservedGeneration = b.Generation
	same := found && b.Status.Connection == outcome.connection
	switch {
	case !report.attempted && same:
		// The operator has not read Mosquitto's state since it started.
		// The condition stays until the retained state arrives, so a
		// restart of the operator posts no Event for a bridge whose
		// state did not change.
		return stored
	case report.attempted && !report.open:
		c.Status, c.Reason = conditions.Unknown, reasonStateUnavailable
		c.Message = fmt.Sprintf("The operator's connection to the Broker %s, which reports the bridge's state, is closed: %s", local, report.message)
	case state.payload == "1":
		c.Status, c.Reason = conditions.True, reasonConnected
		c.Message = fmt.Sprintf("Mosquitto in the pod of the Broker %s reports the connection %s to %s open", local, outcome.connection, outcome.address)
	case state.payload == "0" && (state.opened || same && (stored.Reason == reasonConnected || stored.Reason == reasonDisconnected)):
		// Mosquitto publishes 0 as each attempt to connect starts. So a 0
		// is a closed connection only after the connection opened: in
		// this session, or before a restart of the operator, when the
		// condition said Connected or Disconnected.
		c.Status, c.Reason = conditions.False, reasonDisconnected
		c.Message = fmt.Sprintf("Mosquitto in the pod of the Broker %s reports the connection %s to %s closed; its log gives the reason: %s",
			local, outcome.connection, outcome.address, logs)
	default:
		c.Status, c.Reason = conditions.Unknown, reasonConnecting
		c.Message = fmt.Sprintf("Mosquitto in the pod of the Broker %s has not reported the connection %s to %s open yet; its log shows each try: %s",
			local, outcome.connection, outcome.address, logs)
	}
	return c
}

// writeBridgeStatus writes the status when it differs from the stored
// one, and posts an Event for each condition that changed its status or
// reason.
func (o *operator) writeBridgeStatus(b *bridge, next bridgeStatus) error {
	before := b.Status.Conditions
	written, err := informer.SettleStatus(o.client, o.bridges.Versions, bridgePath(b.Namespace, b.Name), b, func(current *bridge) bool {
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
		o.recorder.Transition(events.ObjectReference{APIVersion: brokerAPIVersion, Kind: bridgeKind,
			Namespace: b.Namespace, Name: b.Name, UID: string(b.UID)}, c, conditions.False)
	}
	return nil
}
