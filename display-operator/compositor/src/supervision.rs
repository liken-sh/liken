//! Runs weston, and runs it again after each exit that the operator asked for.

use std::io;
use std::os::fd::AsFd;

use supervise::daemon::{Daemon, code, ready};
use supervise::signals::Signals;
use supervise::{say, warn};

use crate::restarts::Requests;
use crate::weston::Weston;

/// Returns the status of the weston that ended for another reason, or that ended after a signal
/// to this process. weston gets the signal too, so it releases the card before the grace
/// period of the pod ends.
pub fn run(weston: &Weston, requests: &Requests, signals: &Signals) -> io::Result<i32> {
    let [terminate, interrupt] = signals.descriptors();
    loop {
        let mut daemon = Daemon::start(&mut weston.command())?;
        let pid = daemon.pid();
        let mut stops = false;
        loop {
            let ended = ready(&[daemon.as_fd(), terminate, interrupt], None)[0];
            if let Some(signal) = signals.arrived() {
                stops = true;
                daemon.signal(signal);
            }
            if ended {
                break;
            }
        }
        let status = daemon.wait()?;
        let requested = requests.take(pid);
        if stops {
            return Ok(code(status));
        }
        if !requested {
            warn!(
                "the compositor at pid {pid} exited ({status}) and the operator did not request the restart, so its container exits"
            );
            return Ok(code(status));
        }
        say!(
            "display.liken.sh: the operator ended the compositor at pid {pid}, and it starts again"
        );
    }
}
