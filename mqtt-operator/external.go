package main

// The operator's connection to each external Broker. It connects as an
// MQTT client and keeps the connection open, so a broker that stops or
// drops the connection shows at once, as an event on the connection.
// It does not connect again on a timer to look for a change. The
// timers here are clocks: MQTT's keep alive, which section 3.1.2.10 of
// the standard requires of a client, and the wait before the next try
// after a failure.
//
// The operator offers TLS 1.3 and Go's default key exchange groups,
// which put the post-quantum hybrid first and accept a classical group.
// The broker is the owner's, so the operator connects with what it
// offers and reports what the connection negotiated.

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
)

// The reasons of the Reachable condition.
const (
	reasonConnecting                      = "Connecting"
	reasonConnected                       = "Connected"
	reasonInvalidAddress                  = "InvalidAddress"
	reasonCredentialsUnavailable          = "CredentialsUnavailable"
	reasonCertificateAuthorityUnavailable = "CertificateAuthorityUnavailable"
	reasonUnreachable                     = "Unreachable"
	reasonTLSHandshakeRefused             = "TLSHandshakeRefused"
	reasonConnectionRefused               = "ConnectionRefused"
)

// corePrefix starts the API path of an object of the core group in a
// namespace.
const corePrefix = "/api/v1/namespaces/"

func secretPath(namespace, name string) string { return corePrefix + namespace + "/secrets/" + name }

// The keys of the credentials Secret. Each is optional: a broker can ask
// for a username and a password, a client certificate, both, or
// neither.
const (
	usernameKey          = "username"
	passwordKey          = "password"
	clientCertificateKey = corev1.TLSCertKey
	clientKeyKey         = corev1.TLSPrivateKeyKey
	defaultCAKey         = "ca.crt"
)

// keepAlive is the keep alive that CONNECT states. The operator sends a
// PINGREQ at this interval, and counts the connection lost when nothing
// arrives for half as long again.
const keepAlive = 60 * time.Second

// The wait before the next try after a failure: it starts at firstWait,
// doubles to longestWait, and starts again after a connection that
// stayed open for stableSession (bridgestate.go).
const (
	firstWait   = time.Second
	longestWait = 5 * time.Minute
)

// handshakeTimeout bounds the dial, the TLS handshake, and the CONNACK,
// so a broker that accepts the TCP connection and answers nothing counts
// as unreachable.
const handshakeTimeout = 30 * time.Second

// connectTimeout bounds the TCP connect, inside handshakeTimeout. A
// broker that is alive answers a SYN within milliseconds. A SYN to an
// address where nothing answers, such as a node that lost power, or a
// broker's pod that was replaced while kube-proxy still sends its
// Service's traffic to the old pod, gets no answer. The kernel retries
// it for about two minutes before the connect fails. Linux sends the
// SYN again 1 and 3 seconds after the first one, so in 5 seconds the
// operator sends three SYNs, and a link that loses two of them still
// connects. After the limit, the operator waits before the next try.
// The next dial has a new source port, so kube-proxy picks its endpoint
// from the Service's current endpoints.
const connectTimeout = 5 * time.Second

// reachability is what the operator last learned about an external
// Broker.
type reachability struct {
	generation int64
	reachable  bool
	reason     string
	message    string
	tls        *negotiatedTLS
}

// dialFunc opens a TCP connection. Tests give each dial one end of a
// net.Pipe.
type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// connect opens a TCP connection to the address, and gives up after
// connectTimeout.
func (d dialFunc) connect(ctx context.Context, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	return d(ctx, "tcp", address)
}

// connector keeps one connection to each external Broker.
type connector struct {
	client *apiclient.Client
	dial   dialFunc
	// roots are the CAs the operator trusts when a Broker names none.
	// nil means the system's.
	roots *x509.CertPool
	// changed wakes the pass after a report changed.
	changed func()

	mutex   sync.Mutex
	running map[string]*connection
}

