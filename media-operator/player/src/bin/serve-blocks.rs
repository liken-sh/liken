//! serve-blocks sends the display the presentation block of each item, as the command sidecar
//! of a playback pod does. It reads the IPC socket of an mpv on a workstation, so a person can
//! work on the display with no cluster and no bus. local/video runs it.

use std::io::{self, BufRead, BufReader, Write};
use std::os::unix::net::UnixStream;
use std::process::ExitCode;
use std::time::Duration;

use media_player::blocks::{Blocks, NEXT_VARIABLE, PROPERTY};
use media_player::presentation;
use serde_json::json;

const SOCKET_VARIABLE: &str = "MEDIA_MPV_SOCKET";

fn main() -> ExitCode {
    let socket = std::env::var(SOCKET_VARIABLE).unwrap_or_else(|_| "/ipc/mpv.sock".into());
    let next = std::env::var(NEXT_VARIABLE).unwrap_or_default();
    let blocks = std::env::var(presentation::VARIABLE).unwrap_or_default();
    let blocks = Blocks::new(presentation::parse(blocks.as_bytes()), next);
    match serve(&socket, blocks) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("serve-blocks: the socket {socket}: {error}");
            ExitCode::FAILURE
        }
    }
}

/// Runs until mpv closes the socket.
fn serve(socket: &str, mut blocks: Blocks) -> io::Result<()> {
    let mut mpv = connect(socket);
    write(&mut mpv, &json!(["observe_property", 1, PROPERTY]))?;
    for line in BufReader::new(mpv.try_clone()?).split(b'\n') {
        for command in blocks.hear(&line?) {
            write(&mut mpv, &json!(command))?;
        }
    }
    Ok(())
}

fn write(mpv: &mut UnixStream, command: &serde_json::Value) -> io::Result<()> {
    writeln!(mpv, "{}", json!({ "command": command }))
}

/// mpv makes its socket some time after it starts, and nothing tells when, so this tries again
/// each second.
fn connect(socket: &str) -> UnixStream {
    loop {
        if let Ok(mpv) = UnixStream::connect(socket) {
            return mpv;
        }
        std::thread::sleep(Duration::from_secs(1));
    }
}
