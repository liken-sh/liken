//! `GET /state` of the programs that run in a pod for the operator and the screen: one line
//! of JSON now, after each change, and in every heartbeat.

use bytes::Bytes;
use futures::stream;
use http::{Method, Request, Response, StatusCode, header};
use http_body_util::combinators::UnsyncBoxBody;
use http_body_util::{BodyExt, Full, StreamBody};
use hyper::body::{Frame, Incoming};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use rustix::io::Errno;
use std::convert::Infallible;
use std::io;
use std::pin::Pin;
use std::sync::Arc;
use std::task::{Context, Poll, ready};
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncWrite, ReadBuf};
use tokio::net::{TcpListener, TcpStream};
use tokio::sync::watch;
use tokio::task::JoinSet;
use tokio::time::{Sleep, sleep, timeout};

/// How often a reader gets a line when nothing changes, so that it notices a connection that
/// is dead.
const HEARTBEAT: Duration = Duration::from_secs(1);

/// How long a reader can take nothing before its connection ends.
const STUCK_READER: Duration = Duration::from_secs(5);

/// How long the listener rests after a failure that can pass, such as too many open files.
const ACCEPT_AGAIN: Duration = Duration::from_millis(100);

/// What a program says about itself.
pub trait Source: Send + Sync + 'static {
    /// The state now, without a line break.
    fn line(&self) -> String;

    /// Changes whenever the state does.
    fn changes(&self) -> watch::Receiver<()>;
}

type Body = UnsyncBoxBody<Bytes, Infallible>;

/// Answers the requests of a listener. It returns why the listener can't go on.
pub async fn serve(listener: TcpListener, source: Arc<impl Source>) -> io::Error {
    let answer = move |request: Request<Incoming>| std::future::ready(answer(&request, &source));
    accept(listener, answer).await
}

/// Reports whether a listener can go on after a failure.
fn passes(error: &io::Error) -> bool {
    let errno = error.raw_os_error().map(Errno::from_raw_os_error);
    matches!(
        errno,
        Some(
            Errno::INTR
                | Errno::MFILE
                | Errno::NFILE
                | Errno::CONNRESET
                | Errno::CONNABORTED
                | Errno::AGAIN
                | Errno::TIMEDOUT
        )
    )
}

/// Returns the next connection. A line goes out at once then, as in Go. Without the option, the
/// kernel keeps it until the reader confirms the line before, and that can take 40 ms.
async fn next(listener: &TcpListener) -> io::Result<TcpStream> {
    let (stream, _) = listener.accept().await?;
    // It fails only when the reader has left already.
    let _ = stream.set_nodelay(true);
    Ok(stream)
}

/// Gives each connection of a listener a task of its own. It returns why the listener can't go
/// on.
pub(crate) async fn accept<F, A, B>(listener: TcpListener, answer: F) -> io::Error
where
    F: Fn(Request<Incoming>) -> A + Clone + Send + Sync + 'static,
    A: Future<Output = Response<B>> + Send + 'static,
    B: http_body::Body<Data = Bytes> + Send + 'static,
    B::Error: Into<Box<dyn std::error::Error + Send + Sync>>,
{
    let mut readers = JoinSet::new();
    loop {
        tokio::select! {
            connection = next(&listener) => match connection {
                Ok(stream) => {
                    readers.spawn(attend(stream, answer.clone()));
                }
                Err(error) if passes(&error) => sleep(ACCEPT_AGAIN).await,
                Err(error) => return error,
            },
            Some(_) = readers.join_next() => {}
        }
    }
}

/// Answers the requests of one connection.
pub(crate) async fn attend<F, A, B>(
    stream: impl AsyncRead + AsyncWrite + Unpin + Send + 'static,
    answer: F,
) where
    F: Fn(Request<Incoming>) -> A,
    A: Future<Output = Response<B>>,
    B: http_body::Body<Data = Bytes> + 'static,
    B::Error: Into<Box<dyn std::error::Error + Send + Sync>>,
{
    let answer = service_fn(|request| {
        let answer = answer(request);
        async move { Ok::<_, Infallible>(answer.await) }
    });
    // An error is about a reader that left.
    let _ = http1::Builder::new()
        .timer(TokioTimer::new())
        .header_read_timeout(STUCK_READER)
        .serve_connection(TokioIo::new(Patient::new(stream)), answer)
        .await;
}

