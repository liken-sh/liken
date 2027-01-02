//! The first process of the PipeWire container.
//!
//! PipeWire reads the drop-in with the declarations of the nodes when it loads its
//! configuration. Then it removes any socket file at its path and binds a new one (`add_socket`
//! in `src/modules/module-protocol-native.c`). So the modification time of the socket is when the
//! running PipeWire started, and it has not loaded a drop-in that is newer.
//!
//! The operator rewrites the drop-in for a new channel layout, and this process then restarts
//! PipeWire. It compares two files and keeps no state, so a restart of the operator
//! between the write and the restart of PipeWire loses nothing.

use std::ffi::OsString;
use std::io;
use std::os::fd::AsFd;
use std::path::{Path, PathBuf};
use std::process::Command;

use rustix::process::Signal;

use supervise::arrivals::Arrivals;
use supervise::daemon::{Daemon, code, ready};
use supervise::signals::Signals;
use supervise::{say, warn};

pub struct Paths {
    pub program: OsString,
    pub drop_in: PathBuf,
    pub socket: PathBuf,
}

impl Default for Paths {
    fn default() -> Paths {
        Paths {
            program: "/usr/bin/pipewire".into(),
            drop_in: "/etc/pipewire/pipewire.conf.d/60-liken-outputs.conf".into(),
            socket: "/var/run/audio.liken.sh/pipewire-0".into(),
        }
    }
}

/// Runs PipeWire until it ends for another reason than a new declaration, and returns the
/// status that the container exits with.
pub fn run(paths: &Paths, signals: &Signals) -> i32 {
    // The watch opens before PipeWire starts, so a drop-in that is written while PipeWire
    // starts is not missed.
    let written = match Arrivals::of(&paths.drop_in) {
        Ok(watch) => watch,
        Err(error) => {
            warn!("watching for {}: {error}", paths.drop_in.display());
            return 1;
        }
    };
    loop {
        match serve(paths, signals, &written) {
            Ok(Some(status)) => return status,
            Ok(None) => {}
            Err(error) => {
                warn!("starting PipeWire: {error}");
                return 1;
            }
        }
    }
}

/// Runs one PipeWire. It returns no status when PipeWire has to start again.
fn serve(paths: &Paths, signals: &Signals, written: &Arrivals) -> io::Result<Option<i32>> {
    let mut daemon = Daemon::start(&mut Command::new(&paths.program))?;
    let [terminate, interrupt] = signals.descriptors();
    let (mut restarts, mut stops) = (false, false);
    loop {
        let ended = ready(
            &[daemon.as_fd(), written.as_fd(), terminate, interrupt],
            None,
        )[0];
        if let Some(signal) = signals.arrived() {
            stops = true;
            daemon.signal(signal);
        }
        if ended {
            break;
        }
        // One write can arrive more than once, and the second arrival can find a PipeWire
        // that has loaded it.
        if written.arrived() && !restarts && !stops && is_newer(&paths.drop_in, &paths.socket) {
            restarts = true;
            say!(
                "the PipeWire declaration changed, so PipeWire at pid {} restarts to load it",
                daemon.pid()
            );
            daemon.signal(Signal::TERM);
        }
    }
    let status = daemon.wait()?;
    if stops {
        return Ok(Some(code(status)));
    }
    if restarts {
        return Ok(None);
    }
    warn!(
        "PipeWire at pid {} exited, so its container exits: {status}",
        daemon.pid()
    );
    Ok(Some(code(status)))
}

/// Reports whether the drop-in is newer than PipeWire's socket. A file that it can't read
/// counts as loaded, because a restart would not repair it and would repeat without end.
fn is_newer(drop_in: &Path, socket: &Path) -> bool {
    let changed = |path: &Path| path.metadata().and_then(|file| file.modified());
    matches!((changed(drop_in), changed(socket)), (Ok(declared), Ok(started)) if declared > started)
}
