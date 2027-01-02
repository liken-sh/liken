//! The recorded conversation of testdata/blocks.json: each line that mpv writes, and the
//! commands that answer it.

use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::os::unix::net::UnixListener;
use std::process::Command;

use media_player::blocks::{Blocks, NEXT_VARIABLE};
use media_player::presentation;
use serde::Deserialize;
use tempfile::TempDir;

#[derive(Deserialize)]
struct Case {
    name: String,
    environment: HashMap<String, String>,
    exchanges: Vec<Exchange>,
}

#[derive(Deserialize)]
struct Exchange {
    mpv: String,
    commands: Vec<Vec<String>>,
}

fn cases() -> Vec<Case> {
    serde_json::from_str(include_str!("../testdata/blocks.json")).unwrap()
}

#[test]
fn each_line_has_the_recorded_answer() {
    for case in cases() {
        let read = |name| case.environment.get(name).cloned().unwrap_or_default();
        let blocks = presentation::parse(read(presentation::VARIABLE).as_bytes());
        let mut blocks = Blocks::new(blocks, read(NEXT_VARIABLE));
        for exchange in case.exchanges {
            assert_eq!(
                blocks.hear(exchange.mpv.as_bytes()),
                exchange.commands,
                "{}: {}",
                case.name,
                exchange.mpv
            );
        }
    }
}

/// The stand-in for mpv writes a whole case and closes the socket, and the program answers
/// each line and ends.
#[test]
fn the_program_answers_on_the_socket() {
    let case = cases().remove(0);
    let folder = TempDir::new().unwrap();
    let path = folder.path().join("mpv.sock");
    let listener = UnixListener::bind(&path).unwrap();
    let mut program = Command::new(env!("CARGO_BIN_EXE_serve-blocks"))
        .envs(&case.environment)
        .env("MEDIA_MPV_SOCKET", &path)
        .spawn()
        .unwrap();
    let (mut mpv, _) = listener.accept().unwrap();
    for exchange in &case.exchanges {
        writeln!(mpv, "{}", exchange.mpv).unwrap();
    }
    mpv.shutdown(std::net::Shutdown::Write).unwrap();

    #[derive(Deserialize)]
    struct Line {
        command: Vec<serde_json::Value>,
    }
    let mut lines = BufReader::new(mpv).lines().map(|line| {
        serde_json::from_str::<Line>(&line.unwrap())
            .unwrap()
            .command
    });
    assert_eq!(
        lines.next().unwrap(),
        ["observe_property".into(), 1.into(), "playlist-pos".into()] as [serde_json::Value; 3]
    );
    let expected: Vec<Vec<String>> = case
        .exchanges
        .into_iter()
        .flat_map(|exchange| exchange.commands)
        .collect();
    assert_eq!(lines.collect::<Vec<_>>(), expected);
    assert!(program.wait().unwrap().success());
}
