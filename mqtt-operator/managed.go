package main

// The objects that run a managed Broker, in the Broker's namespace: a
// ServiceAccount and the RoleBinding that lets it use the signer, a
// ConfigMap with Mosquitto's configuration, a Service, a Secret with the
// configuration of its bridges, and a StatefulSet with one replica.
// Each has an owner reference to the Broker, so Kubernetes deletes them
// with it. A Broker with spec.storage also gets a claim from the
// StatefulSet's claim template, which Kubernetes keeps when the Broker
// is deleted (plan 07).
//
// The broker presents a certificate that this operator signs, through a
// podCertificate projection, and checks each client's certificate
// against the CAs of the signer's ClusterTrustBundles. Mosquitto reads a
// new certificate and key on SIGHUP, so the reloader container sends one
// when the kubelet writes a renewed certificate. Mosquitto reads its CA
// file only at start, so a change to the set of trusted CAs replaces the
// pod: the template carries the names of the bundles, except while no
// CA signs (podTrust in pass.go). The reloader also
// copies the bridges that Mosquitto reads, and restarts Mosquitto when
// a SIGHUP would end more than one bridge (reloader.go).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// The labels and annotations of the objects the operator creates.
const (
	brokerLabel          = "mqtt.liken.sh/broker"
	managedByLabel       = "app.kubernetes.io/managed-by"
	managedByValue       = "mqtt-operator"
	appliedAnnotation    = "mqtt.liken.sh/applied"
	trustedAnnotation    = "mqtt.liken.sh/trusted-authorities"
	configHashAnnotation = "mqtt.liken.sh/configuration"
)

// clientRoleName is the ClusterRole of the deploy base that grants use of
// the signer. The operator binds each broker's ServiceAccount to it, and
// a person binds the ServiceAccounts of their clients to it.
const clientRoleName = mqtt.ClientClusterRole

// The paths inside the broker's pod. The mosquitto user is uid 1883 in
// the image.
const (
	mosquittoUser       = 1883
	configDir           = "/mosquitto/config"
	certificateDir      = "/mosquitto/certificate"
	trustDir            = "/mosquitto/trust"
	certificateFile     = "tls.crt"
	keyFile             = "tls.key"
	trustFile           = "ca.crt"
	dataDir             = "/mosquitto/data"
	dataVolume          = "data"
	mosquittoConfigFile = "mosquitto.conf"
	opensslConfigFile   = "openssl.cnf"
	mosquittoContainer  = "mosquitto"
	reloaderContainer   = "reloader"
	brokerKeyType       = "ECDSAP384"
	tlsPortName         = "mqtts"
	plaintextPortName   = "mqtt"
)

// brokerObjects is every object of one managed Broker.
type brokerObjects struct {
	serviceAccount *corev1.ServiceAccount
	roleBinding    *rbacv1.RoleBinding
	configMap      *corev1.ConfigMap
	service        *corev1.Service
	bridges        *corev1.Secret
	statefulSet    *appsv1.StatefulSet
}

// renderBroker builds the objects of a managed Broker. settings names
// the Mosquitto image, which runs Mosquitto and the reloader. trusted is the names of the signer's ClusterTrustBundles,
// and bridges is the files of the Broker's Bridges.
func renderBroker(b *broker, settings settings, trusted []string, bridges map[string][]byte) (brokerObjects, error) {
	if err := checkTLS(b); err != nil {
		return brokerObjects{}, err
	}
	size, err := storageSize(b)
	if err != nil {
		return brokerObjects{}, err
	}
	meta := func() metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name: b.Name, Namespace: b.Namespace,
			Labels: map[string]string{brokerLabel: b.Name, managedByLabel: managedByValue},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: brokerAPIVersion, Kind: brokerKind, Name: b.Name, UID: b.UID,
				Controller: new(true),
			}},
		}
	}
	objects := brokerObjects{
		serviceAccount: &corev1.ServiceAccount{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"}, ObjectMeta: meta(),
			// Mosquitto needs no API token.
			AutomountServiceAccountToken: new(false),
		},
		roleBinding: &rbacv1.RoleBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"}, ObjectMeta: meta(),
			RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: clientRoleName},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: b.Name, Namespace: b.Namespace}},
		},
		configMap: &corev1.ConfigMap{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}, ObjectMeta: meta(),
			Data: map[string]string{
				mosquittoConfigFile: mosquittoConfig(b),
				opensslConfigFile:   opensslConfig(b),
			},
		},
	}
	bridgesMeta := meta()
	bridgesMeta.Name = secrets.name(b)
	// bridges.conf exists also when the Broker has no Bridge, because
	// Mosquitto's container copies it as it starts (reloader.go).
	bridges = maps.Clone(bridges)
	if bridges == nil {
		bridges = map[string][]byte{}
	}
	if _, found := bridges[bridgesFile]; !found {
		bridges[bridgesFile] = []byte{}
	}
	objects.bridges = &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}, ObjectMeta: bridgesMeta,
		Type: corev1.SecretTypeOpaque, Data: bridges,
	}
	objects.service = renderService(b, meta())
	objects.statefulSet = renderStatefulSet(b, meta(), settings, objects.configMap, trusted, size)
	return objects, nil
}