// connection is the goroutine of one Broker at one generation.
type connection struct {
	uid        string
	generation int64
	cancel     context.CancelFunc
	done       chan struct{}
	report     reachability
}

func newConnector(client *apiclient.Client, dial dialFunc, changed func()) *connector {
	return &connector{client: client, dial: dial, changed: changed, running: map[string]*connection{}}
}

// follow starts a connection for each external Broker that has none at
// its generation, and stops each connection whose Broker is gone or is
// managed now. It returns after each stopped goroutine has returned.
func (c *connector) follow(ctx context.Context, external []*broker) {
	wanted := map[string]*broker{}
	for _, b := range external {
		wanted[b.Namespace+"/"+b.Name] = b
	}
	c.mutex.Lock()
	var stopped []*connection
	for key, running := range c.running {
		b, keep := wanted[key]
		if keep && string(b.UID) == running.uid && b.Generation == running.generation {
			continue
		}
		running.cancel()
		stopped = append(stopped, running)
		delete(c.running, key)
	}
	for key, b := range wanted {
		if _, running := c.running[key]; running {
			continue
		}
		connectionCtx, cancel := context.WithCancel(ctx)
		started := &connection{uid: string(b.UID), generation: b.Generation, cancel: cancel, done: make(chan struct{}),
			report: reachability{generation: b.Generation, reason: reasonConnecting,
				message: "The operator is connecting to " + b.Spec.External.Address}}
		c.running[key] = started
		go func() {
			defer close(started.done)
			c.keep(connectionCtx, key, b)
		}()
	}
	c.mutex.Unlock()
	for _, running := range stopped {
		<-running.done
	}
}

// stop ends every connection and waits for its goroutine.
func (c *connector) stop() {
	c.follow(context.Background(), nil)
}

// reachability answers the last report of a Broker's connection.
func (c *connector) reachability(key string) (reachability, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	running, found := c.running[key]
	if !found {
		return reachability{}, false
	}
	return running.report, true
}

func (c *connector) record(key string, generation int64, report reachability) {
	c.mutex.Lock()
	running, found := c.running[key]
	changed := found && running.generation == generation && !reflect.DeepEqual(running.report, report)
	if changed {
		running.report = report
	}
	c.mutex.Unlock()
	if changed {
		c.changed()
	}
}

// keep connects to the Broker, holds the connection open, and connects
// again after a wait when it fails, until ctx ends.
func (c *connector) keep(ctx context.Context, key string, b *broker) {
	wait := firstWait
	for ctx.Err() == nil {
		session, report := c.open(ctx, b)
		report.generation = b.Generation
		c.record(key, b.Generation, report)
		if session != nil {
			opened := time.Now()
			err := session.hold(ctx, nil)
			if ctx.Err() != nil {
				return
			}
			c.record(key, b.Generation, reachability{generation: b.Generation, reason: reasonUnreachable,
				message: fmt.Sprintf("The connection to %s closed: %v", b.Spec.External.Address, err)})
			if time.Since(opened) >= stableSession {
				wait = firstWait
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, longestWait)
	}
}

// session is one open connection that has had its CONNACK.
type session struct {
	conn   net.Conn
	reader *bufio.Reader
}

// hold sends PINGREQ at the keep alive and reads what the broker sends,
// until the connection fails or ctx ends. It passes each packet it
// reads to deliver, when deliver is not nil.
func (s *session) hold(ctx context.Context, deliver func(packet)) error {
	defer s.conn.Close()
	failed := make(chan error, 1)
	go func() {
		for {
			if err := s.conn.SetReadDeadline(time.Now().Add(keepAlive * 3 / 2)); err != nil {
				failed <- err
				return
			}
			p, err := readPacket(s.reader)
			if err != nil {
				failed <- err
				return
			}
			if deliver != nil {
				deliver(p)
			}
		}
	}()
	ticker := time.NewTicker(keepAlive)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.conn.Close()
			<-failed
			return ctx.Err()
		case err := <-failed:
			return err
		case <-ticker.C:
			if _, err := s.conn.Write(pingPacket); err != nil {
				s.conn.Close()
				<-failed
				return err
			}
		}
	}
}

