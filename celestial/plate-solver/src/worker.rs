//! Answers each question in a process of its own.
//!
//! A search can't be stopped from another thread, and it can take minutes.
//! A process can be killed, so a question ends when its time is up or when
//! its client goes away. Its memory goes back to the system with it, and a
//! crash, such as from a catalog that changed under the process, ends one
//! question and not the server.

use std::io::{Read, Write};
use std::path::PathBuf;
use std::process::Stdio;
use std::time::Duration;

use rustix::process::{Pid, Signal, getppid, set_parent_process_death_signal};
use serde::de::DeserializeOwned;
use serde_json::Value;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::process::Command;
use tokio::sync::Semaphore;

use crate::failure::{Failure, short};
use crate::{catalog, solve, stars};

pub const QUESTIONS: [&str; 2] = ["stars", "solve"];

/// What a server answers from.
#[derive(Debug, Clone, Default)]
pub struct Sources {
    /// The directory of the frames.
    pub frames: Option<PathBuf>,
    /// The file of the catalog.
    pub catalog: Option<PathBuf>,
}

impl Sources {
    /// Answers a question in this process.
    pub fn answer(&self, name: &str, question: &[u8]) -> Result<Value, Failure> {
        let answer = match name {
            "stars" => {
                let frames = self.frames.as_ref();
                let frames = frames.ok_or_else(|| missing("--frames, so it reads no frame"))?;
                serde_json::to_value(stars::answer(frames, &parsed(question)?)?)
            }
            _ => {
                let catalog = self.catalog.as_ref();
                let catalog = catalog.ok_or_else(|| missing("--catalog, so it solves nothing"))?;
                let question = parsed(question)?;
                serde_json::to_value(solve::answer(&catalog::open(catalog)?, &question)?)
            }
        };
        answer.map_err(|error| Failure::Internal(format!("writing the answer: {error}")))
    }
}

fn missing(what: &str) -> Failure {
    Failure::Refused(format!("the server runs without {what}"))
}

fn parsed<Question: DeserializeOwned>(text: &[u8]) -> Result<Question, Failure> {
    serde_json::from_slice(text).map_err(|error| {
        // The error repeats a value or the name of a field, and then says
        // what the question can have there.
        let error = error.to_string();
        let (value, rest) = error.split_at(error.rfind(", expected").unwrap_or(error.len()));
        Failure::Refused(format!("the question: {}{rest}", short(value)))
    })
}

/// Answers one question from standard input on standard output. This is
/// what the process of a question runs. `server` is the process that started
/// it, or nothing when a person did.
pub fn run(sources: &Sources, name: &str, server: Option<i32>) -> std::io::Result<()> {
    // A server that is killed can't end its processes, and a search can run
    // for hours. The kernel ends this one with the server.
    set_parent_process_death_signal(Some(Signal::KILL))?;
    // The signal is for a parent that ends from now on. A server that was
    // killed before that has left this process to another parent.
    if server.is_some_and(|server| getppid() != Pid::from_raw(server)) {
        return Err(std::io::Error::other("the server is gone"));
    }
    let mut question = Vec::new();
    std::io::stdin().read_to_end(&mut question)?;
    let answer = sources.answer(name, &question);
    std::io::stdout().write_all(&serde_json::to_vec(&answer)?)
}

/// Starts the processes.
pub struct Workers {
    sources: Sources,
    limit: Duration,
    /// One question at a time has all the processors, and the memory of the
    /// server is that of one question.
    turn: Semaphore,
}

impl Workers {
    pub fn new(sources: Sources, limit: Duration) -> Self {
        let turn = Semaphore::new(1);
        Self {
            sources,
            limit,
            turn,
        }
    }

    /// Answers a question, or stops when the caller drops the future. The
    /// limit starts when the question gets its turn.
    pub async fn answer(&self, name: &str, question: &[u8]) -> Result<Value, Failure> {
        let internal = |error: &dyn std::fmt::Display| Failure::Internal(error.to_string());
        let _turn = self.turn.acquire().await.map_err(|e| internal(&e))?;
        match tokio::time::timeout(self.limit, self.process(name, question)).await {
            Ok(Ok(output)) => serde_json::from_slice::<Result<Value, Failure>>(&output)
                .map_err(|error| internal(&error))?,
            Ok(Err(error)) => Err(Failure::Internal(format!("running a process: {error}"))),
            // The search goes from the hint outwards, so the time ran out on
            // positions far from the hint. A caller does the same as for a
            // search that ended: it tries something else.
            Err(_) if name == "solve" => {
                let limit = self.limit.as_secs_f64();
                let answer = solve::Answer::Unsolved(solve::Unsolved {
                    reason: format!("no match within the limit of {limit} seconds"),
                    limit_reached: true,
                });
                serde_json::to_value(answer).map_err(|e| internal(&e))
            }
            Err(_) => {
                let limit = self.limit.as_secs_f64();
                Err(Failure::TimedOut(format!(
                    "the answer took longer than the limit of {limit} seconds"
                )))
            }
        }
    }

    async fn process(&self, name: &str, question: &[u8]) -> std::io::Result<Vec<u8>> {
        // The link names the program that runs, even after its file has a new
        // version.
        let mut command = Command::new("/proc/self/exe");
        command.arg("answer").arg(name);
        command.arg("--server").arg(std::process::id().to_string());
        for (flag, path) in [
            ("--frames", &self.sources.frames),
            ("--catalog", &self.sources.catalog),
        ] {
            if let Some(path) = path {
                command.arg(flag).arg(path);
            }
        }
        let mut process = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .kill_on_drop(true)
            .spawn()?;
        if let Some(mut stdin) = process.stdin.take() {
            // A process that ended doesn't read its question. Its status says
            // more than the broken pipe does.
            let _ = stdin.write_all(question).await;
        }
        let mut answer = Vec::new();
        if let Some(mut stdout) = process.stdout.take() {
            stdout.read_to_end(&mut answer).await?;
        }
        let status = process.wait().await?;
        if !status.success() {
            return Err(std::io::Error::other(format!("it ended with {status}")));
        }
        Ok(answer)
    }
}
