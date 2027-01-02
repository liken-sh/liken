//! The listener.

use http_body_util::Full;
use hyper::body::{Bytes, Incoming};
use hyper::header::{CONTENT_TYPE, HeaderValue};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use std::convert::Infallible;
use std::time::Duration;
use tokio::net::TcpListener;

/// How long a client can take for the head of a request, and how long its connection can stay
/// without one. Prometheus sends the next scrape on the same connection.
const WAIT: Duration = Duration::from_secs(120);

/// How long the server waits after an accept that failed. The usual cause is that the process has
/// no free file descriptor, and then the next accept fails at once too.
const ACCEPT_RETRY: Duration = Duration::from_millis(100);

/// Serves the probes and the metrics until the caller drops the future. `scrape` writes the text
/// of a scrape, and `ready` says whether the program can do its work now.
pub async fn serve<S, R>(listener: TcpListener, scrape: S, ready: R)
where
    S: Fn() -> String + Clone + Send + 'static,
    R: Fn() -> bool + Clone + Send + 'static,
{
    loop {
        let Ok((stream, _)) = listener.accept().await else {
            tokio::time::sleep(ACCEPT_RETRY).await;
            continue;
        };
        let (scrape, ready) = (scrape.clone(), ready.clone());
        tokio::spawn(async move {
            let service = service_fn(move |request: Request<Incoming>| {
                let response = answer(request.uri().path(), &scrape, &ready);
                async move { Ok::<_, Infallible>(response) }
            });
            let _ = http1::Builder::new()
                .timer(TokioTimer::new())
                .header_read_timeout(WAIT)
                .serve_connection(TokioIo::new(stream), service)
                .await;
        });
    }
}

fn answer(
    path: &str,
    scrape: impl Fn() -> String,
    ready: impl Fn() -> bool,
) -> Response<Full<Bytes>> {
    const PLAIN: &str = "text/plain; charset=utf-8";
    let (status, kind, body) = match path {
        "/healthz" => (StatusCode::OK, PLAIN, "ok\n".to_string()),
        "/readyz" if ready() => (StatusCode::OK, PLAIN, "ok\n".to_string()),
        "/readyz" => (
            StatusCode::SERVICE_UNAVAILABLE,
            PLAIN,
            "not ready\n".to_string(),
        ),
        "/metrics" => (
            StatusCode::OK,
            "text/plain; version=0.0.4; charset=utf-8",
            scrape(),
        ),
        _ => (
            StatusCode::NOT_FOUND,
            PLAIN,
            "404 page not found\n".to_string(),
        ),
    };
    let mut response = Response::new(Full::from(body));
    *response.status_mut() = status;
    response
        .headers_mut()
        .insert(CONTENT_TYPE, HeaderValue::from_static(kind));
    response
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpStream;

    async fn get(path: &str, ready: bool) -> String {
        let listener = TcpListener::bind("127.0.0.1:0").await.expect("listening");
        let address = listener.local_addr().expect("the address");
        tokio::spawn(serve(listener, || "films 3\n".to_string(), move || ready));
        let mut stream = TcpStream::connect(address).await.expect("connecting");
        let request = format!("GET {path} HTTP/1.1\r\nHost: here\r\nConnection: close\r\n\r\n");
        stream.write_all(request.as_bytes()).await.expect("sending");
        let mut answer = String::new();
        stream.read_to_string(&mut answer).await.expect("reading");
        answer
    }

    #[tokio::test]
    async fn each_path_has_its_answer() {
        for (path, ready, status, body) in [
            ("/healthz", false, "200 OK", "ok\n"),
            ("/readyz", true, "200 OK", "ok\n"),
            ("/readyz", false, "503 Service Unavailable", "not ready\n"),
            ("/metrics", true, "200 OK", "films 3\n"),
            ("/films", true, "404 Not Found", "404 page not found\n"),
        ] {
            let answer = get(path, ready).await;
            let end = format!("\r\n\r\n{body}");
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}\r\n")),
                "{path}: {answer}"
            );
            assert!(answer.ends_with(&end), "{path}: {answer}");
        }
    }
}
