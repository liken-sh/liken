// The tests make their CAs and certificates with rcgen, and run a broker
// with rustls on a socket of this process. The broker completes the TLS
// handshake and answers the MQTT CONNECT, which is enough to see what the
// client offered and which certificate it presented.

use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::path::Path;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::mpsc;
use std::time::Duration;

use rcgen::{
    BasicConstraints, CertificateParams, CertifiedIssuer, DnType, ExtendedKeyUsagePurpose, IsCa,
    KeyPair, PKCS_ECDSA_P384_SHA384,
};
use rustls::server::{Acceptor, WebPkiClientVerifier};
use rustls::{
    NamedGroup, RootCertStore, ServerConfig, ServerConnection, StreamOwned,
    SupportedProtocolVersion,
};

use super::*;
use crate::Reader;
use crate::wiring::{Remote, Wiring};

/// A CA that signs the broker's certificate and the client's.
struct Ca {
    issuer: CertifiedIssuer<'static, KeyPair>,
}

impl Ca {
    fn new(name: &str) -> Self {
        let mut params =
            CertificateParams::new(Vec::<String>::new()).expect("making the CA's parameters");
        params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
        params.distinguished_name.push(DnType::CommonName, name);
        let key = KeyPair::generate_for(&PKCS_ECDSA_P384_SHA384).expect("making the CA's key");
        let issuer =
            CertifiedIssuer::self_signed(params, key).expect("signing the CA's certificate");
        Self { issuer }
    }

    fn pem(&self) -> String {
        self.issuer.pem()
    }

    fn der(&self) -> CertificateDer<'static> {
        self.issuer.der().clone()
    }

    /// A certificate for `names`, with an ECDSA P-384 key, the key type of
    /// the pod certificates that `media-operator` requests.
    fn issue(&self, names: &[&str], usage: ExtendedKeyUsagePurpose) -> Leaf {
        let names: Vec<String> = names.iter().map(|name| name.to_string()).collect();
        let mut params = CertificateParams::new(names).expect("making a certificate's parameters");
        params.extended_key_usages = vec![usage];
        let key =
            KeyPair::generate_for(&PKCS_ECDSA_P384_SHA384).expect("making a certificate's key");
        let certificate = params
            .signed_by(&key, &self.issuer)
            .expect("signing a certificate");
        Leaf {
            der: certificate.der().clone(),
            pem: certificate.pem(),
            key,
        }
    }
}

struct Leaf {
    der: CertificateDer<'static>,
    pem: String,
    key: KeyPair,
}

impl Leaf {
    fn key_der(&self) -> PrivateKeyDer<'static> {
        PrivateKeyDer::try_from(self.key.serialize_der()).expect("reading the key's DER")
    }
}

/// A directory of the test's own, which the test deletes when it ends.
struct Scratch {
    path: PathBuf,
}

impl Scratch {
    fn new() -> Self {
        static NEXT: AtomicUsize = AtomicUsize::new(0);
        let path = std::env::temp_dir().join(format!(
            "media-screen-tls-{}-{}",
            std::process::id(),
            NEXT.fetch_add(1, Ordering::SeqCst)
        ));
        // The CA is in a directory of its own, as the trust volume is.
        std::fs::create_dir_all(path.join("trust")).expect("making the test's directory");
        Self { path }
    }

