//! The questions over HTTP. A question is a `POST` of its JSON to the
//! path with its name, and `GET /ready` answers once the server can.

use std::convert::Infallible;
use std::sync::Arc;
use std::time::Duration;

use http_body_util::{BodyExt, Full, Limited};
use hyper::body::{Bytes, Incoming};
use hyper::header::{ALLOW, CONTENT_TYPE, HeaderValue};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Method, Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use hyper_util::server::graceful::GracefulShutdown;
use serde_json::Value;
use tokio::net::UnixListener;
use tokio::task::JoinSet;

use crate::question::short;
use crate::sky::{Failure, Sky};

/// The largest question, in bytes. The longest list of targets and the
/// longest horizon fit with every number written in full.
const LARGEST_QUESTION: usize = 1 << 20;

/// How long a client can take to send a question, first its head and then
/// its body. A question comes over a Unix socket from the same machine, so
/// this is long. It is shorter than [`LONGEST_STOP`], so a client that sent
/// half of a question doesn't hold up a stop.
const LONGEST_READ: Duration = Duration::from_secs(5);

/// How long a stop waits for the answers in progress. The kubelet kills a
/// container 30 seconds after it asks it to stop.
const LONGEST_STOP: Duration = Duration::from_secs(10);

/// Serves every connection to the listener until `stop` ends, and then
/// finishes the answers in progress.
pub async fn serve(sky: Arc<Sky>, listener: UnixListener, stop: impl Future<Output = ()>) {
    let connections = GracefulShutdown::new();
    tokio::pin!(stop);
    loop {
        tokio::select! {
            accepted = listener.accept() => match accepted {
                Ok((stream, _)) => {
                    let sky = Arc::clone(&sky);
                    let service = service_fn(move |request| {
                        let sky = Arc::clone(&sky);
                        async move { Ok::<_, Infallible>(answer(sky, request).await) }
                    });
                    let connection = http1::Builder::new()
                        .timer(TokioTimer::new())
                        .header_read_timeout(LONGEST_READ)
                        .serve_connection(TokioIo::new(stream), service);
                    let connection = connections.watch(connection);
                    // An error here is a client that went away.
                    tokio::spawn(async move { let _ = connection.await; });
                }
                Err(error) => {
                    // The process is out of file descriptors, or of memory.
                    // The pause gives the open connections time to end.
                    eprintln!("sky: accepting a connection: {error}");
                    tokio::time::sleep(Duration::from_millis(100)).await;
                }
            },
            () = &mut stop => break,
        }
    }
    drop(listener);
    if tokio::time::timeout(LONGEST_STOP, connections.shutdown())
        .await
        .is_err()
    {
        eprintln!("sky: stopped with an answer still in progress after {LONGEST_STOP:?}");
    }
}

async fn answer(sky: Arc<Sky>, request: Request<Incoming>) -> Response<Full<Bytes>> {
    let name = request.uri().path().trim_start_matches('/').to_string();
    let method = if name == "ready" {
        Method::GET
    } else {
        Method::POST
    };
    if request.method() != method {
        let error = format!(
            "/{} takes {method}, and this was a {}",
            short(&name),
            short(request.method().as_str())
        );
        let mut refused = line(StatusCode::METHOD_NOT_ALLOWED, &error);
        let allow = HeaderValue::from_str(method.as_str());
        refused
            .headers_mut()
            .extend(allow.map(|method| (ALLOW, method)));
        return refused;
    }
    if name == "ready" {
        return line(StatusCode::OK, "ready");
    }
    let body = Limited::new(request.into_body(), LARGEST_QUESTION).collect();
    let question = match tokio::time::timeout(LONGEST_READ, body).await {
        Ok(Ok(body)) => body.to_bytes(),
        Err(_) => {
            let error = format!("the question did not end within {LONGEST_READ:?}");
            return line(StatusCode::REQUEST_TIMEOUT, &error);
        }
        Ok(Err(error)) => {
            let error = format!("reading a question of at most {LARGEST_QUESTION} bytes: {error}");
            return line(StatusCode::PAYLOAD_TOO_LARGE, &error);
        }
    };
    let asked = name.clone();
    match compute(move || sky.ask(&asked, &question)).await {
        Ok(answer) => {
            let json = HeaderValue::from_static("application/json");
            respond(StatusCode::OK, json, answer.to_string())
        }
        Err(error @ Failure::Refused(_)) => line(StatusCode::BAD_REQUEST, &error.to_string()),
        Err(error @ Failure::Unknown) => line(StatusCode::NOT_FOUND, &error.to_string()),
        Err(error @ Failure::Internal(_)) => {
            eprintln!("sky: answering /{name}: {error}");
            line(StatusCode::INTERNAL_SERVER_ERROR, &error.to_string())
        }
    }
}

/// Computes an answer on one of the blocking threads. An answer from the
/// ephemerides is a sum of many thousands of terms for each hour of a
/// night, and one thread serves all the connections, so it must not do that
/// itself.
///
/// hyper drops this future when the client goes away. The set then takes a
/// question that is still waiting for a thread out of the queue. One that
/// has started runs to its end.
async fn compute(
    question: impl FnOnce() -> Result<Value, Failure> + Send + 'static,
) -> Result<Value, Failure> {
    let mut set = JoinSet::new();
    set.spawn_blocking(question);
    match set.join_next().await {
        Some(Ok(answer)) => answer,
        // The panic's own message is in the log already.
        Some(Err(panic)) => Err(Failure::Internal(panic.to_string())),
        None => Err(Failure::Internal("no thread took the question".into())),
    }
}

/// A response of one line of text.
fn line(status: StatusCode, text: &str) -> Response<Full<Bytes>> {
    let plain = HeaderValue::from_static("text/plain; charset=utf-8");
    respond(status, plain, format!("{}\n", text.replace('\n', " ")))
}

fn respond(status: StatusCode, content: HeaderValue, body: String) -> Response<Full<Bytes>> {
    let mut response = Response::new(Full::new(body.into()));
    *response.status_mut() = status;
    response.headers_mut().insert(CONTENT_TYPE, content);
    response
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;

    use super::*;

    #[test]
    fn a_question_whose_client_left_before_its_turn_is_not_computed() {
        let runtime = tokio::runtime::Builder::new_current_thread()
            .max_blocking_threads(1)
            .build()
            .unwrap();
        let (release, busy) = mpsc::channel::<()>();
        let (computed, order) = mpsc::channel();
        runtime.block_on(async {
            // The first question has the only thread until it is released.
            let first = tokio::spawn(compute(move || {
                let _ = busy.recv();
                Ok(Value::Null)
            }));
            let note = |name: &'static str| {
                let computed = computed.clone();
                move || {
                    let _ = computed.send(name);
                    Ok(Value::Null)
                }
            };
            let mut left = Box::pin(compute(note("left")));
            tokio::select! {
                biased;
                _ = &mut left => panic!("the thread was free"),
                () = tokio::task::yield_now() => {}
            }
            drop(left);
            let stayed = tokio::spawn(compute(note("stayed")));
            tokio::task::yield_now().await;
            release.send(()).unwrap();
            first.await.unwrap().unwrap();
            stayed.await.unwrap().unwrap();
        });
        assert_eq!(order.try_iter().collect::<Vec<_>>(), ["stayed"]);
    }

    #[test]
    fn a_panic_is_a_failure_of_the_server() {
        let runtime = tokio::runtime::Builder::new_current_thread()
            .build()
            .unwrap();
        let answer = runtime.block_on(compute(|| panic!("a fault")));
        assert!(matches!(answer, Err(Failure::Internal(_))), "{answer:?}");
    }
}
