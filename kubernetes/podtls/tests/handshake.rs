//! Handshakes between the server and clients of each kind, in memory.

use podtls::authority::{Authority, CaKey, Leaf};
use podtls::{PodTls, service_account_uri};
use rustls::crypto::SupportedKxGroup;
use rustls::crypto::aws_lc_rs::kx_group;
use rustls::pki_types::ServerName;
use rustls::version::{TLS12, TLS13};
use rustls::{ClientConfig, SupportedProtocolVersion};
use std::fs;
use std::sync::Arc;
use tokio::io::{AsyncReadExt, AsyncWriteExt, duplex};
use tokio_rustls::TlsConnector;

const SERVER: &str = "node-1.display-capture";

fn api() -> String {
    service_account_uri("display.liken.sh", "liken-system", "display-api")
}

/// A server with a leaf of the CA, whose caller is display-api.
fn server(ca: &Authority) -> PodTls {
    PodTls::new(
        ca.write_credentials("server.pem", &Leaf::serving(SERVER)),
        ca.write_trust(),
        api(),
    )
}

/// The client of display-api, with a leaf of the CA.
fn caller(ca: &Authority) -> Arc<ClientConfig> {
    let leaf = ca.write_credentials("client.pem", &Leaf::client(&[&api()]));
    ca.client(Some(&leaf), &[kx_group::X25519MLKEM768], &[&TLS13])
}

/// Makes one connection. It returns the key exchange group and what the client read, or why
/// the server refused the client, or else why the client refused the server.
async fn connect(
    server: &PodTls,
    client: Arc<ClientConfig>,
    name: &'static str,
) -> Result<(&'static str, String), String> {
    let (near, far) = duplex(64 << 10);
    let serve = async {
        let (mut stream, group) = server.accept(far).await.map_err(|why| why.to_string())?;
        stream.write_all(b"captured").await.expect("writing");
        stream.shutdown().await.expect("closing");
        Ok::<_, String>(group)
    };
    let call = async {
        let name = ServerName::try_from(name).expect("a name");
        let mut stream = TlsConnector::from(client).connect(name, near).await?;
        let mut read = String::new();
        stream.read_to_string(&mut read).await?;
        Ok::<_, std::io::Error>(read)
    };
    let (group, read) = tokio::join!(serve, call);
    Ok((
        group?,
        read.map_err(|error| format!("the client: {error}"))?,
    ))
}