// storageSize answers the size of the Broker's volume, or nil when it
// has none. The CRD refuses a size that is not a positive quantity, and
// this check keeps an API server that skipped the CRD's validation from
// getting a claim template that it refuses on every pass.
func storageSize(b *broker) (*resource.Quantity, error) {
	if b.Spec.Storage == nil {
		return nil, nil
	}
	size, err := resource.ParseQuantity(b.Spec.Storage.Size)
	if err != nil || size.Sign() <= 0 {
		return nil, fmt.Errorf("spec.storage.size is %q; set it to a positive quantity, such as 1Gi", b.Spec.Storage.Size)
	}
	return &size, nil
}

// checkTLS refuses a setting that would put text of the owner's into the
// configuration that is not a group name or a version. The CRD refuses
// the same values, and this check keeps an API server that skipped the
// CRD's validation from writing a line into Mosquitto's configuration.
func checkTLS(b *broker) error {
	if v := b.minimumVersion(); v != "1.2" && v != "1.3" {
		return fmt.Errorf("spec.tls.minimumVersion is %q; set it to 1.2 or 1.3", v)
	}
	for _, group := range b.keyExchangeGroups() {
		if group == "" || strings.Trim(group, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
			return fmt.Errorf("spec.tls.keyExchangeGroups has %q; a group name has only letters and digits, such as X25519MLKEM768", group)
		}
	}
	return nil
}

// mosquittoConfig is Mosquitto's configuration for the Broker. The
// mutual TLS listener refuses a client with no certificate from the
// signer in the TLS handshake, and names each client by the common name
// of its certificate, system:serviceaccount:<namespace>:<name>, so no
// client on it is anonymous and Mosquitto's log names the client. A
// plaintext listener accepts any client, because it is for a device that
// cannot present a certificate.
//
// The file does not set per_listener_settings. With it, Mosquitto
// 2.1.4 publishes no bridge's state message on the local broker, and
// the operator reads each Bridge's state from that message (plan 02).
// So allow_anonymous applies to every listener, and it is true only
// when the plaintext listener exists. The TLS listener still requires a
// certificate.
func mosquittoConfig(b *broker) string {
	tlsVersion := "tlsv1.3"
	if b.minimumVersion() == "1.2" {
		tlsVersion = "tlsv1.2"
	}
	lines := []string{
		fmt.Sprintf("# mqtt-operator writes this file for the Broker %s/%s.", b.Namespace, b.Name),
	}
	if b.Spec.Storage == nil {
		// A retained message is kept in memory only. Each client
		// publishes its retained state again when it reconnects.
		lines = append(lines, "persistence false")
	} else {
		lines = append(lines,
			// Mosquitto writes its whole database at each autosave and
			// when it stops on SIGTERM, which is how the kubelet and the
			// reloader stop it. So the interval limits only what an
			// unclean end loses, such as an OOM kill or the loss of the
			// node: the changes of the last minute (plan 07).
			"persistence true",
			"persistence_location "+dataDir+"/",
			"autosave_interval 60",
			// Mosquitto saves the session of each bridge, and never
			// expires the session of a bridge that is in the file. A
			// renamed bridge keeps its local client ID, and so its
			// session (bridges.go). A bridge that left the file while
			// Mosquitto was stopped, such as a Bridge deleted in a change
			// that the reloader applies with a restart, keeps its session
			// in the file, and the session queues the messages of its
			// topics. This setting expires such a session, and any
			// client's persistent session, a week after it was last
			// connected (plan 07).
			"persistent_client_expiration 7d",
		)
	}
	lines = append(lines,
		"log_dest stdout",
		// Mosquitto checks the publisher of a retained message again
		// before it delivers the message to a new subscriber. The
		// publisher of a bridge's state is the bridge's local client,
		// and the check refuses it a write under $SYS/broker/bridges/,
		// so the operator would get no retained state when it
		// subscribes. Mosquitto refuses each client's publish under
		// $SYS when it arrives, so no client's message is retained
		// there to check again. The broker has no ACL that could
		// change after a message is retained.
		"check_retain_source false",
		fmt.Sprintf("allow_anonymous %t", b.Spec.PlaintextPort != nil),
		"",
		fmt.Sprintf("listener %d", b.port()),
		"certfile "+certificateDir+"/"+certificateFile,
		"keyfile "+certificateDir+"/"+keyFile,
		"cafile "+trustDir+"/"+trustFile,
		"require_certificate true",
		"use_identity_as_username true",
		"tls_version "+tlsVersion,
	)
	if b.Spec.PlaintextPort != nil {
		lines = append(lines, "", fmt.Sprintf("listener %d", *b.Spec.PlaintextPort))
	}
	// Mosquitto reads each file of the directory whose name ends in
	// .conf, at start and again on each SIGHUP. Mosquitto has no
	// setting that includes one file, and the only such file in the
	// directory is the copy of bridges.conf (reloader.go).
	lines = append(lines, "", "include_dir "+loadedDir)
	return strings.Join(lines, "\n") + "\n"
}

