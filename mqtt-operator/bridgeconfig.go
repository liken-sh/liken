package main

// The connection that configures one Bridge in Mosquitto. The operator
// writes every Bridge of a local Broker into one file, bridges.conf, in
// the Secret <broker>-bridges. Mosquitto reads a copy of that file
// (reloader.go). It is a Secret because the file can contain the remote
// end's password.
//
// Mosquitto applies a bridge's settings on SIGHUP only when the
// bridge's connection name is new: it stops each bridge whose name is
// gone, starts each new name, and leaves each other bridge connected
// with its old settings. So the connection name contains a digest of
// the file, and a changed Bridge gets a new name. An unchanged bridge
// keeps its name and its connection through each reload, such as the
// one after each renewal of the broker's certificate. Plan 02 records
// the run of two brokers that showed this.
//
// A name that leaves the file is never written again. Mosquitto 2.1.4
// keeps the retained state of a connection that a reload removed, and
// that state is often 1. A Bridge that went back to earlier settings
// would get the earlier name, and the operator would read the old 1
// as the state of settings that Mosquitto has not loaded yet. So a new
// name ends with a digest of the Secret's resourceVersion too, which
// is different at each write of the Secret. A name that the file
// already contains with the same settings stays, so the operator
// reads the name from the file at each pass (plan 05).
//
// The connection name is public. It is in the topic of the bridge's
// state, which every client of the broker can read, and in the
// message of the Bridge's Connected condition. A digest of a password
// lets a person test guesses of the password offline, so the digest
// covers the credentials Secret's UID and resourceVersion in place of
// the password. A new password is a write of the Secret, so it still
// gives the bridge a new name.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The directory of the broker's pod where the Secret's files are.
const bridgesDir = "/mosquitto/bridges"

// bridgesFile is the key of the Secret that contains every connection.
const bridgesFile = "bridges.conf"

// stateTopicPrefix is the start of the topic of each bridge's state
// message. Mosquitto publishes 1 on the topic when the bridge's
// connection opens and 0 when it closes, retained.
//
// Mosquitto refuses a client's publish to any topic under $SYS except
// $SYS/broker/connection/+/state, its default topic of a bridge's
// state, which it leaves open so that a bridge from another broker can
// publish its state there (acl__check_dollar in
// src/plugin_acl_check.c). A client of the broker could then publish a
// retained 1 on the default topic and make a Bridge read Connected. So
// the state is under $SYS/broker/bridges/, where only the broker
// itself publishes. A Bridge's own In topic writes as the bridge, and
// Mosquitto checks no ACL for a bridge, so topicLine refuses an In
// topic under $SYS.
const stateTopicPrefix = "$SYS/broker/bridges/"

// stateTopic is the topic of one connection's state. The topic names
// the connection, and so its digest, and a message on it is about that
// configuration of the bridge and no other.
func stateTopic(connection string) string { return stateTopicPrefix + connection + "/state" }

// remoteEnd is what the file needs of the remote Broker.
type remoteEnd struct {
	address     string
	managed     bool
	credentials credentials
	// caPEM is the external Broker's CA, or nil when it names none.
	caPEM []byte
}

// localClientIDSetting is Mosquitto's setting of the identifier of a
// bridge's client on the local broker.
const localClientIDSetting = "local_clientid"

// maxBridgeNameLength is the longest name of a Bridge whose key
// <name>-ca.crt fits in the 253 characters of a key of a Secret. The
// CRD refuses a longer name too.
const maxBridgeNameLength = 253 - len("-ca.crt")

// bridgeFiles are what one Bridge adds to the Secret: its connection in
// bridges.conf, with the connection's name, and its other files.
type bridgeFiles struct {
	connection string
	text       []byte
	// files are the Bridge's files beside bridges.conf, such as the CA
	// of an external remote end.
	files map[string][]byte
}