// open connects, completes TLS when the address asks for it, and sends
// CONNECT. It answers the session when the broker accepted it, and the
// report either way.
func (c *connector) open(ctx context.Context, b *broker) (*session, reachability) {
	external := b.Spec.External
	refused := func(reason, format string, args ...any) (*session, reachability) {
		return nil, reachability{reason: reason, message: fmt.Sprintf(format, args...)}
	}
	address, err := url.Parse(external.Address)
	if err != nil || (address.Scheme != "mqtt" && address.Scheme != "mqtts") || address.Hostname() == "" {
		return refused(reasonInvalidAddress, "spec.external.address is %q; write it as mqtt://host:port or mqtts://host:port", external.Address)
	}
	credentials, err := c.credentials(b)
	if err != nil {
		return refused(reasonCredentialsUnavailable, "The Secret %s that spec.external.credentialsSecretName names: %v", external.CredentialsSecretName, err)
	}
	var tlsConfig *tls.Config
	if address.Scheme == "mqtts" {
		roots, err := c.authority(b)
		if err != nil {
			return refused(reasonCertificateAuthorityUnavailable, "The ConfigMap that spec.external.certificateAuthority names: %v", err)
		}
		tlsConfig = &tls.Config{RootCAs: roots, ServerName: address.Hostname(), MinVersion: tls.VersionTLS12}
		if credentials.certificate != nil {
			tlsConfig.Certificates = []tls.Certificate{*credentials.certificate}
		}
	}
	port := address.Port()
	if port == "" {
		port = map[string]string{"mqtt": "1883", "mqtts": "8883"}[address.Scheme]
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	conn, err := c.dial.connect(ctx, net.JoinHostPort(address.Hostname(), port))
	if err != nil {
		return refused(reasonUnreachable, "Dialing %s: %v", external.Address, err)
	}
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return refused(reasonUnreachable, "Dialing %s: %v", external.Address, err)
	}
	var negotiated *negotiatedTLS
	if tlsConfig != nil {
		secured := tls.Client(conn, tlsConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			conn.Close()
			return refused(reasonTLSHandshakeRefused, "The TLS handshake with %s: %v", external.Address, err)
		}
		state := secured.ConnectionState()
		negotiated = &negotiatedTLS{Version: strings.TrimPrefix(tls.VersionName(state.Version), "TLS "), KeyExchangeGroup: state.CurveID.String()}
		conn = secured
	}
	reader := bufio.NewReader(conn)
	_, err = conn.Write(connectPacket(clientID(b), credentials.username, credentials.password, uint16(keepAlive/time.Second)))
	var answer packet
	if err == nil {
		answer, err = readPacket(reader)
	}
	if err != nil {
		conn.Close()
		return refused(reasonUnreachable, "Sending CONNECT to %s: %v", external.Address, err)
	}
	if err := connackRefusal(answer); err != nil {
		conn.Close()
		return refused(reasonConnectionRefused, "%s refused the connection: %v", external.Address, err)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return refused(reasonUnreachable, "Connecting to %s: %v", external.Address, err)
	}
	message := "Connected to " + external.Address + " without TLS"
	if negotiated != nil {
		message = fmt.Sprintf("Connected to %s with TLS %s and the key exchange group %s", external.Address, negotiated.Version, negotiated.KeyExchangeGroup)
	}
	return &session{conn: conn, reader: reader}, reachability{reachable: true, reason: reasonConnected, message: message, tls: negotiated}
}

