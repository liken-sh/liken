//! media-sidecar runs the mode that its first argument names.

use std::process::ExitCode;

use media_sidecar::{command, remote};

fn main() -> ExitCode {
    let mode = std::env::args().nth(1).unwrap_or_default();
    // Each mode waits for messages, keys, or mpv, and computes little. So one
    // thread does all of it, and the program starts no others.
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
    match mode.as_str() {
        "command" => runtime.block_on(command::run()),
        "remote" => runtime.block_on(remote::run()),
        _ => {
            eprintln!("usage: media-sidecar command|remote");
            ExitCode::FAILURE
        }
    }
}