// renderBridge writes the connection and the files of one Bridge, whose
// client on the local broker has the identifier localID. It refuses a
// value that would break a line of the file, which the CRD refuses too,
// for an API server that skipped the CRD's validation.
func renderBridge(b *bridge, remote remoteEnd, localID string, written writtenConnection) (bridgeFiles, error) {
	// The API server refuses a Secret with a key of more than 253
	// characters, and every Bridge of the local Broker has its files in
	// one Secret. So one long key would stop the files of each of them.
	if len(b.Name) > maxBridgeNameLength {
		return bridgeFiles{}, fmt.Errorf("the Bridge's name has %d characters, and its files in the Secret %s-bridges need a name of at most %d, because a key of a Secret has at most 253 characters; create the Bridge again with a shorter name",
			len(b.Name), b.Spec.Local.BrokerName, maxBridgeNameLength)
	}
	address, err := url.Parse(remote.address)
	if err != nil || (address.Scheme != "mqtt" && address.Scheme != "mqtts") || !plainValue(address.Host, "") {
		return bridgeFiles{}, fmt.Errorf("the remote Broker's address is %q, which is not mqtt://host:port or mqtts://host:port", remote.address)
	}
	port := address.Port()
	if port == "" {
		port = map[string]string{"mqtt": "1883", "mqtts": "8883"}[address.Scheme]
	}
	body := []string{
		"address " + address.Hostname() + ":" + port,
		"remote_clientid " + bridgeClientID(b),
		// MQTT 5 subscribes with no local and retain as published, so a
		// message does not come back on a Both topic, and a retained
		// message stays retained on the other end.
		"bridge_protocol_version mqttv50",
		// The operator reads the state on the local end, and the remote
		// end is often a broker that the operator does not run.
		"notifications_local_only true",
		// A remote end that stops answering, such as a broker on a node
		// that lost power, sends no FIN and no RST. The bridge sends a
		// PINGREQ after keepalive_interval seconds with no packet, and
		// closes the connection when the PINGRESP has not come after as
		// many seconds again (mosquitto__check_keepalive in
		// lib/util_mosq.c). So the bridge publishes 0 between one and two
		// intervals after the remote end's last packet: 20 to 40 seconds
		// here, and 60 to 120 with Mosquitto's default of 60. The bus
		// clients of media-operator and library-operator close after 45
		// seconds with no packet, so the Bridge reads Disconnected about
		// as soon as they do.
		"keepalive_interval 20",
	}
	files := map[string][]byte{}
	if address.Scheme == "mqtts" {
		switch {
		case remote.managed:
			body = append(body, "bridge_cafile "+trustDir+"/"+trustFile)
		case remote.caPEM != nil:
			files[b.Name+"-ca.crt"] = remote.caPEM
			body = append(body, "bridge_cafile "+bridgesDir+"/"+b.Name+"-ca.crt")
		default:
			// Mosquitto uses TLS on a bridge only when the bridge names
			// its CAs. An external Broker that names no CA is checked
			// against the CAs of Mosquitto's image, as the operator's
			// own connection checks it against the CAs of its image.
			body = append(body, "bridge_tls_use_os_certs true")
		}
		// The broker's certificate has the client usage, so the bridge
		// presents it, and the remote end sees the local Broker's
		// ServiceAccount.
		body = append(body,
			"bridge_certfile "+certificateDir+"/"+certificateFile,
			"bridge_keyfile "+certificateDir+"/"+keyFile)
	}
	// digested is the body with the password replaced by the version
	// of its Secret, and the local identifier by a stand-in, because a
	// Bridge keeps its local identifier for its life. The topic of the
	// state contains the digest, so digested has its form.
	digested := append(slices.Clone(body), "notification_topic "+stateTopic("<connection>"))
	body = append(body, localClientIDSetting+" "+localID)
	digested = append(digested, localClientIDSetting+" of the Secret")
	if remote.credentials.username != "" {
		body = append(body, "remote_username "+remote.credentials.username)
		digested = append(digested, "remote_username "+remote.credentials.username)
		if remote.credentials.password != "" {
			body = append(body, "remote_password "+remote.credentials.password)
			digested = append(digested, "remote_password of the Secret "+remote.credentials.version)
		}
	}
	for index, topic := range b.Spec.Topics {
		line, err := topicLine(topic)
		if err != nil {
			return bridgeFiles{}, fmt.Errorf("spec.topics[%d]: %w", index, err)
		}
		body = append(body, line)
		digested = append(digested, line)
	}
	sum := sha256.Sum256([]byte(strings.Join(digested, "\n")))
	connection := written.keep(b.Name + "-" + hex.EncodeToString(sum[:8]))
	text := []byte(strings.Join(append([]string{
		fmt.Sprintf(connectionComment, b.Namespace, b.Name),
		"connection " + connection,
		"notification_topic " + stateTopic(connection),
	}, body...), "\n") + "\n")
	return bridgeFiles{connection: connection, text: text, files: files}, nil
}

