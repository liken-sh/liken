//! The server on its two ports: captures over mutual TLS, and the metrics over plain HTTP.

use display_capture::{serve, settings::Settings};
use podtls::authority::{Authority, CaKey, Leaf};
use rustls::crypto::aws_lc_rs::kx_group::X25519MLKEM768;
use rustls::pki_types::ServerName;
use rustls::version::TLS13;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};
use tokio_rustls::{TlsConnector, rustls};

const API: &str = "spiffe://display.liken.sh/ns/liken-system/sa/display-api";
const NODE: &str = "node-1.display-capture";

/// A server with the files that the kubelet writes, and no compositor.
struct Running {
    ca: Authority,
    captures: String,
    metrics: String,
}

async fn listener() -> (TcpListener, String) {
    let listener = TcpListener::bind("127.0.0.1:0").await.expect("listening");
    let address = listener.local_addr().expect("the address").to_string();
    (listener, address)
}

async fn start() -> Running {
    let ca = Authority::new(CaKey::MlDsa87);
    let mut settings = Settings::read(|_| None);
    settings.credentials = ca.write_credentials("credentials.pem", &Leaf::serving(NODE));
    settings.trust = ca.write_trust();
    settings.socket = ca.path("wayland-capture");
    settings.devices = ca.path("devices");
    let (captures, capture_address) = listener().await;
    let (probes, metrics) = listener().await;
    tokio::spawn(serve(settings, captures, Some(probes)));
    Running {
        ca,
        captures: capture_address,
        metrics,
    }
}

async fn exchange(mut stream: impl AsyncRead + AsyncWrite + Unpin, path: &str) -> String {
    let request = format!("GET {path} HTTP/1.1\r\nHost: here\r\nConnection: close\r\n\r\n");
    stream.write_all(request.as_bytes()).await.expect("sending");
    let mut answer = String::new();
    stream.read_to_string(&mut answer).await.expect("reading");
    answer
}

#[tokio::test]
async fn the_api_gets_an_answer_and_another_client_gets_none() {
    let running = start().await;
    let own = running
        .ca
        .write_credentials("api.pem", &Leaf::client(&[API]));
    let client = running.ca.client(Some(&own), &[X25519MLKEM768], &[&TLS13]);
    let name = ServerName::try_from(NODE).expect("a name");
    let stream = TcpStream::connect(&running.captures)
        .await
        .expect("connecting");
    let stream = TlsConnector::from(client)
        .connect(name.clone(), stream)
        .await
        .expect("a handshake");
    let answer = exchange(stream, "/screens/DP-1").await;
    assert!(
        answer.starts_with("HTTP/1.1 503 Service Unavailable\r\n"),
        "{answer}"
    );
    assert!(
        answer.contains(r#""reason":"CompositorUnavailable""#),
        "{answer}"
    );

    let client = running.ca.client(None, &[X25519MLKEM768], &[&TLS13]);
    let stream = TcpStream::connect(&running.captures)
        .await
        .expect("connecting");
    // In TLS 1.3 the client learns only with its first read that the server refused it.
    if let Ok(mut stream) = TlsConnector::from(client).connect(name, stream).await {
        assert!(stream.read_u8().await.is_err());
    }

    let metrics = TcpStream::connect(&running.metrics)
        .await
        .expect("connecting");
    let scrape = exchange(metrics, "/metrics").await;
    for series in [
        r#"display_tls_handshakes_total{group="X25519MLKEM768",listener="capture"} 1"#,
        r#"display_tls_handshake_failures_total{listener="capture"} 1"#,
        r#"display_capture_failures_total{reason="compositor"} 1"#,
        r#"display_capture_conversion{graph="software"} 1"#,
        "display_capture_ready 1",
    ] {
        assert!(scrape.contains(series), "{series} is not in\n{scrape}");
    }
}

#[tokio::test]
async fn the_server_is_ready_while_it_has_its_leaf() {
    let running = start().await;
    let ready = async || {
        let stream = TcpStream::connect(&running.metrics)
            .await
            .expect("connecting");
        exchange(stream, "/readyz").await
    };
    assert!(ready().await.starts_with("HTTP/1.1 200 OK\r\n"));
    std::fs::remove_file(running.ca.path("credentials.pem")).expect("removing the leaf");
    assert!(
        ready()
            .await
            .starts_with("HTTP/1.1 503 Service Unavailable\r\n")
    );
}
