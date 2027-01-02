//! media-sidecar runs the mode that its first argument names.

use std::future::Future;
use std::process::ExitCode;

use media_sidecar::{command, remote};

fn main() -> ExitCode {
    let mode = std::env::args().nth(1).unwrap_or_default();
    match mode.as_str() {
        "command" => run(command::run()),
        "remote" => run(remote::run()),
        _ => {
            eprintln!("usage: media-sidecar command|remote");
            ExitCode::FAILURE
        }
    }
}

/// Runs a mode to its end. Each one waits for messages, keys, or mpv, and computes
/// little, so one thread does all of it. Only the lookup of the broker's name has a
/// thread of its own.
fn run(mode: impl Future<Output = ExitCode>) -> ExitCode {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build();
    let runtime = match runtime {
        Ok(runtime) => runtime,
        Err(error) => {
            eprintln!("media-sidecar: starting the runtime: {error}");
            return ExitCode::FAILURE;
        }
    };
    let code = runtime.block_on(mode);
    // Dropping the runtime would wait for a lookup that is under way, and a name server
    // that doesn't answer can hold that for many seconds.
    runtime.shutdown_background();
    code
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;
    use std::time::Duration;

    use super::*;

    #[test]
    fn a_lookup_that_hangs_does_not_hold_the_exit() {
        let (answer, lookup) = mpsc::channel::<()>();
        let (exit, exits) = mpsc::channel();
        std::thread::spawn(move || {
            let mode = async {
                let (starts, started) = tokio::sync::oneshot::channel();
                tokio::task::spawn_blocking(move || {
                    let _ = starts.send(());
                    lookup.recv()
                });
                started.await.unwrap();
                ExitCode::SUCCESS
            };
            exit.send(run(mode)).unwrap();
        });

        let exited = exits.recv_timeout(Duration::from_secs(5));
        drop(answer);
        assert!(exited.is_ok());
    }
}
