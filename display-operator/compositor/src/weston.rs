//! weston's command line and environment.

use std::path::{Path, PathBuf};
use std::process::Command;

/// Holds the compositor's Wayland sockets. Each consumer's container mounts the directory at the
/// same path.
const SOCKETS: &str = "/var/run/display.liken.sh";

/// The preload library that the weston base image builds from `weston/hotplug/udev-kernel-group.c`.
const HOTPLUG: &str = "/usr/lib/liken/udev-kernel-group.so";

pub struct Weston {
    program: PathBuf,
    arguments: Vec<String>,
    /// The directory for the sockets.
    pub sockets: PathBuf,
}

impl Weston {
    /// `card` is a name such as `card1` and not a path, because weston's --drm-device takes a name.
    /// The card comes from the claim, so the manifest can't set this flag.
    pub fn new(
        program: &Path,
        card: &str,
        config: &Path,
        variable: impl Fn(&str) -> Option<String>,
    ) -> Weston {
        let variable = |name| variable(name).unwrap_or_default();
        let mut arguments = vec![
            "--backend=drm".to_owned(),
            format!("--drm-device={card}"),
            format!("--config={}", config.display()),
            // The operator connects to this name too. Each prepared claim gets a socket of its own,
            // which the layout module opens.
            "--socket=wayland-0".to_owned(),
        ];
        arguments.extend(logger_scopes(&variable("WESTON_LOG_SCOPES")));
        let sockets = Some(variable("SOCKET_DIR")).filter(|path| !path.is_empty());
        Weston {
            program: program.to_owned(),
            arguments,
            sockets: sockets.as_deref().unwrap_or(SOCKETS).into(),
        }
    }

    /// The command has the container's environment, and the settings that only weston needs.
    pub fn command(&self) -> Command {
        let mut command = Command::new(&self.program);
        command
            .args(&self.arguments)
            // weston opens devices only through libseat, and the noop backend needs no seatd, no
            // logind, and no VT. It opens the card with a plain open(), and the kernel makes the
            // first process that opens a card its DRM master with no capability check, so weston
            // runs with no root and no capability. libseat never selects noop by itself.
            .env("LIBSEAT_BACKEND", "noop")
            // weston receives hotplug events on the netlink group that only udevd sends on, and
            // `liken` runs no udevd. The library moves the subscription to the kernel's netlink
            // group, which has the same events.
            .env("LD_PRELOAD", HOTPLUG)
            // weston creates its socket here.
            .env("XDG_RUNTIME_DIR", &self.sockets);
        command
    }
}

/// Builds weston's --logger-scopes flag from WESTON_LOG_SCOPES, which lists, separated by commas,
/// the debug scopes that weston writes to the container's log. The variable is empty by default,
/// and then there is no flag.
///
/// The scope drm-backend logs, on each repaint, which display plane weston tries for each view and
/// why it rejects it. Nothing else in the pod shows why a view goes to the renderer and not
/// to a plane. Each repaint writes many lines, and a film repaints on every frame. The DaemonSet
/// sets the variable on every machine at once, so clear it when you are done.
///
/// weston reads the scopes only from its command line, so this isn't a key of weston.ini, and a
/// change takes effect when the container starts again. There is no way to pass --debug, because
/// that flag offers weston_debug_v1 on every socket. A client on any claim's socket could then
/// read the protocol traffic of the other claims, and could capture every output. The
/// container's log is readable only for someone who can read the logs of pods in the operator's
/// namespace.
///
/// The flag replaces weston's own subscription to the scope log, so the list starts with log to
/// keep the messages of weston and the layout module in the container's log.
fn logger_scopes(requested: &str) -> Option<String> {
    let mut scopes = vec!["log"];
    for scope in requested.split(',').map(str::trim) {
        if !scope.is_empty() && !scopes.contains(&scope) {
            scopes.push(scope);
        }
    }
    (scopes.len() > 1).then(|| format!("--logger-scopes={}", scopes.join(",")))
}