fn answer<B>(request: &Request<B>, source: &Arc<impl Source>) -> Response<Body> {
    let short = |status, text: &'static str| {
        let mut answer = Response::new(Full::from(text).boxed_unsync());
        *answer.status_mut() = status;
        answer
    };
    if request.uri().path() != "/state" {
        return short(StatusCode::NOT_FOUND, "404 page not found\n");
    }
    if request.method() != Method::GET {
        let mut answer = short(StatusCode::METHOD_NOT_ALLOWED, "");
        let allowed = header::HeaderValue::from_static("GET");
        answer.headers_mut().insert(header::ALLOW, allowed);
        return answer;
    }
    let first = (Arc::clone(source), source.changes(), true);
    let lines = stream::unfold(first, |(source, mut changes, is_first)| async move {
        if !is_first {
            // The result is the same when the time is over, and the program ends when its
            // state can't change any more.
            let _ = timeout(HEARTBEAT, changes.changed()).await;
        }
        changes.mark_unchanged();
        let line = Bytes::from(source.line() + "\n");
        Some((Ok(Frame::data(line)), (source, changes, false)))
    });
    let mut answer = Response::new(StreamBody::new(lines).boxed_unsync());
    let kind = header::HeaderValue::from_static("application/x-ndjson");
    answer.headers_mut().insert(header::CONTENT_TYPE, kind);
    answer
}

/// A connection that fails when its reader takes nothing for `STUCK_READER`. Without that, a
/// reader whose network is gone would keep it until the kernel gives up.
struct Patient<S> {
    stream: S,
    stuck: Option<Pin<Box<Sleep>>>,
}

impl<S> Patient<S> {
    fn new(stream: S) -> Self {
        Self {
            stream,
            stuck: None,
        }
    }

    fn judge<T>(
        &mut self,
        result: Poll<io::Result<T>>,
        context: &mut Context<'_>,
    ) -> Poll<io::Result<T>> {
        if result.is_ready() {
            self.stuck = None;
            return result;
        }
        let stuck = self
            .stuck
            .get_or_insert_with(|| Box::pin(sleep(STUCK_READER)));
        ready!(stuck.as_mut().poll(context));
        Poll::Ready(Err(io::ErrorKind::TimedOut.into()))
    }
}

impl<S: AsyncRead + Unpin> AsyncRead for Patient<S> {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        buffer: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.stream).poll_read(context, buffer)
    }
}

impl<S: AsyncWrite + Unpin> AsyncWrite for Patient<S> {
    fn poll_write(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        bytes: &[u8],
    ) -> Poll<io::Result<usize>> {
        let result = Pin::new(&mut self.stream).poll_write(context, bytes);
        self.judge(result, context)
    }

    fn poll_flush(mut self: Pin<&mut Self>, context: &mut Context<'_>) -> Poll<io::Result<()>> {
        let result = Pin::new(&mut self.stream).poll_flush(context);
        self.judge(result, context)
    }