// opensslConfig sets the key exchange groups and the lowest TLS version
// for every TLS connection in the broker's process. Mosquitto has no
// setting for the groups, and OpenSSL reads this file through
// OPENSSL_CONF when the process starts.
func opensslConfig(b *broker) string {
	return strings.Join([]string{
		"# mqtt-operator writes this file for the Broker " + b.Namespace + "/" + b.Name + ".",
		"openssl_conf = openssl_init",
		"[openssl_init]",
		"ssl_conf = ssl_module",
		"[ssl_module]",
		"system_default = system_default_section",
		"[system_default_section]",
		"Groups = " + strings.Join(b.keyExchangeGroups(), ":"),
		"MinProtocol = TLSv" + b.minimumVersion(),
	}, "\n") + "\n"
}

func renderService(b *broker, meta metav1.ObjectMeta) *corev1.Service {
	ports := []corev1.ServicePort{{
		Name: tlsPortName, Port: b.port(), TargetPort: intstr.FromString(tlsPortName), Protocol: corev1.ProtocolTCP,
	}}
	if b.Spec.PlaintextPort != nil {
		ports = append(ports, corev1.ServicePort{
			Name: plaintextPortName, Port: *b.Spec.PlaintextPort, TargetPort: intstr.FromString(plaintextPortName),
			Protocol: corev1.ProtocolTCP,
		})
	}
	return &corev1.Service{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: meta,
		Spec: corev1.ServiceSpec{Selector: map[string]string{brokerLabel: b.Name}, Ports: ports},
	}
}

// The resources of the containers when the Broker states none. A broker
// with a few dozen clients uses a few MiB, and TLS adds a buffer for
// each connection. There is no CPU limit, because a throttled broker
// delays every message.
func defaultBrokerResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("16Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")},
	}
}

func reloaderResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1m"), corev1.ResourceMemory: resource.MustParse("8Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("32Mi")},
	}
}

