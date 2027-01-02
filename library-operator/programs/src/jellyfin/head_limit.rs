//! The limit for the head of a request. hyper has one too, and it begins when hyper waits for a
//! request. So it also ends a connection on which the client sends its next request later.

use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll, ready};
use std::time::Duration;

use tokio::io::{AsyncRead, ReadBuf};
use tokio::time::{Instant, Sleep, sleep};

/// What one connection is doing.
#[derive(Clone, Copy, PartialEq, Eq)]
enum State {
    /// The client sent no part of the next request.
    Idle,
    /// The head of a request is on its way.
    Head,
    /// The server has the head, and answers.
    Answer,
}

/// Tells the limit of a connection when the server has a head, and when it has answered.
#[derive(Clone)]
pub struct Progress(Arc<Mutex<State>>);

impl Progress {
    fn set(&self, state: State) {
        *self.0.lock().unwrap_or_else(PoisonError::into_inner) = state;
    }

    fn state(&self) -> State {
        *self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Runs the answer to a request whose head is here.
    pub async fn answering<T>(&self, answer: impl Future<Output = T>) -> T {
        self.set(State::Answer);
        let answer = answer.await;
        self.set(State::Idle);
        answer
    }
}

/// What a client sends, which ends with an error when a head takes longer than the limit.
pub struct HeadLimit<R> {
    from: R,
    progress: Progress,
    limit: Duration,
    late: Pin<Box<Sleep>>,
}

impl<R> HeadLimit<R> {
    /// The first head has the limit from now on, so a client that connects and sends nothing
    /// doesn't stay.
    pub fn new(from: R, limit: Duration) -> (Self, Progress) {
        let progress = Progress(Arc::new(Mutex::new(State::Head)));
        let limited = HeadLimit {
            from,
            progress: progress.clone(),
            limit,
            late: Box::pin(sleep(limit)),
        };
        (limited, progress)
    }
}

impl<R: AsyncRead + Unpin> AsyncRead for HeadLimit<R> {
    fn poll_read(
        mut self: Pin<&mut Self>,
        context: &mut Context<'_>,
        buffer: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        let this = &mut *self;
        let before = buffer.filled().len();
        if this.progress.state() == State::Head && this.late.as_mut().poll(context).is_ready() {
            return Poll::Ready(Err(io::ErrorKind::TimedOut.into()));
        }
        ready!(Pin::new(&mut this.from).poll_read(context, buffer))?;
        if buffer.filled().len() > before && this.progress.state() == State::Idle {
            this.progress.set(State::Head);
            this.late.as_mut().reset(Instant::now() + this.limit);
        }
        Poll::Ready(Ok(()))
    }
}