    fn poll_shutdown(mut self: Pin<&mut Self>, context: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.stream).poll_shutdown(context)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt, DuplexStream, duplex};
    use tokio::time::Instant;

    struct Counter(watch::Sender<()>, std::sync::atomic::AtomicUsize);

    impl Source for Counter {
        fn line(&self) -> String {
            let count = self.1.load(std::sync::atomic::Ordering::Relaxed);
            format!("{{\"count\":{count}}}")
        }
        fn changes(&self) -> watch::Receiver<()> {
            self.0.subscribe()
        }
    }

    fn answers(
        source: &Arc<Counter>,
    ) -> impl Fn(Request<Incoming>) -> std::future::Ready<Response<Body>> + use<> {
        let source = Arc::clone(source);
        move |request| std::future::ready(answer(&request, &source))
    }

    /// Sends a request, and returns the connection with the source of the state.
    async fn ask(request: &str, room: usize) -> (DuplexStream, Arc<Counter>) {
        let source = Arc::new(Counter(watch::Sender::new(()), 0.into()));
        let (mut here, there) = duplex(room);
        tokio::spawn(attend(there, answers(&source)));
        let request = format!("{request} HTTP/1.1\r\nHost: x\r\n\r\n");
        here.write_all(request.as_bytes()).await.unwrap();
        (here, source)
    }

    async fn read(stream: &mut DuplexStream) -> String {
        let mut bytes = vec![0; 1024];
        let length = stream.read(&mut bytes).await.unwrap();
        String::from_utf8(bytes[..length].to_vec()).unwrap()
    }

    #[tokio::test]
    async fn no_line_waits_in_the_kernel() {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let reader = TcpStream::connect(listener.local_addr().unwrap());
        let (reader, stream) = tokio::join!(reader, next(&listener));
        assert!(reader.is_ok());
        assert!(stream.unwrap().nodelay().unwrap());
    }

    /// The kubelet starts the program again then. With too many open files it goes on.
    #[tokio::test]
    async fn a_listener_that_is_gone_ends_the_program() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        listener.set_nonblocking(true).unwrap();
        let same =
            std::net::TcpStream::from(std::os::fd::OwnedFd::from(listener.try_clone().unwrap()));
        same.shutdown(std::net::Shutdown::Both).unwrap();
        let source = Arc::new(Counter(watch::Sender::new(()), 0.into()));
        let ended = serve(TcpListener::from_std(listener).unwrap(), source).await;
        assert_eq!(ended.raw_os_error(), Some(Errno::INVAL.raw_os_error()));
        assert!(passes(&Errno::MFILE.into()));
    }

    #[tokio::test(start_paused = true)]
    async fn the_state_is_only_read() {
        for (request, status) in [
            ("POST /state", "405 Method Not Allowed\r\nallow: GET"),
            ("GET /", "404 Not Found"),
        ] {
            let (mut stream, _source) = ask(request, 4096).await;
            let answer = read(&mut stream).await;
            assert!(
                answer.starts_with(&format!("HTTP/1.1 {status}")),
                "{answer}"
            );
        }
    }

    #[tokio::test(start_paused = true)]
    async fn a_line_comes_now_after_each_change_and_each_second() {
        let (mut stream, source) = ask("GET /state", 4096).await;
        let began = Instant::now();
        let first = read(&mut stream).await;
        assert!(
            first.contains("content-type: application/x-ndjson"),
            "{first}"
        );
        assert!(first.contains("{\"count\":0}\n"), "{first}");
        source.1.store(1, std::sync::atomic::Ordering::Relaxed);
        source.0.send_replace(());
        assert!(read(&mut stream).await.contains("{\"count\":1}\n"));
        assert_eq!(began.elapsed(), Duration::ZERO);
        assert!(read(&mut stream).await.contains("{\"count\":1}\n"));
        assert_eq!(began.elapsed(), HEARTBEAT);
    }

    #[tokio::test(start_paused = true)]
    async fn a_reader_that_takes_nothing_loses_its_connection() {
        let (stream, source) = ask("GET /state", 512).await;
        sleep(Duration::from_secs(60)).await;
        assert_eq!(Arc::strong_count(&source), 1, "nobody serves it any more");
        drop(stream);
    }

    #[tokio::test(start_paused = true)]
    async fn a_client_that_says_nothing_loses_its_connection() {
        let source = Arc::new(Counter(watch::Sender::new(()), 0.into()));
        let (_here, there) = duplex(512);
        let began = Instant::now();
        attend(there, answers(&source)).await;
        assert_eq!(began.elapsed(), STUCK_READER);
    }
}