// renderStatefulSet builds the broker's StatefulSet. size is the size
// of the Broker's volume, or nil for a Broker with no storage.
//
// A StatefulSet never runs two pods of one ordinal, so with one replica
// it stops the old pod before it starts the new one, and two brokers
// never serve the Service at once. Two Mosquittos with the same bridges
// would take over each other's bridge sessions on the remote end. It
// also does not replace a pod on a node that stopped answering until
// that pod is gone from the API server (plan 07).
func renderStatefulSet(b *broker, meta metav1.ObjectMeta, settings settings, config *corev1.ConfigMap, trusted []string,
	size *resource.Quantity) *appsv1.StatefulSet {
	// Both containers run one image, because the reloader is a script
	// for the BusyBox shell of the Mosquitto image (reloader.go).
	image := settings.mosquittoImage
	if b.Spec.Image != "" {
		image = b.Spec.Image
	}
	resources := defaultBrokerResources()
	if b.Spec.Resources != nil {
		resources = *b.Spec.Resources
	}
	ports := []corev1.ContainerPort{{Name: tlsPortName, ContainerPort: b.port(), Protocol: corev1.ProtocolTCP}}
	if b.Spec.PlaintextPort != nil {
		ports = append(ports, corev1.ContainerPort{Name: plaintextPortName, ContainerPort: *b.Spec.PlaintextPort, Protocol: corev1.ProtocolTCP})
	}
	restricted := &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
	certificateMount := corev1.VolumeMount{Name: "certificate", MountPath: certificateDir, ReadOnly: true}
	bridgesMount := corev1.VolumeMount{Name: "bridges", MountPath: bridgesDir, ReadOnly: true}
	loadedMount := corev1.VolumeMount{Name: "loaded", MountPath: loadedDir}
	mosquittoMounts := []corev1.VolumeMount{
		{Name: "config", MountPath: configDir, ReadOnly: true},
		certificateMount,
		{Name: "trust", MountPath: trustDir, ReadOnly: true},
		bridgesMount,
		loadedMount,
	}
	var claims []corev1.PersistentVolumeClaim
	if size != nil {
		// The StatefulSet controller creates the claim data-<broker>-0
		// from this template, and each later pod mounts the same claim.
		// The pod's fsGroup makes the volume writable by the mosquitto
		// user.
		mosquittoMounts = append(mosquittoMounts, corev1.VolumeMount{Name: dataVolume, MountPath: dataDir})
		claim := corev1.PersistentVolumeClaim{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
			ObjectMeta: metav1.ObjectMeta{Name: dataVolume},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: *size}},
			},
		}
		if b.Spec.Storage.StorageClassName != "" {
			claim.Spec.StorageClassName = new(b.Spec.Storage.StorageClassName)
		}
		claims = append(claims, claim)
	}
	expiration := settings.certificates.MaxExpirationSeconds()
	trustedNames := slices.Sorted(slices.Values(trusted))
	return &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: meta,
		Spec: appsv1.StatefulSetSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{brokerLabel: b.Name}},
			// With OrderedReady, the StatefulSet controller waits for a
			// pod that is not ready before it replaces it, so a template
			// whose pod never becomes ready, such as an image with no
			// BusyBox, would block the template that fixes it. With one
			// replica, Parallel changes nothing else.
			PodManagementPolicy:  appsv1.ParallelPodManagement,
			VolumeClaimTemplates: claims,
			// A deleted Broker leaves its claim, as a deleted Redis of
			// redis-operator does, so a Broker created again with the same
			// name finds its retained messages. A person deletes the claim
			// to delete them.
			PersistentVolumeClaimRetentionPolicy: &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{brokerLabel: b.Name, managedByLabel: managedByValue},
					Annotations: map[string]string{
						configHashAnnotation: hashOf(config.Data),
						trustedAnnotation:    strings.Join(trustedNames, ","),
					},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName:           b.Name,
					AutomountServiceAccountToken: new(false),
					// With no class, the pod takes the cluster's default
					// priority, as any pod does.
					PriorityClassName: b.Spec.PriorityClassName,
					// The reloader signals Mosquitto's process, so the
					// containers share one process namespace. Both run as
					// the mosquitto user, which may signal its own process
					// with no capability.
					ShareProcessNamespace: new(true),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(mosquittoUser)), RunAsGroup: new(int64(mosquittoUser)),
						// The kubelet gives the files of each volume this
						// group, so the certificate's key can be readable
						// by the group alone.
						FSGroup:        new(int64(mosquittoUser)),
						RunAsNonRoot:   new(true),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Containers: []corev1.Container{
						{
							Name:  mosquittoContainer,
							Image: image,
							// The image's entrypoint starts as root to change
							// the owner of its directories, which fails when
							// the container drops every capability, so the
							// pod runs mosquitto directly, after a copy of
							// its bridges (reloader.go).
							//
							// TODO: Run mosquitto with no copy when a
							// Mosquitto release fixes bridge__reload(). The
							// copy is a workaround for its faults (plan 04).
							Command: []string{"/bin/sh", "-c", kubeletEscaped(mosquittoScript)},
							Env:     []corev1.EnvVar{{Name: "OPENSSL_CONF", Value: configDir + "/" + opensslConfigFile}},
							Ports:   ports,
							ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
								Exec: &corev1.ExecAction{Command: listeningProbe(ports)},
							}},
							Resources:       resources,
							SecurityContext: restricted,
							VolumeMounts:    mosquittoMounts,
						},
						{
							Name:  reloaderContainer,
							Image: image,
							// The kubelet writes a renewed certificate into
							// one directory and a changed Secret of bridges
							// into the other. The reloader copies the
							// bridges into the third, and Mosquitto reads
							// the certificate and the copy again on SIGHUP
							// (reloader.go).
							Command: []string{"/bin/sh", "-c", kubeletEscaped(reloaderScript), reloaderContainer,
								certificateDir, bridgesDir, loadedDir},
							Resources:       reloaderResources(),
							SecurityContext: restricted,
							VolumeMounts:    []corev1.VolumeMount{certificateMount, bridgesMount, loadedMount},
						},
					},
					Volumes: []corev1.Volume{
						{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
							LocalObjectReference: corev1.LocalObjectReference{Name: b.Name},
						}}},
						{Name: "certificate", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
							DefaultMode: new(int32(0o440)),
							Sources: []corev1.VolumeProjection{{PodCertificate: &corev1.PodCertificateProjection{
								SignerName:           signerName,
								KeyType:              brokerKeyType,
								MaxExpirationSeconds: &expiration,
								CertificateChainPath: certificateFile,
								KeyPath:              keyFile,
							}}},
						}}},
						// The digest of this Secret is not in the pod
						// template, so a changed Bridge does not replace
						// the pod. The reloader signals Mosquitto when the
						// kubelet writes the change.
						{Name: "bridges", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
							SecretName: secrets.name(b), DefaultMode: new(int32(0o440)),
						}}},
						// The copy of bridges.conf that Mosquitto reads.
						// It contains the passwords of the Secret, so it
						// is in memory, as the Secret's volume is, and
						// never on the node's disk. A Secret has at most
						// 1 MiB, and during a copy the directory has the
						// copy and the next one.
						//
						// TODO: Remove this volume when a Mosquitto
						// release fixes bridge__reload(). The copy is a
						// workaround for its faults (plan 04).
						{Name: "loaded", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
							Medium: corev1.StorageMediumMemory, SizeLimit: new(resource.MustParse("2Mi")),
						}}},
						{Name: "trust", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
							Sources: []corev1.VolumeProjection{{ClusterTrustBundle: &corev1.ClusterTrustBundleProjection{
								SignerName:    new(signerName),
								LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{bundleLabel: bundleLabelValue}},
								Path:          trustFile,
							}}},
						}}},
					},
				},
			},
		},
	}
}

