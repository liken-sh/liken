//! The way from a pod to an API server with TLS, over a socket of this machine.

use crate::seconds;
use bytes::Bytes;
use http::{Request, Response, Version};
use http_body_util::Full;
use hyper::body::Incoming;
use hyper::service::service_fn;
use hyper_util::rt::{TokioExecutor, TokioIo};
use hyper_util::server::conn::auto;
use recording::Song;
use rustls::NamedGroup;
use rustls::pki_types::{PrivateKeyDer, PrivatePkcs8KeyDer};
use std::path::Path;
use std::sync::{Arc, Mutex};
use studio_control::cluster::{InCluster, Options, Selection, Watch};
use tokio::net::TcpListener;
use tokio_rustls::TlsAcceptor;

/// What the API server saw of a request.
#[derive(Debug, Clone)]
struct Got {
    token: String,
    program: String,
    version: Version,
    group: Option<NamedGroup>,
    is_watch: bool,
}

struct Server {
    address: String,
    got: Arc<Mutex<Vec<Got>>>,
}

/// Starts an API server without objects, and writes the CA of its certificate.
async fn serve(credentials: &Path) -> Server {
    let made = rcgen::generate_simple_self_signed(vec!["127.0.0.1".to_string()]).unwrap();
    std::fs::write(credentials.join("ca.crt"), made.cert.pem()).unwrap();
    let key = PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(made.signing_key.serialize_der()));
    let provider = Arc::new(rustls::crypto::aws_lc_rs::default_provider());
    let mut tls = rustls::ServerConfig::builder_with_provider(provider)
        .with_safe_default_protocol_versions()
        .unwrap()
        .with_no_client_auth()
        .with_single_cert(vec![made.cert.der().clone()], key)
        .unwrap();
    tls.alpn_protocols = vec![b"h2".to_vec(), b"http/1.1".to_vec()];

    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = listener.local_addr().unwrap().to_string();
    let got = Arc::new(Mutex::new(Vec::new()));
    let list = Arc::clone(&got);
    tokio::spawn(async move {
        let acceptor = TlsAcceptor::from(Arc::new(tls));
        loop {
            let (stream, _) = listener.accept().await.unwrap();
            let Ok(stream) = acceptor.accept(stream).await else {
                continue;
            };
            let group = stream
                .get_ref()
                .1
                .negotiated_key_exchange_group()
                .map(|group| group.name());
            let list = Arc::clone(&list);
            let answer = service_fn(move |request: Request<Incoming>| {
                list.lock().unwrap().push(Got {
                    token: request.headers()["authorization"]
                        .to_str()
                        .unwrap()
                        .to_string(),
                    program: request.headers()["user-agent"]
                        .to_str()
                        .unwrap()
                        .to_string(),
                    version: request.version(),
                    group,
                    is_watch: request
                        .uri()
                        .query()
                        .is_some_and(|query| query.contains("watch=true")),
                });
                let body = r#"{"metadata": {"resourceVersion": "7"}, "items": []}"#;
                async move { Ok::<_, String>(Response::new(Full::new(Bytes::from(body)))) }
            });
            tokio::spawn(async move {
                auto::Builder::new(TokioExecutor::new())
                    .serve_connection(TokioIo::new(stream), answer)
                    .await
            });
        }
    });
    Server { address, got }
}

fn pod(server: &Server, credentials: &Path) -> InCluster {
    InCluster {
        server: server.address.clone(),
        credentials: credentials.to_path_buf(),
    }
}

