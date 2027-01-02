//! The hook that lets a consumer's container use realtime priority.
//!
//! PipeWire's client library runs a thread that must finish its work in each cycle of the graph. It
//! gives that thread the priority SCHED_FIFO 83 when the process's RLIMIT_RTPRIO allows it, and
//! otherwise the thread waits for a busy CPU like any other. A pod has no field for the limit, so
//! the container runtime runs this program for each container that has a device of a
//! DeviceClass with the realtime parameter. A limit survives an exec, so the container's program
//! and its children inherit it.
//!
//! The runtime runs the program as root on the machine, outside every container. It is a
//! createRuntime hook: the container's process exists by then, and its program has not started.
//! Keep the program to this one system call.
//!
//! It always exits with 0, because the runtime refuses to start the container after any other
//! status. The container then runs at normal priority.

use std::error::Error;
use std::io::{Read, Write};

use rustix::process::{Pid, Resource, Rlimit, prlimit};
use serde_json::Value;

/// The realtime priority that PipeWire's client library asks for by default. PipeWire's own thread
/// has 88, so a client can't hold it up.
const CLIENT_PRIORITY: u64 = 83;

fn main() {
    // The profile aborts on a panic, which would be another status than 0. The hook of the
    // panic runs before that.
    std::panic::set_hook(Box::new(|_| std::process::exit(0)));
    if let Err(error) = allow_realtime(std::io::stdin()) {
        // runc discards what a hook prints when the hook exits with 0. The line is for a person who
        // runs the program by hand, and for a runtime that logs it.
        let _ = writeln!(
            std::io::stderr(),
            "audio.liken.sh: the container starts without realtime priority: {error}"
        );
    }
}

/// Sets the soft and the hard limit of the container's process.
fn allow_realtime(state: impl Read) -> Result<(), Box<dyn Error>> {
    let process = container_process(state)?;
    let limit = Rlimit {
        current: Some(CLIENT_PRIORITY),
        maximum: Some(CLIENT_PRIORITY),
    };
    prlimit(Some(process), Resource::Rtprio, limit).map_err(|error| {
        format!(
            "setting RLIMIT_RTPRIO of process {}: {error}",
            process.as_raw_pid()
        )
    })?;
    Ok(())
}

/// Returns the process id in the state that the runtime writes to a hook's standard input. It is
/// the id on the machine, where the hook runs too. A missing id is an error, because prlimit reads 0
/// as the calling process. The program reads to the end of the state and no further, so a
/// runtime that leaves the pipe open doesn't keep it.
fn container_process(state: impl Read) -> Result<Pid, Box<dyn Error>> {
    let container: Value = serde_json::Deserializer::from_reader(state)
        .into_iter()
        .next()
        .ok_or("reading the container's state: it is empty")?
        .map_err(|error| format!("reading the container's state: {error}"))?;
    container["pid"]
        .as_i64()
        .and_then(|pid| i32::try_from(pid).ok())
        .filter(|pid| *pid > 0)
        .and_then(Pid::from_raw)
        .ok_or_else(|| "the container's state has no process id".into())
}
