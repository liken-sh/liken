//! media-player is the entrypoint of the playback pod's player container. mpv
//! takes its options only as arguments, so this program reads the environment that
//! the operator set from the Play, builds the arguments, and execs mpv. So mpv is
//! the container's main process: the kubelet sends SIGTERM to mpv and reads its
//! exit code, and exit code 0 means that the Play ran to its end.

use std::convert::Infallible;
use std::ffi::OsString;
use std::io;
use std::os::unix::process::CommandExt;
use std::path::Path;
use std::process::{Command, ExitCode};
use std::sync::Arc;
use std::sync::atomic::AtomicBool;

use media_player::album;
use media_player::arguments::{self, Settings};
use signal_hook::consts::SIGTERM;
use signal_hook::flag::register_conditional_shutdown;

/// The exit code that a shell gives for a program that SIGTERM ended.
const STOPPED: i32 = 128 + SIGTERM;

fn main() -> ExitCode {
    let Err(error) = play();
    eprintln!("player: {error}");
    ExitCode::FAILURE
}

/// Replaces this process with mpv, so it returns only an error.
fn play() -> Result<Infallible, String> {
    // The program is PID 1 in its container, and the kernel ignores a signal that
    // PID 1 has no handler for. To read the tags of an album on a slow share can
    // take seconds. An exec removes the handler.
    register_conditional_shutdown(SIGTERM, STOPPED, Arc::new(AtomicBool::new(true)))
        .map_err(|error| format!("handling SIGTERM: {error}"))?;

    let settings = Settings::read(|name| std::env::var_os(name));
    let items: Vec<OsString> = std::env::args_os().skip(1).collect();
    let entries = album::expand(
        items,
        &settings.blocks,
        Path::new(album::TIMELINE_DIRECTORY),
    )?;

    // exec gives SIGPIPE its default action again, which Rust's runtime ignores in
    // this process, and mpv would inherit that.
    let error: io::Error = Command::new("mpv")
        .args(arguments::build(&settings, &entries))
        .exec();
    Err(format!("starting mpv: {error}"))
}