#[tokio::test]
async fn it_reads_the_token_again_for_each_request() {
    let directory = tempfile::tempdir().unwrap();
    let server = serve(directory.path()).await;
    let cluster = pod(&server, directory.path()).connect().unwrap();
    for token in ["first", "second"] {
        std::fs::write(directory.path().join("token"), token).unwrap();
        let songs: Vec<Song> = cluster.list("music").await.unwrap();
        assert!(songs.is_empty());
    }
    let got = server.got.lock().unwrap().clone();
    let tokens: Vec<_> = got.iter().map(|got| got.token.as_str()).collect();
    assert_eq!(tokens, ["Bearer first", "Bearer second"]);
    assert!(got.iter().all(|got| got.version == Version::HTTP_11));
    // The API server names it in its audit log and in managedFields.
    let is_named = |got: &Got| got.program.starts_with("studio-control/");
    assert!(got.iter().all(is_named), "{got:?}");
    assert!(
        got.iter()
            .all(|got| got.group == Some(NamedGroup::X25519MLKEM768))
    );
}

/// HTTP/2 has the pings that find out that a connection is dead.
#[tokio::test]
async fn its_watches_use_http_2() {
    let directory = tempfile::tempdir().unwrap();
    let server = serve(directory.path()).await;
    std::fs::write(directory.path().join("token"), "token").unwrap();
    let cluster = pod(&server, directory.path()).connect().unwrap();
    let (wake, mut woken) = tokio::sync::mpsc::unbounded_channel();
    let _watch = Watch::<Song>::start(
        &cluster,
        Selection::namespace("music"),
        Options::default(),
        move || _ = wake.send(()),
        |_| (),
    );
    while !server.got.lock().unwrap().iter().any(|got| got.is_watch) {
        woken.recv().await.unwrap();
        tokio::task::yield_now().await;
    }
    let got = server.got.lock().unwrap().clone();
    assert!(
        got.iter().all(|got| got.version == Version::HTTP_2),
        "{got:?}"
    );
}

#[tokio::test]
async fn it_trusts_only_the_ca_of_the_cluster() {
    let (one, other) = (tempfile::tempdir().unwrap(), tempfile::tempdir().unwrap());
    let server = serve(one.path()).await;
    serve(other.path()).await;
    std::fs::write(other.path().join("token"), "token").unwrap();
    let cluster = pod(&server, other.path()).connect().unwrap();
    let failure = cluster.list::<Song>("music").await.unwrap_err();
    assert_eq!(failure.status(), 0);
    assert!(failure.to_string().contains("certificate"), "{failure}");
    assert!(server.got.lock().unwrap().is_empty());
}

/// Something that takes connections and says nothing, such as a proxy without its server.
#[tokio::test(start_paused = true)]
async fn a_handshake_has_a_limit() {
    let directory = tempfile::tempdir().unwrap();
    serve(directory.path()).await;
    std::fs::write(directory.path().join("token"), "token").unwrap();
    let silent = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let pod = InCluster {
        server: silent.local_addr().unwrap().to_string(),
        credentials: directory.path().to_path_buf(),
    };
    let (say, mut said) = tokio::sync::mpsc::unbounded_channel();
    let began = tokio::time::Instant::now();
    let _watch = Watch::<Song>::start(
        &pod.connect().unwrap(),
        Selection::namespace("music"),
        Options::default(),
        || (),
        move |line| _ = say.send(line),
    );
    let line = said.recv().await.unwrap();
    assert!(line.contains("no connection within 10 s"), "{line}");
    assert!(began.elapsed() <= seconds(11), "{:?}", began.elapsed());
}

#[tokio::test]
async fn it_says_which_file_is_missing() {
    let directory = tempfile::tempdir().unwrap();
    let server = Server {
        address: "127.0.0.1:1".into(),
        got: Arc::default(),
    };
    let error = |pod: InCluster| pod.connect().map(|_| ()).unwrap_err();
    assert!(error(pod(&server, directory.path())).starts_with("reading service account CA: "));
    std::fs::write(directory.path().join("ca.crt"), "nothing").unwrap();
    assert!(error(pod(&server, directory.path())).ends_with("ca.crt contains no certificates"));

    serve(directory.path()).await;
    let cluster = pod(&server, directory.path()).connect().unwrap();
    let failure = cluster.list::<Song>("music").await.unwrap_err();
    assert!(
        failure
            .to_string()
            .contains("reading service account token"),
        "{failure}"
    );
}
