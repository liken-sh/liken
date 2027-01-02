//! The first process of the container that runs weston, the Wayland compositor.
//!
//! The operator restarts weston to change a mode, to repair the canvas after an output was
//! destroyed and created again, and to end a weston that hangs or has no DRM master. This process
//! starts weston again in place, and the crate `supervise` says why the kubelet must not do it:
//! every screen on the card would be dark for up to 5 minutes.

pub mod card;
pub mod config;
pub mod restarts;
pub mod supervision;
pub mod weston;

use std::fs::DirBuilder;
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};
use std::time::Duration;

use supervise::signals::Signals;
use supervise::{say, warn};

use crate::restarts::Requests;
use crate::weston::Weston;

/// How long the process waits for the file that the declare container writes. Then the container
/// exits with an error and the kubelet starts it again.
const CONFIG_LIMIT: Duration = Duration::from_secs(30);

pub struct Paths {
    pub weston: PathBuf,
    pub cards: PathBuf,
    pub config: PathBuf,
    pub restarts: PathBuf,
}

impl Default for Paths {
    fn default() -> Paths {
        Paths {
            weston: "/usr/bin/weston".into(),
            cards: "/dev/dri".into(),
            config: "/etc/weston/weston.ini".into(),
            restarts: "/etc/weston/restarts".into(),
        }
    }
}

/// Runs weston until it ends for another reason than the operator's request, and returns the
/// status that the container exits with. `variable` reads the container's environment.
pub fn run(paths: &Paths, signals: &Signals, variable: impl Fn(&str) -> Option<String>) -> i32 {
    start(paths, signals, variable).unwrap_or_else(|reason| {
        warn!("{reason}");
        1
    })
}

fn start(
    paths: &Paths,
    signals: &Signals,
    variable: impl Fn(&str) -> Option<String>,
) -> Result<i32, String> {
    let card = card::claimed(&paths.cards)?;
    let weston = Weston::new(&paths.weston, &card, &paths.config, variable);
    if let Some(signal) = config::wait(&paths.config, signals, CONFIG_LIMIT)? {
        return Ok(128 + signal.as_raw());
    }
    make_directory(&weston.sockets)?;
    let requests = Requests::at(&paths.restarts);
    requests.clear().map_err(|error| {
        format!(
            "clearing the restart request files in {}: {error}",
            paths.restarts.display()
        )
    })?;
    // libwayland creates its socket with the umask of the process and doesn't change the mode
    // afterwards. connect() needs the write permission, so a client with another uid is refused
    // under a umask of 022. weston inherits this umask, and this process creates no other files
    // from here on.
    rustix::process::umask(rustix::fs::Mode::empty());
    say!("display.liken.sh: starting the compositor on {card}");
    supervision::run(&weston, &requests, signals)
        .map_err(|error| format!("running {}: {error}", paths.weston.display()))
}

fn make_directory(path: &Path) -> Result<(), String> {
    DirBuilder::new()
        .recursive(true)
        .mode(0o755)
        .create(path)
        .map_err(|error| format!("making {}: {error}", path.display()))
}
