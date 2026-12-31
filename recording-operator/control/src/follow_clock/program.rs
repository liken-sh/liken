//! The connections of `follow-clock`: the watch of the Recorder, the socket of the
//! conductor, and `GET /state` for the operator.

use super::follower::Follower;
use crate::cluster::{Cluster, watch_one};
use crate::state_lines::{self, Source};
use recording::Recorder;
use std::io;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};
use tokio::net::{TcpListener, UnixStream};
use tokio::sync::{mpsc, watch};
use tokio::time::{Instant, sleep, timeout, timeout_at};

/// Where the conductor listens. The containers of its pod share the directory.
const SOCKET: &str = "/run/conductor/clock.sock";

/// The conductor repeats its state every 10 seconds, so a connection without a line for this
/// long is one to a program that hangs.
const SILENCE: Duration = Duration::from_secs(25);

/// The time between two attempts to connect. Nothing tells a client when a program listens
/// on a Unix socket.
const RETRY: Duration = Duration::from_secs(1);

/// How long a command can take. The socket's buffer has room for hundreds of them.
const WRITE_LIMIT: Duration = Duration::from_secs(1);

/// It has room for the 1,000 changes of the conductor.
const LONGEST_LINE: usize = 1 << 20;

/// The way to the conductor.
pub trait Conductor: Send + Sync + 'static {
    type Stream: AsyncRead + AsyncWrite + Unpin + Send;

    fn dial(&self) -> impl Future<Output = io::Result<Self::Stream>> + Send;
}

/// The socket in the conductor's pod.
pub struct Socket;

impl Conductor for Socket {
    type Stream = UnixStream;

    async fn dial(&self) -> io::Result<UnixStream> {
        UnixStream::connect(SOCKET).await
    }
}

type Time = Box<dyn Fn() -> jiff::Timestamp + Send + Sync>;
type Log = Box<dyn Fn(String) + Send + Sync>;

/// `follow-clock` with its connections.
pub struct Program {
    known: Mutex<Known>,
    changed: watch::Sender<()>,
    now: Time,
    log: Log,
}

struct Known {
    follower: Follower,
    /// Takes the lines for the conductor while there is a connection.
    commands: Option<mpsc::UnboundedSender<String>>,
}

impl Source for Program {
    fn line(&self) -> String {
        self.with(|known| known.follower.line())
    }

    fn changes(&self) -> watch::Receiver<()> {
        self.changed.subscribe()
    }
}

impl Program {
    pub fn new(
        now: impl Fn() -> jiff::Timestamp + Send + Sync + 'static,
        log: impl Fn(String) + Send + Sync + 'static,
    ) -> Self {
        Self {
            known: Mutex::new(Known {
                follower: Follower::default(),
                commands: None,
            }),
            changed: watch::Sender::new(()),
            now: Box::new(now),
            log: Box::new(log),
        }
    }

    fn with<R>(&self, act: impl FnOnce(&mut Known) -> R) -> R {
        act(&mut self.known.lock().unwrap_or_else(PoisonError::into_inner))
    }

    /// Tells the follower something, sends what it wants to say, and wakes the readers of
    /// its state.
    fn tell<R>(&self, act: impl FnOnce(&mut Follower) -> R) -> R {
        let (result, log) = self.with(|known| {
            let result = act(&mut known.follower);
            for command in known.follower.commands() {
                if let Some(commands) = &known.commands {
                    // It fails when the connection has just ended, and the next one begins
                    // with the state of the conductor.
                    let _ = commands.send(command);
                }
            }
            (result, known.follower.log())
        });
        for line in log {
            (self.log)(line);
        }
        self.changed.send_replace(());
        result
    }

    /// Takes a version of the Recorder, or nothing when there is none.
    pub fn hear_recorder(&self, recorder: Option<&Recorder>) {
        let now = (self.now)();
        self.tell(|follower| follower.hear_recorder(recorder, now));
    }

    /// Keeps a connection to the conductor, until the future is dropped.
    pub async fn follow(&self, conductor: &impl Conductor) {
        let mut last = String::new();
        loop {
            let why = self.connect(conductor).await;
            if why != last {
                (self.log)(format!("No connection to the conductor: {why}"));
                last = why;
            }
            sleep(RETRY).await;
        }
    }