// clientID is the client identifier of the operator's connection to an
// external Broker, as in mqtt-operator/home/house/1f2e3d4c. A broker
// closes a client's connection when another client connects with its
// identifier (MQTT 3.1.1 section 3.1.4). Two external Brokers can
// describe one broker, in one namespace or in two, and so can the
// Brokers of two clusters. So the identifier has the namespace, the
// name, and the start of the UID, like the identifier of a Bridge
// (bridgeClientID), and no two of these connections take each other's
// session. Section 3.1.3.1 lets a broker refuse an identifier longer
// than 23 bytes. Mosquitto accepts one of up to 65535 bytes, and each
// Bridge to an external broker already sends one longer than 23.
func clientID(b *broker) string {
	uid := string(b.UID)
	if len(uid) > 8 {
		uid = uid[:8]
	}
	return "mqtt-operator/" + b.Namespace + "/" + b.Name + "/" + uid
}

// credentials are what the Secret of an external Broker gives.
type credentials struct {
	username string
	password string
	// version is the Secret's UID and resourceVersion. It changes with
	// every write of the Secret, and it reveals nothing of the password.
	version     string
	certificate *tls.Certificate
}

// credentials reads the Broker's Secret. No watch has the Secret, so the
// operator reads it from the API server each time it connects, and a
// changed Secret takes effect at the next connection.
//
// The operator may read every Secret, and a principal that may create a
// Broker may not. So the operator uses a Secret only when its label
// mqtt.liken.sh/broker names the Broker. Without that check, a Broker
// could name any Secret in its namespace, such as a basic-auth Secret,
// and an address that the principal controls would receive its username
// and password. Only a principal that may write the Secret can set the
// label.
func (c *connector) credentials(b *broker) (credentials, error) {
	name := b.Spec.External.CredentialsSecretName
	if name == "" {
		return credentials{}, nil
	}
	secret, err := apiclient.Get[corev1.Secret](c.client, secretPath(b.Namespace, name))
	if errors.Is(err, apiclient.ErrNotFound) {
		return credentials{}, errors.New("it does not exist in the namespace")
	}
	if err != nil {
		return credentials{}, err
	}
	if secret.Labels[brokerLabel] != b.Name {
		return credentials{}, fmt.Errorf("its label %s is %q, and the operator uses a Secret only when the label names the Broker, %s",
			brokerLabel, secret.Labels[brokerLabel], b.Name)
	}
	out := credentials{username: string(secret.Data[usernameKey]), password: string(secret.Data[passwordKey])}
	certPEM, keyPEM := secret.Data[clientCertificateKey], secret.Data[clientKeyKey]
	if len(certPEM) > 0 || len(keyPEM) > 0 {
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return credentials{}, fmt.Errorf("reading %s and %s: %w", clientCertificateKey, clientKeyKey, err)
		}
		out.certificate = &pair
	}
	return out, nil
}

// authority reads the CAs that the Broker names, from the API server
// each time the operator connects, as credentials does. A Broker that
// names none uses the system's CAs.
func (c *connector) authority(b *broker) (*x509.CertPool, error) {
	named := b.Spec.External.CertificateAuthority
	if named == nil {
		return c.roots, nil
	}
	key := named.Key
	if key == "" {
		key = defaultCAKey
	}
	configMap, err := apiclient.Get[corev1.ConfigMap](c.client, corePrefix+b.Namespace+"/configmaps/"+named.ConfigMapName)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, fmt.Errorf("the ConfigMap %s does not exist in the namespace", named.ConfigMapName)
	}
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(configMap.Data[key])) {
		return nil, fmt.Errorf("the key %s of the ConfigMap %s contains no PEM certificate", key, named.ConfigMapName)
	}
	return pool, nil
}

// reachableCondition is the Reachable condition of a report.
func reachableCondition(b *broker, report reachability) condition {
	status := conditions.False
	switch {
	case report.reachable:
		status = conditions.True
	case report.reason == reasonConnecting:
		status = conditions.Unknown
	}
	return condition{Type: conditionReachable, Status: status, ObservedGeneration: b.Generation,
		Reason: report.reason, Message: report.message}
}