#[tokio::test]
async fn a_ca_of_either_key_completes_the_handshake_with_each_hybrid_group() {
    let groups: [(&'static dyn SupportedKxGroup, &str); 3] = [
        (kx_group::X25519MLKEM768, "X25519MLKEM768"),
        (kx_group::SECP256R1MLKEM768, "SecP256r1MLKEM768"),
        (kx_group::SECP384R1MLKEM1024, "SecP384r1MLKEM1024"),
    ];
    for key in [CaKey::MlDsa87, CaKey::EcdsaP384] {
        let ca = Authority::new(key);
        let server = server(&ca);
        let leaf = ca.write_credentials("client.pem", &Leaf::client(&[&api()]));
        for (group, name) in groups {
            let client = ca.client(Some(&leaf), &[group], &[&TLS13]);
            let got = connect(&server, client, SERVER).await;
            assert_eq!(
                got,
                Ok((name, "captured".to_string())),
                "{key:?} and {name}"
            );
        }
    }
}

/// The client of one refusal: what its leaf says, and which CA signed it.
async fn refused(leaf: Option<Leaf>, own_ca: bool) -> String {
    let ca = Authority::new(CaKey::MlDsa87);
    let other = Authority::new(CaKey::MlDsa87);
    let signer = if own_ca { &ca } else { &other };
    let leaf = leaf.map(|leaf| signer.write_credentials("client.pem", &leaf));
    let client = ca.client(leaf.as_deref(), &[kx_group::X25519MLKEM768], &[&TLS13]);
    connect(&server(&ca), client, SERVER)
        .await
        .expect_err("the server admitted the client")
}

#[tokio::test]
async fn a_client_with_no_leaf_is_refused() {
    assert_eq!(refused(None, true).await, "peer sent no certificates");
}

#[tokio::test]
async fn a_leaf_of_another_ca_is_refused() {
    let why = refused(Some(Leaf::client(&[&api()])), false).await;
    assert!(
        why.contains("UnknownIssuer") || why.contains("BadSignature"),
        "{why}"
    );
}

#[tokio::test]
async fn a_leaf_of_another_service_account_is_refused() {
    let media = service_account_uri("display.liken.sh", "liken-system", "media-api");
    let why = refused(Some(Leaf::client(&[&media])), true).await;
    assert!(why.contains("ApplicationVerificationFailure"), "{why}");
}

#[tokio::test]
async fn a_leaf_of_the_same_name_in_another_namespace_is_refused() {
    let kiosk = service_account_uri("display.liken.sh", "kiosk", "display-api");
    let why = refused(Some(Leaf::client(&[&kiosk])), true).await;
    assert!(why.contains("ApplicationVerificationFailure"), "{why}");
}

#[tokio::test]
async fn a_leaf_with_a_second_uri_is_refused() {
    let second = "spiffe://display.liken.sh/ns/kiosk/sa/viewer";
    for uris in [[api().as_str(), second], [second, api().as_str()]] {
        let why = refused(Some(Leaf::client(&uris)), true).await;
        assert!(why.contains("ApplicationVerificationFailure"), "{why}");
    }
}

#[tokio::test]
async fn a_leaf_with_no_uri_is_refused() {
    let why = refused(Some(Leaf::client(&[])), true).await;
    assert!(why.contains("ApplicationVerificationFailure"), "{why}");
}

#[tokio::test]
async fn a_serving_leaf_is_refused_as_a_clients() {
    let leaf = Leaf {
        serving: true,
        ..Leaf::client(&[&api()])
    };
    let why = refused(Some(leaf), true).await;
    assert!(why.contains("extended key usage"), "{why}");
}

#[tokio::test]
async fn an_expired_leaf_is_refused() {
    let leaf = Leaf {
        expired: true,
        ..Leaf::client(&[&api()])
    };
    let why = refused(Some(leaf), true).await;
    assert!(why.to_lowercase().contains("expired"), "{why}");
}

/// Connects with a client that offers only what the server doesn't have.
async fn offers(
    groups: &[&'static dyn SupportedKxGroup],
    versions: &[&'static SupportedProtocolVersion],
) -> String {
    let ca = Authority::new(CaKey::MlDsa87);
    let leaf = ca.write_credentials("client.pem", &Leaf::client(&[&api()]));
    let client = ca.client(Some(&leaf), groups, versions);
    connect(&server(&ca), client, SERVER)
        .await
        .expect_err("the server admitted the client")
}

#[tokio::test]
async fn a_client_with_only_classical_groups_is_refused() {
    let why = offers(&[kx_group::X25519, kx_group::SECP384R1], &[&TLS13]).await;
    assert!(why.contains("NoKxGroupsInCommon"), "{why}");
}

#[tokio::test]
async fn a_client_with_only_tls_1_2_is_refused() {
    let why = offers(&[kx_group::X25519], &[&TLS12]).await;
    assert!(
        why.contains("Tls13RequiredForQuic")
            || why.contains("SupportedVersionsExtensionRequired")
            || why.contains("Tls12"),
        "{why}"
    );
}

/// A capture server of one node can't answer for another one, because the client checks the
/// name in its leaf.
#[tokio::test]
async fn the_server_presents_the_name_of_its_own_node() {
    let ca = Authority::new(CaKey::MlDsa87);
    let why = connect(&server(&ca), caller(&ca), "node-2.display-capture").await;
    let why = why.expect_err("the client accepted another node");
    assert!(
        why.contains("BadCertificate") || why.contains("CertificateUnknown"),
        "{why}"
    );
}

#[tokio::test]
async fn a_client_that_trusts_another_ca_refuses_the_server() {
    let ca = Authority::new(CaKey::MlDsa87);
    let other = Authority::new(CaKey::MlDsa87);
    let why = connect(&server(&ca), caller(&other), SERVER).await;
    assert!(why.is_err(), "the client accepted a server of another CA");
}

#[tokio::test]
async fn the_next_handshake_reads_the_files_that_the_kubelet_replaced() {
    let ca = Authority::new(CaKey::MlDsa87);
    let next = Authority::new(CaKey::MlDsa87);
    let server = server(&ca);
    connect(&server, caller(&ca), SERVER)
        .await
        .expect("the first CA");

    fs::write(
        ca.path("server.pem"),
        next.credentials(&Leaf::serving(SERVER)),
    )
    .expect("writing");
    fs::write(ca.path("trust.pem"), ca.trust() + &next.trust()).expect("writing");

    connect(&server, caller(&next), SERVER)
        .await
        .expect("the next CA");
}

/// A session that a client resumes would skip the check of its certificate.
#[tokio::test]
async fn a_second_connection_of_one_client_is_checked_again() {
    let ca = Authority::new(CaKey::MlDsa87);
    let server = server(&ca);
    let client = caller(&ca);
    connect(&server, client.clone(), SERVER)
        .await
        .expect("the first connection");

    fs::write(ca.path("trust.pem"), Authority::new(CaKey::MlDsa87).trust()).expect("writing");

    let why = connect(&server, client, SERVER).await;
    assert!(
        why.is_err(),
        "the server resumed a session of a CA that it trusts no more"
    );
}

#[tokio::test(start_paused = true)]
async fn a_client_that_sends_nothing_is_refused_after_ten_seconds() {
    let ca = Authority::new(CaKey::EcdsaP384);
    let (near, far) = duplex(1024);
    let why = server(&ca)
        .accept(far)
        .await
        .expect_err("a handshake with nobody");
    drop(near);
    assert_eq!(
        why.to_string(),
        "the client didn't complete the handshake within 10 seconds"
    );
}

/// The files that a server can't use, and what the refusal says.
#[tokio::test]
async fn a_server_without_its_files_says_which_one_it_lacks() {
    let ca = Authority::new(CaKey::EcdsaP384);
    let good = server(&ca);
    assert!(good.has_leaf());
    let key = ca.credentials(&Leaf::serving(SERVER));
    let (key, leaf) = key.split_at(key.find("-----BEGIN CERT").expect("a leaf"));
    let other = ca.credentials(&Leaf::serving(SERVER));
    let other = &other[other.find("-----BEGIN CERT").expect("a leaf")..];
    for (file, contents, want) in [
        ("server.pem", "", "credential bundle"),
        ("server.pem", key, "it has no certificate"),
        ("server.pem", leaf, "credential bundle"),
        ("server.pem", &format!("{key}{other}"), "KeyMismatch"),
        ("trust.pem", "", "it has no CA certificate"),
        (
            "trust.pem",
            "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
            "trust bundle",
        ),
    ] {
        let server = server(&ca);
        fs::write(ca.path(file), contents).expect("writing");
        let (_near, far) = duplex(1024);
        let why = server
            .accept(far)
            .await
            .expect_err("a handshake")
            .to_string();
        assert!(why.contains(want), "{why}");
        assert_eq!(server.has_leaf(), file == "trust.pem");
    }
    let missing = PodTls::new(
        "/nonexistent/credentials.pem",
        "/nonexistent/trust.pem",
        api(),
    );
    let (_near, far) = duplex(1024);
    let why = missing
        .accept(far)
        .await
        .expect_err("a handshake")
        .to_string();
    assert!(
        why.contains("/nonexistent/trust.pem: No such file"),
        "{why}"
    );
}

#[tokio::test]
async fn the_listener_serves_the_caller_and_reports_each_handshake() {
    let ca = Authority::new(CaKey::MlDsa87);
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0")
        .await
        .expect("listening");
    let address = listener.local_addr().expect("an address");
    let (said, mut heard) = tokio::sync::mpsc::unbounded_channel();
    let seen = move |outcome: Result<&'static str, &podtls::Refused>| {
        let _ = said.send(outcome.map_err(ToString::to_string));
    };
    tokio::spawn(podtls::serve(
        listener,
        Arc::new(server(&ca)),
        seen,
        async |mut stream| {
            stream.write_all(b"captured").await.expect("writing");
            stream.shutdown().await.expect("closing");
        },
    ));

    // A client that only connects holds nobody up.
    let _idle = tokio::net::TcpStream::connect(address)
        .await
        .expect("connecting");
    let stream = tokio::net::TcpStream::connect(address)
        .await
        .expect("connecting");
    let name = ServerName::try_from(SERVER).expect("a name");
    let mut stream = TlsConnector::from(caller(&ca))
        .connect(name, stream)
        .await
        .expect("a handshake");
    let mut read = String::new();
    stream.read_to_string(&mut read).await.expect("reading");
    assert_eq!(read, "captured");
    assert_eq!(heard.recv().await, Some(Ok("X25519MLKEM768")));

    drop(
        tokio::net::TcpStream::connect(address)
            .await
            .expect("connecting"),
    );
    assert!(heard.recv().await.expect("a result").is_err());
}