    /// Reads one connection until it ends, and returns why it ended.
    async fn connect(&self, conductor: &impl Conductor) -> String {
        let mut stream = match conductor.dial().await {
            Ok(stream) => stream,
            Err(error) => return format!("connecting to {SOCKET}: {error}"),
        };
        let (send, commands) = mpsc::unbounded_channel();
        self.with(|known| known.commands = Some(send));
        let why = self.converse(&mut stream, commands).await;
        self.with(|known| known.commands = None);
        self.tell(Follower::lose_conductor);
        why
    }

    async fn converse(
        &self,
        stream: &mut (impl AsyncRead + AsyncWrite + Unpin),
        mut commands: mpsc::UnboundedReceiver<String>,
    ) -> String {
        let mut lines = Lines::default();
        let mut silent_at = Instant::now() + SILENCE;
        loop {
            tokio::select! {
                // The commands for a line go out before the next line counts.
                biased;
                Some(command) = commands.recv() => {
                    let line = command + "\n";
                    let sent = timeout(WRITE_LIMIT, stream.write_all(line.as_bytes())).await;
                    let failed = match sent {
                        Ok(Ok(())) => continue,
                        Ok(Err(error)) => error.to_string(),
                        Err(_) => "the conductor doesn't read".to_string(),
                    };
                    (self.log)(format!("Sending to the conductor failed: {failed}"));
                    return failed;
                }
                line = timeout_at(silent_at, lines.next(stream)) => {
                    let line = match line {
                        Err(_) => return format!("the conductor said nothing for {} s", SILENCE.as_secs()),
                        Ok(Err(error)) => return error.to_string(),
                        Ok(Ok(None)) => return "the conductor closed the connection".to_string(),
                        Ok(Ok(Some(line))) => line,
                    };
                    let now = (self.now)();
                    if let Err(why) = self.tell(|follower| follower.hear_conductor(&line, now)) {
                        return why;
                    }
                    silent_at = Instant::now() + SILENCE;
                }
            }
        }
    }
}

/// The lines of a connection. It keeps what it has read when `next` is dropped.
#[derive(Default)]
struct Lines {
    read: Vec<u8>,
    /// How much of `read` has no line break.
    searched: usize,
    has_ended: bool,
}

impl Lines {
    /// Returns the next line, or nothing at the end.
    async fn next(&mut self, stream: &mut (impl AsyncRead + Unpin)) -> io::Result<Option<Vec<u8>>> {
        loop {
            if let Some(found) = self.read[self.searched..]
                .iter()
                .position(|byte| *byte == b'\n')
            {
                let rest = self.read.split_off(self.searched + found + 1);
                let mut line = std::mem::replace(&mut self.read, rest);
                line.pop();
                self.searched = 0;
                return Ok(Some(line));
            }
            self.searched = self.read.len();
            if self.has_ended {
                self.searched = 0;
                return Ok(Some(std::mem::take(&mut self.read)).filter(|line| !line.is_empty()));
            }
            if self.read.len() >= LONGEST_LINE {
                return Err(io::Error::other(
                    "the conductor sent a line that is too long",
                ));
            }
            self.has_ended = stream.read_buf(&mut self.read).await? == 0;
        }
    }
}

/// Follows both sides, and serves `GET /state`. It returns why the listener can't go on, and
/// sends no stop when it ends or when the future is dropped, because the conductor goes on
/// without this program, and sends Stop itself when the pod ends.
pub async fn run(
    program: Arc<Program>,
    conductor: impl Conductor,
    cluster: &Cluster,
    (namespace, name): (&str, &str),
    listener: TcpListener,
) -> io::Error {
    let (hearing, logging) = (Arc::clone(&program), Arc::clone(&program));
    let _watch = watch_one::<Recorder>(
        cluster,
        namespace,
        name,
        move |recorder| hearing.hear_recorder(recorder.as_deref()),
        move |line| (logging.log)(line),
    );
    let follows = async {
        program.follow(&conductor).await;
        std::future::pending().await
    };
    tokio::select! {
        error = follows => error,
        error = state_lines::serve(listener, Arc::clone(&program)) => error,
    }
}
