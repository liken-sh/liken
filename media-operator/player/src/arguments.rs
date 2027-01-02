//! mpv's arguments.

use std::ffi::{OsStr, OsString};
use std::os::unix::ffi::OsStrExt;

use serde_json::value::RawValue;

use crate::presentation;

/// The variables that the operator sets on the player container. wire.go has the
/// same names.
const START: &str = "MEDIA_PLAY_START";
const VERBOSE: &str = "MEDIA_PLAYER_VERBOSE";
const OPTIONS: &str = "MEDIA_PLAYER_OPTIONS";

/// The arguments that each run has.
///
/// - `--vo=dmabuf-wayland` gives each decoded frame to the compositor as a dmabuf, so
///   mpv runs no shader pass and a fullscreen surface can go to a hardware plane. The
///   gpu output renders through EGL, which costs a render thread and a copy in the
///   compositor, and that heat matters on a machine with passive cooling.
/// - `--hwdec=vaapi` decodes on the render node of the claim, because dmabuf-wayland
///   needs a surface that the hardware decoded.
/// - `--keepaspect-window=no` makes the window fill its region, and mpv letterboxes
///   the film in it. By default mpv gives its window the film's aspect ratio, and the
///   compositor would stretch a film of 2.4:1 to a region of 16:9.
/// - `--ao=pipewire` plays through the socket of the sink's claim.
/// - `--input-ipc-server` opens the socket that the command container and the display
///   use. ipcSocketPath in input.go has the same path.
/// - `--osc=no` and `--load-console=no` turn off mpv's own controls and its console,
///   because the display draws the controls and nothing opens the console.
/// - `--osd-font` is the family of the subtitles and of mpv's own text. The image has
///   it from brand/fonts.
/// - `--input-conf` binds CLOSE_WIN, the key that mpv acts as if somebody pressed when
///   its Wayland connection closes or breaks. By default that key quits with exit code
///   0, and the operator reads 0 as a film that played to its end. With the code 7, the
///   pod fails, and the operator makes it again at the last position that mpv reported
///   (compositorLostExit in status.go). `memory://` is a file in the argument, so
///   nothing is written to a root filesystem that may be read-only.
/// - `--wayland-app-id` is how the display finds mpv's window when it arranges the
///   surfaces of the claim. display/src/arranger.rs has the same value.
/// - `--tls-verify=yes` checks the certificate of each https:// item against the CA
///   bundle of the image. It is mpv's default, and the flag keeps it when a release
///   changes the default.
///
/// `--no-input-terminal` is left out on purpose. mpv handles SIGTERM only when its
/// terminal input is on, and without a handler the kubelet's SIGTERM would not let mpv
/// quit cleanly.
const ALWAYS: [&str; 12] = [
    "--vo=dmabuf-wayland",
    "--hwdec=vaapi",
    "--fullscreen",
    "--keepaspect-window=no",
    "--ao=pipewire",
    "--input-ipc-server=/ipc/mpv.sock",
    "--osc=no",
    "--load-console=no",
    "--osd-font=Noto Sans",
    "--input-conf=memory://CLOSE_WIN quit 7",
    "--wayland-app-id=liken-media-video",
    "--tls-verify=yes",
];

/// What the environment of the container says about the run.
#[derive(Debug, Default)]
pub struct Settings {
    /// Where the first item starts, or empty for its beginning.
    pub start: OsString,
    /// Empty to keep mpv's status line out of the log.
    pub verbose: OsString,
    /// The options that the operator resolved from the preferences, one on each line:
    /// the languages, the style of the subtitles, and the passthrough of sound.
    pub options: OsString,
    /// The presentation block of each item.
    pub blocks: Vec<Box<RawValue>>,
}

impl Settings {
    /// Takes each variable from `read`.
    pub fn read(read: impl Fn(&str) -> Option<OsString>) -> Self {
        let text = |name| read(name).unwrap_or_default();
        Self {
            start: text(START),
            verbose: text(VERBOSE),
            options: text(OPTIONS),
            blocks: presentation::parse(text(presentation::VARIABLE).as_bytes()),
        }
    }
}

/// The arguments for these entries of the playlist, without the program's own name.
pub fn build(settings: &Settings, entries: &[OsString]) -> Vec<OsString> {
    let mut arguments: Vec<OsString> = ALWAYS.iter().map(OsString::from).collect();
    // mpv prints its status line many times a second into the pod's log, which is
    // written to the machine's disk. --quiet keeps warnings and errors.
    if settings.verbose.is_empty() {
        arguments.push("--quiet".into());
    }
    // For music, the display draws the whole frame, so mpv shows no cover. --vid is for
    // the whole run, so one item that is not music keeps the picture on. mpv opens no
    // window for a run without a picture, and the display needs one to draw over.
    if all_music(&settings.blocks, entries.len()) {
        arguments.push("--vid=no".into());
        arguments.push("--force-window=yes".into());
    }
    // mpv uses --start for the first file only, which is what spec.start means.
    if !settings.start.is_empty() {
        let mut start = OsString::from("--start=");
        start.push(&settings.start);
        arguments.push(start);
    }
    arguments.extend(
        settings
            .options
            .as_bytes()
            .split(|&byte| byte == b'\n')
            .filter(|option| !option.is_empty())
            .map(|option| OsStr::from_bytes(option).to_owned()),
    );
    // After --, a path that starts with a dash is not an option.
    arguments.push("--".into());
    arguments.extend_from_slice(entries);
    arguments
}

fn all_music(blocks: &[Box<RawValue>], entries: usize) -> bool {
    entries > 0
        && (0..entries).all(|index| presentation::is_music(blocks.get(index).map(AsRef::as_ref)))
}