    fn files(&self) -> Files {
        Files {
            bundle: self.path.join("credentialbundle.pem"),
            authority: self.path.join("trust").join("ca.crt"),
        }
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

fn write(path: &Path, contents: &str) {
    std::fs::write(path, contents)
        .unwrap_or_else(|error| panic!("writing {}: {error}", path.display()));
}

/// Writes the client's key and certificate as the kubelet writes them.
fn present(files: &Files, leaf: &Leaf) {
    write(&files.bundle, &bundle(leaf));
}

/// A credential bundle: the key as a PKCS #8 `PRIVATE KEY` block, then the
/// certificate.
fn bundle(leaf: &Leaf) -> String {
    format!("{}{}", leaf.key.serialize_pem(), leaf.pem)
}

fn provider() -> Arc<CryptoProvider> {
    Arc::new(rustls::crypto::aws_lc_rs::default_provider())
}

/// What the broker saw in one handshake.
#[derive(Debug)]
struct Handshake {
    /// The key exchange groups of the ClientHello, in the client's order.
    groups: Vec<NamedGroup>,
    client_certificate: Option<CertificateDer<'static>>,
}

/// A broker that takes TLS with `certificate`, and asks each client for a
/// certificate that `client_ca` signed. For each connection, it sends the
/// result of the handshake on the returned receiver. It then waits for the
/// test to send on the returned sender before it closes the connection, so
/// the test can change the client's files before the client connects again.
fn tls_broker(
    certificate: &Leaf,
    client_ca: &Ca,
    versions: &[&'static SupportedProtocolVersion],
) -> (
    u16,
    mpsc::Receiver<Result<Handshake, String>>,
    mpsc::Sender<()>,
) {
    let mut roots = RootCertStore::empty();
    roots
        .add(client_ca.der())
        .expect("adding the client CA to the broker's roots");
    let clients = WebPkiClientVerifier::builder_with_provider(Arc::new(roots), provider())
        .build()
        .expect("building the broker's client verifier");
    let config = Arc::new(
        ServerConfig::builder_with_provider(provider())
            .with_protocol_versions(versions)
            .expect("choosing the broker's TLS versions")
            .with_client_cert_verifier(clients)
            .with_single_cert(vec![certificate.der.clone()], certificate.key_der())
            .expect("giving the broker its certificate"),
    );

    let listener = TcpListener::bind("127.0.0.1:0").expect("binding the broker to a port");
    let port = listener
        .local_addr()
        .expect("reading the broker's port")
        .port();
    let (handshakes, received) = mpsc::channel();
    let (proceed, next) = mpsc::channel::<()>();
    std::thread::spawn(move || {
        for stream in listener.incoming() {
            let Ok(stream) = stream else { return };
            let result = serve(stream, Arc::clone(&config));
            let (connection, handshake) = match result {
                Ok((connection, handshake)) => (Some(connection), Ok(handshake)),
                Err(error) => (None, Err(error)),
            };
            if handshakes.send(handshake).is_err() || next.recv().is_err() {
                return;
            }
            drop(connection);
        }
    });
    (port, received, proceed)
}

/// Completes one handshake, reads the CONNECT, and answers with a CONNACK.
fn serve(
    mut stream: TcpStream,
    config: Arc<ServerConfig>,
) -> Result<(StreamOwned<ServerConnection, TcpStream>, Handshake), String> {
    stream
        .set_read_timeout(Some(Duration::from_secs(5)))
        .map_err(|error| error.to_string())?;
    let mut acceptor = Acceptor::default();
    let accepted = loop {
        acceptor
            .read_tls(&mut stream)
            .map_err(|error| error.to_string())?;
        if let Some(accepted) = acceptor.accept().map_err(|(error, _)| error.to_string())? {
            break accepted;
        }
    };
    let groups = accepted
        .client_hello()
        .named_groups()
        .unwrap_or_default()
        .to_vec();
    let connection = accepted
        .into_connection(config)
        .map_err(|(error, _)| error.to_string())?;
    let mut tls = StreamOwned::new(connection, stream);
    // The first read completes the handshake, then returns the CONNECT.
    tls.read(&mut [0_u8; 1024])
        .map_err(|error| error.to_string())?;
    let client_certificate = tls
        .conn
        .peer_certificates()
        .and_then(|chain| chain.first())
        .map(|certificate| certificate.clone().into_owned());
    tls.write_all(&[0x20, 0x02, 0x00, 0x00])
        .map_err(|error| error.to_string())?;
    tls.flush().map_err(|error| error.to_string())?;
    Ok((
        tls,
        Handshake {
            groups,
            client_certificate,
        },
    ))
}

/// Waits for the broker's next handshake, which the client starts after
/// its reconnection wait of up to 2 seconds.
fn next_handshake(
    received: &mpsc::Receiver<Result<Handshake, String>>,
) -> Result<Handshake, String> {
    received
        .recv_timeout(Duration::from_secs(10))
        .expect("the broker saw no connection in 10 seconds")
}

fn open(port: u16, files: &Files) -> Reader {
    let wiring = Wiring {
        bus_address: format!("mqtts://127.0.0.1:{port}"),
        namespace: "default".into(),
        player_name: "player-1".into(),
        status_topic: "liken/media/players/default/player-1/status".into(),
        remotes: vec![Remote {
            events: "liken/media/remotes/default/remote-1/events".into(),
            focus: "liken/media/remotes/default/remote-1/focus".into(),
        }],
        ..Wiring::default()
    };
    Reader::connect(&wiring, "media-screen-test", &[], files)
        .expect("Reader::connect returned None for an mqtts:// address")
}

/// A CA, a broker certificate for 127.0.0.1 that it signed, and a client
/// certificate that it signed, in the client's files.
struct World {
    scratch: Scratch,
    ca: Ca,
    broker: Leaf,
    client: Leaf,
}

fn world() -> World {
    let scratch = Scratch::new();
    let ca = Ca::new("media-screen test CA");
    let broker = ca.issue(&["127.0.0.1"], ExtendedKeyUsagePurpose::ServerAuth);
    let client = ca.issue(&["screen"], ExtendedKeyUsagePurpose::ClientAuth);
    let files = scratch.files();
    present(&files, &client);
    write(&files.authority, &ca.pem());
    World {
        scratch,
        ca,
        broker,
        client,
    }
}

#[test]
fn an_mqtts_client_presents_its_certificate_and_offers_the_hybrid_first() {
    let world = world();
    let (port, handshakes, _proceed) =
        tls_broker(&world.broker, &world.ca, rustls::DEFAULT_VERSIONS);

    let _reader = open(port, &world.scratch.files());
    let handshake = next_handshake(&handshakes).expect("the TLS handshake");

    assert_eq!(
        handshake.groups.first(),
        Some(&NamedGroup::X25519MLKEM768),
        "the client offered the groups {:?}, want X25519MLKEM768 first",
        handshake.groups
    );
    assert_eq!(
        handshake.client_certificate.as_ref(),
        Some(&world.client.der),
        "the broker received a client certificate other than the one in the credential bundle"
    );
}

#[test]
fn a_renewed_certificate_is_presented_on_the_next_connection() {
    let world = world();
    let files = world.scratch.files();
    let (port, handshakes, proceed) =
        tls_broker(&world.broker, &world.ca, rustls::DEFAULT_VERSIONS);

    let _reader = open(port, &files);
    let first = next_handshake(&handshakes).expect("the first TLS handshake");
    let renewed = world
        .ca
        .issue(&["screen"], ExtendedKeyUsagePurpose::ClientAuth);
    present(&files, &renewed);
    proceed.send(()).expect("closing the first connection");
    let second = next_handshake(&handshakes).expect("the second TLS handshake");

    assert_eq!(first.client_certificate.as_ref(), Some(&world.client.der));
    assert_eq!(
        second.client_certificate.as_ref(),
        Some(&renewed.der),
        "after the renewal, the client presented its first certificate again, want the renewed one"
    );
}

#[test]
fn a_rotated_ca_is_trusted_on_the_next_connection() {
    let world = world();
    let files = world.scratch.files();
    // The trust file names another CA, so the client refuses the broker.
    write(&files.authority, &Ca::new("another CA").pem());
    let (port, handshakes, proceed) =
        tls_broker(&world.broker, &world.ca, rustls::DEFAULT_VERSIONS);

    let _reader = open(port, &files);
    let refused = next_handshake(&handshakes);
    write(&files.authority, &world.ca.pem());
    proceed.send(()).expect("closing the first connection");
    let accepted = next_handshake(&handshakes);

    assert!(
        refused.is_err(),
        "the client accepted a broker that its CA file does not sign: {refused:?}"
    );
    assert!(
        accepted.is_ok(),
        "after the CA file changed, the handshake ended with {accepted:?}, want a session"
    );
}

#[test]
fn a_client_connects_to_a_broker_with_only_tls_1_2() {
    let world = world();
    let (port, handshakes, _proceed) =
        tls_broker(&world.broker, &world.ca, &[&rustls::version::TLS12]);

    let _reader = open(port, &world.scratch.files());
    let handshake = next_handshake(&handshakes).expect("the TLS 1.2 handshake");

    assert_eq!(
        handshake.client_certificate.as_ref(),
        Some(&world.client.der)
    );
}

#[test]
fn every_connection_offers_the_post_quantum_hybrid_first() {
    let scratch = Scratch::new();
    let config = client_config(&scratch.files());

    let groups: Vec<_> = config
        .crypto_provider()
        .kx_groups
        .iter()
        .map(|group| group.name())
        .collect();

    assert_eq!(
        groups.first(),
        Some(&NamedGroup::X25519MLKEM768),
        "the key exchange groups are {groups:?}"
    );
}

fn identity(files: &Files) -> Identity {
    Identity {
        bundle: files.bundle.clone(),
        provider: provider(),
    }
}

fn authority(files: &Files) -> Authority {
    Authority {
        path: files.authority.clone(),
        provider: provider(),
    }
}

#[test]
fn an_identity_with_no_bundle_presents_none() {
    let scratch = Scratch::new();
    let files = scratch.files();

    let error = identity(&files)
        .load()
        .expect_err("loading a missing bundle");

    assert!(
        error.starts_with(&format!(
            "reading the credential bundle {}: ",
            files.bundle.display()
        )),
        "the error is {error:?}"
    );
    assert!(identity(&files).resolve(&[], &[]).is_none());
}

#[test]
fn a_bundle_with_no_key_presents_none() {
    let world = world();
    let files = world.scratch.files();
    write(&files.bundle, &world.client.pem);

    let error = identity(&files)
        .load()
        .expect_err("loading a bundle with no key");

    assert!(
        error.starts_with(&format!(
            "reading the key of the credential bundle {}: ",
            files.bundle.display()
        )),
        "the error is {error:?}"
    );
}

#[test]
fn a_bundle_with_no_certificate_presents_none() {
    let world = world();
    let files = world.scratch.files();
    write(&files.bundle, &world.client.key.serialize_pem());

    let error = identity(&files)
        .load()
        .expect_err("loading a bundle with no certificate");

    assert_eq!(
        error,
        format!(
            "the credential bundle {} contains no certificate",
            files.bundle.display()
        )
    );
}

/// A PEM block whose body is not base64.
const DAMAGED_PEM: &str = "-----BEGIN CERTIFICATE-----\n!!!!\n-----END CERTIFICATE-----\n";

#[test]
fn a_bundle_with_a_damaged_certificate_presents_none() {
    let world = world();
    let files = world.scratch.files();
    write(
        &files.bundle,
        &format!("{}{DAMAGED_PEM}", world.client.key.serialize_pem()),
    );

    let error = identity(&files)
        .load()
        .expect_err("loading a bundle with a damaged certificate");

    assert!(
        error.starts_with(&format!(
            "reading the certificates of the credential bundle {}: ",
            files.bundle.display()
        )),
        "the error is {error:?}"
    );
}

#[test]
fn a_bundle_with_the_key_of_another_certificate_presents_none() {
    let world = world();
    let files = world.scratch.files();
    let other = world
        .ca
        .issue(&["screen"], ExtendedKeyUsagePurpose::ClientAuth);
    write(
        &files.bundle,
        &format!("{}{}", other.key.serialize_pem(), world.client.pem),
    );

    let error = identity(&files)
        .load()
        .expect_err("loading a bundle with the key of another certificate");

    assert!(
        error.starts_with(&format!(
            "the key in the credential bundle {} is not the key of its certificate: ",
            files.bundle.display()
        )),
        "the error is {error:?}"
    );
}

#[test]
fn an_identity_with_a_bundle_presents_the_certificate() {
    let world = world();

    let key = identity(&world.scratch.files())
        .resolve(&[], &[])
        .expect("resolving the certificate");

    assert_eq!(key.cert, std::slice::from_ref(&world.client.der));
}

/// Writes a bundle into a new directory of the volume and points `..data`
/// at it, as the kubelet's atomic writer does.
fn swap_in(volume: &Path, directory: &str, leaf: &Leaf) {
    std::fs::create_dir(volume.join(directory)).expect("making the new directory");
    write(
        &volume.join(directory).join("credentialbundle.pem"),
        &bundle(leaf),
    );
    std::os::unix::fs::symlink(directory, volume.join("..data_tmp")).expect("linking ..data_tmp");
    std::fs::rename(volume.join("..data_tmp"), volume.join("..data")).expect("swapping ..data");
}

/// The kubelet writes a projected volume as a directory of files behind the
/// symbolic link `..data`, and renews the files by pointing `..data` at a
/// new directory. One read of the bundle returns the pair from one side of
/// the swap.
#[test]
fn an_identity_reads_the_bundle_that_the_kubelet_swapped_in() {
    let world = world();
    let volume = world.scratch.path.join("certificate");
    std::fs::create_dir(&volume).expect("making the volume");
    swap_in(&volume, "..first", &world.client);
    std::os::unix::fs::symlink(
        "..data/credentialbundle.pem",
        volume.join("credentialbundle.pem"),
    )
    .expect("linking the bundle");
    let reader = Identity {
        bundle: volume.join("credentialbundle.pem"),
        provider: provider(),
    };
    let first = reader.load().expect("loading the first bundle");

    let renewed = world
        .ca
        .issue(&["screen"], ExtendedKeyUsagePurpose::ClientAuth);
    swap_in(&volume, "..renewed", &renewed);
    std::fs::remove_dir_all(volume.join("..first")).expect("deleting the first directory");
    let second = reader.load().expect("loading the renewed bundle");

    assert_eq!(first.cert, std::slice::from_ref(&world.client.der));
    assert_eq!(second.cert, std::slice::from_ref(&renewed.der));
}

fn verify(authority: &Authority, leaf: &Leaf) -> Result<ServerCertVerified, rustls::Error> {
    authority.verify_server_cert(
        &leaf.der,
        &[],
        &ServerName::try_from("127.0.0.1").expect("reading the server name"),
        &[],
        UnixTime::now(),
    )
}

/// A pod has no trust volume when its `Broker` is external and names no CA.
#[test]
fn a_broker_with_no_trust_volume_is_checked_against_the_mozilla_roots() {
    let world = world();
    let files = world.scratch.files();
    let trust = files.authority.parent().expect("the CA file's directory");
    std::fs::remove_dir_all(trust).expect("deleting the trust directory");

    let result = verify(&authority(&files), &world.broker);

    // The test CA is not one of the Mozilla roots, so the broker is refused
    // as signed by an unknown issuer, and not for a missing file.
    assert_eq!(
        result.err(),
        Some(rustls::Error::InvalidCertificate(
            rustls::CertificateError::UnknownIssuer
        ))
    );
}

/// A pod with a trust volume trusts only the CA in it. A read that finds
/// no file there refuses the broker, and the client connects again after
/// its wait, so it never falls back to the Mozilla roots.
#[test]
fn a_missing_ca_file_in_the_trust_volume_refuses_the_broker() {
    let world = world();
    let files = world.scratch.files();
    std::fs::remove_file(&files.authority).expect("deleting the CA file");

    let result = verify(&authority(&files), &world.broker);

    let Err(rustls::Error::General(message)) = result else {
        panic!(
            "verifying with no CA file in the trust volume gave {result:?}, want a General error"
        );
    };
    assert!(
        message.starts_with(&format!(
            "reading the broker's CA {}: ",
            files.authority.display()
        )),
        "the message is {message:?}"
    );
}

#[test]
fn a_ca_file_that_cannot_be_read_refuses_the_broker_and_names_the_file() {
    let world = world();
    let files = world.scratch.files();
    std::fs::remove_file(&files.authority).expect("deleting the CA file");
    std::fs::create_dir(&files.authority).expect("making a directory at the CA file's path");

    let result = verify(&authority(&files), &world.broker);

    let Err(rustls::Error::General(message)) = result else {
        panic!("verifying with a directory as the CA file gave {result:?}, want a General error");
    };
    assert!(
        message.starts_with(&format!(
            "reading the broker's CA {}: ",
            files.authority.display()
        )),
        "the message is {message:?}"
    );
}

#[test]
fn a_damaged_ca_file_refuses_the_broker_and_names_the_file() {
    let world = world();
    let files = world.scratch.files();
    write(&files.authority, DAMAGED_PEM);

    let result = verify(&authority(&files), &world.broker);

    let Err(rustls::Error::General(message)) = result else {
        panic!("verifying with a damaged CA file gave {result:?}, want a General error");
    };
    assert!(
        message.starts_with(&format!(
            "reading the broker's CA {}: ",
            files.authority.display()
        )),
        "the message is {message:?}"
    );
}

#[test]
fn a_ca_file_with_no_certificate_refuses_the_broker() {
    let world = world();
    let files = world.scratch.files();
    write(&files.authority, "");

    let result = verify(&authority(&files), &world.broker);

    assert_eq!(
        result.err(),
        Some(rustls::Error::General(format!(
            "the broker's CA {} contains no certificate",
            files.authority.display()
        )))
    );
}

#[test]
fn a_ca_file_that_signs_the_broker_accepts_it() {
    let world = world();

    let result = verify(&authority(&world.scratch.files()), &world.broker);

    assert!(result.is_ok(), "verifying the broker gave {result:?}");
}

#[test]
fn the_mounted_files_are_at_the_paths_of_the_volumes() {
    assert_eq!(
        Files::mounted(),
        Files {
            bundle: "/var/run/mqtt/certificate/credentialbundle.pem".into(),
            authority: "/var/run/mqtt/trust/ca.crt".into(),
        }
    );
}
