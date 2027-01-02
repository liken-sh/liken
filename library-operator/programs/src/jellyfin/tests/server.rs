//! How long the webhook server keeps a connection.

use std::time::Duration;

use serde_json::Value;
use tokio::io::{AsyncReadExt, AsyncWriteExt, DuplexStream};
use tokio::runtime::Builder;
use tokio::time::{Instant, sleep};

use super::super::server::connection;
use super::Rig;

const WELL: &[u8] = b"GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n";

/// Runs a client of the server. The clock goes on by itself whenever both of them wait.
fn with_client(client: impl AsyncFnOnce(DuplexStream)) {
    let webhook = Rig::new(Value::Null).role.webhook.clone();
    let runtime = Builder::new_current_thread()
        .enable_time()
        .start_paused(true)
        .build()
        .unwrap();
    runtime.block_on(async {
        let (near, far) = tokio::io::duplex(4096);
        tokio::spawn(async { drop(connection(far, webhook).await) });
        client(near).await;
    });
}

/// Reads one answer without a body.
async fn is_well(stream: &mut DuplexStream) {
    let mut answer = Vec::new();
    while !answer.ends_with(b"\r\n\r\n") {
        answer.push(stream.read_u8().await.unwrap());
    }
    assert!(answer.starts_with(b"HTTP/1.1 200 OK\r\n"));
}

/// Returns how long the server keeps the connection from now on, in seconds.
async fn kept(stream: &mut DuplexStream) -> u64 {
    let began = Instant::now();
    let _ = stream.read_to_end(&mut Vec::new()).await;
    began.elapsed().as_secs()
}

#[test]
fn a_connection_stays_between_two_requests() {
    with_client(async |mut stream| {
        for _ in 0..3 {
            stream.write_all(WELL).await.unwrap();
            is_well(&mut stream).await;
            sleep(Duration::from_secs(60)).await;
        }
        assert_eq!(kept(&mut stream).await, 60);
    });
}

#[test]
fn a_request_that_has_begun_has_ten_seconds() {
    with_client(async |mut stream| {
        stream.write_all(WELL).await.unwrap();
        is_well(&mut stream).await;
        sleep(Duration::from_secs(60)).await;
        stream.write_all(&WELL[..9]).await.unwrap();
        sleep(Duration::from_secs(6)).await;
        stream.write_all(&WELL[9..20]).await.unwrap();
        assert_eq!(kept(&mut stream).await, 4);
    });
}

#[test]
fn a_connection_without_a_request_has_ten_seconds() {
    with_client(async |mut stream| assert_eq!(kept(&mut stream).await, 10));
}

#[test]
fn a_body_has_no_limit() {
    with_client(async |mut stream| {
        let head = b"POST /webhook HTTP/1.1\r\nHost: x\r\nContent-Length: 2\r\n\r\n{";
        stream.write_all(head).await.unwrap();
        sleep(Duration::from_secs(30)).await;
        // The webhook can't read an event that isn't one of Jellyfin's.
        stream.write_all(b"!").await.unwrap();
        let mut answer = [0; 12];
        stream.read_exact(&mut answer).await.unwrap();
        assert_eq!(&answer, b"HTTP/1.1 400");
    });
}