// listeningProbe is the command of the readiness probe of Mosquitto's
// container. It succeeds when the pod's network namespace has a socket
// in the LISTEN state on each of the ports, and it reads the sockets
// from the kernel's tables in /proc. A TCP probe would connect to the
// mutual TLS listener and close before a TLS handshake, and Mosquitto
// logs an OpenSSL error and a protocol error for each such connection.
// Mosquitto opens its listeners one after the other, so the command
// checks each port. The tables write a port in four hexadecimal digits
// and the LISTEN state as 0A, and a listening socket has no remote
// port. grep -s ignores /proc/net/tcp6 on a node with IPv6 turned off.
// The command runs in the Mosquitto image's BusyBox shell.
func listeningProbe(ports []corev1.ContainerPort) []string {
	checks := make([]string, 0, len(ports))
	for _, port := range ports {
		checks = append(checks, fmt.Sprintf("grep -qsE '^ *[0-9]+: [0-9A-F]+:%04X [0-9A-F]+:0000 0A ' /proc/net/tcp /proc/net/tcp6", port.ContainerPort))
	}
	return []string{"/bin/sh", "-c", strings.Join(checks, " && ")}
}

// hashOf is a short digest of a value's JSON, for an annotation that
// changes when the value changes.
func hashOf(value any) string {
	body, _ := json.Marshal(value)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:8])
}

// brokerAddress is the address of a managed Broker's listener, in the
// form a client reads: mqtts:// for mutual TLS and mqtt:// for
// plaintext.
func brokerAddress(b *broker, scheme string, port int32) string {
	return fmt.Sprintf("%s://%s.%s.svc:%d", scheme, b.Name, b.Namespace, port)
}