// connectionComment is the first line of each Bridge's connection in
// bridges.conf, with the Bridge's namespace and name.
const connectionComment = "# mqtt-operator writes this connection for the Bridge %s/%s."

// writtenConnection is what the Secret of the local Broker contains for
// one Bridge when a pass starts.
type writtenConnection struct {
	// name is the Bridge's connection name in bridges.conf, or "" when
	// the file has no connection for the Bridge.
	name string
	// version is the Secret's resourceVersion.
	version string
}

// writtenConnectionOf finds a Bridge's connection in bridges.conf by the
// comment that starts it.
func writtenConnectionOf(b *bridge, file []byte, version string) writtenConnection {
	lines := strings.Split(string(file), "\n")
	for index, line := range lines[:max(len(lines)-1, 0)] {
		if line == fmt.Sprintf(connectionComment, b.Namespace, b.Name) {
			name, _ := strings.CutPrefix(lines[index+1], "connection ")
			return writtenConnection{name: name, version: version}
		}
	}
	return writtenConnection{version: version}
}

// keep answers the connection name of the settings whose digest ends
// base. The name in the file stays when it is base, or base with the
// digest of a version after it. Otherwise the name is new, and it ends
// with the digest of the Secret's version, so it differs from each name
// that the file contained before.
func (w writtenConnection) keep(base string) string {
	if suffix, found := strings.CutPrefix(w.name, base); found && (suffix == "" || versionSuffix.MatchString(suffix)) {
		return w.name
	}
	sum := sha256.Sum256([]byte(w.version))
	return base + "-" + hex.EncodeToString(sum[:4])
}

// versionSuffix matches the end of a connection name that keep adds.
var versionSuffix = regexp.MustCompile(`^-[0-9a-f]{8}$`)

// topicLine is Mosquitto's topic line for one entry:
// topic <pattern> <direction> <qos> <local prefix> <remote prefix>,
// with "" for an empty prefix.
func topicLine(topic bridgeTopic) (string, error) {
	if topic.Pattern == "" || !plainValue(topic.Pattern, "") {
		return "", fmt.Errorf("the pattern %q has a space, a control character, or a quote", topic.Pattern)
	}
	for level := range strings.SplitSeq(topic.Pattern, "/") {
		if level != "#" && level != "+" && strings.ContainsAny(level, "#+") {
			return "", fmt.Errorf("the pattern %q has a + or a # that is not a whole level", topic.Pattern)
		}
	}
	if hash := strings.Index(topic.Pattern, "#"); hash >= 0 && hash != len(topic.Pattern)-1 {
		return "", fmt.Errorf("the pattern %q has a # that is not the last level", topic.Pattern)
	}
	direction := map[string]string{"": "out", directionOut: "out", directionIn: "in", directionBoth: "both"}[topic.Direction]
	if direction == "" {
		return "", fmt.Errorf("the direction is %q; it is Out, In, or Both", topic.Direction)
	}
	qos := int32(0)
	if topic.QoS != nil {
		qos = *topic.QoS
	}
	if qos < 0 || qos > 2 {
		return "", fmt.Errorf("the QoS is %d; it is 0, 1, or 2", qos)
	}
	if local := topic.LocalPrefix + topic.Pattern; direction != "out" && strings.HasPrefix(local, "$SYS") {
		return "", fmt.Errorf("the local topic %q is under $SYS, where the operator reads the state of each bridge, and a topic that copies In or Both cannot write there", local)
	}
	prefixes := []string{topic.LocalPrefix, topic.RemotePrefix}
	for i, prefix := range prefixes {
		if !plainValue(prefix, "+#") {
			return "", fmt.Errorf("the prefix %q has a space, a control character, a quote, a + or a #", prefix)
		}
		if prefix == "" {
			prefixes[i] = `""`
		}
	}
	return fmt.Sprintf("topic %s %s %d %s %s", topic.Pattern, direction, qos, prefixes[0], prefixes[1]), nil
}

// plainValue reports whether a value can be one word of a line of
// Mosquitto's configuration: no space, no control character, no quote,
// and none of the characters of also.
func plainValue(value, also string) bool {
	for _, r := range value {
		if r <= ' ' || r == 0x7f || r == '"' || strings.ContainsRune(also, r) {
			return false
		}
	}
	return true
}

// lineValue reports whether a value can be the rest of a line, such as
// a password: Mosquitto ends the value at the end of the line and drops
// the spaces around it.
func lineValue(value string) bool {
	for _, r := range value {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return strings.TrimSpace(value) == value
}
