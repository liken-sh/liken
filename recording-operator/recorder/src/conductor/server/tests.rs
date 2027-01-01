use super::*;

use crate::conductor::contract::{Phase, State};
use crate::player::tape::Bell;

struct Room {
    _directory: tempfile::TempDir,
    server: Server,
    bell: Bell,
    client: UnixStream,
    lines: BufReader<UnixStream>,
}

impl Room {
    fn new() -> Self {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("clock.sock");
        // The socket of an earlier container is in the way.
        drop(UnixListener::bind(&path).unwrap());
        let listener = listen(&path).unwrap();
        let bell = Bell::new().unwrap();
        let server = Server {
            board: Board::default(),
            commands: Inbox::new(bell.clone()),
            readers: Readers::default(),
        };
        thread::spawn({
            let server = server.clone();
            move || server.serve(&listener)
        });
        let client = UnixStream::connect(&path).unwrap();
        client.set_read_timeout(Some(PATIENCE)).unwrap();
        let lines = BufReader::new(client.try_clone().unwrap());
        Self {
            _directory: directory,
            server,
            bell,
            client,
            lines,
        }
    }

    fn line(&mut self) -> String {
        let mut line = String::new();
        self.lines.read_line(&mut line).unwrap();
        line
    }
}

#[test]
fn a_client_gets_the_state_at_once_and_each_change() {
    let mut room = Room::new();
    assert_eq!(room.line(), "{\"state\":\"stopped\"}\n");
    room.server.board.publish(Arc::new(State {
        state: Phase::Starting,
        run: Some("r1".into()),
        ..State::default()
    }));
    assert_eq!(room.line(), "{\"state\":\"starting\",\"run\":\"r1\"}\n");
    room.server.board.close();
    assert_eq!(room.line(), "");
}

#[test]
fn a_command_goes_to_the_desk_and_a_wrong_one_gets_an_answer() {
    let mut room = Room::new();
    room.line();
    room.client
        .write_all(b"{\"do\":\"start\"}\n{\"do\":\"stop\"}\n")
        .unwrap();
    room.bell.wait(PATIENCE);
    let command = room.server.commands.take();
    assert_eq!(command, Some(Command::Stop { now: false }));
    let refused = room.line();
    assert!(
        refused.starts_with("{\"refused\":\"missing field"),
        "{refused}"
    );
    assert!(refused.ends_with(",\"do\":\"start\"}\n"), "{refused}");
    room.client.write_all(&[b' '; 5_000]).unwrap();
    assert_eq!(
        room.line(),
        "",
        "a line without an end has to end the connection"
    );
}

#[test]
fn a_client_that_leaves_is_forgotten() {
    let mut room = Room::new();
    room.line();
    room.client.shutdown(std::net::Shutdown::Both).unwrap();
    // The thread that writes hears of it at the next state.
    let gone = (0..1_000).any(|_| {
        room.server.board.publish(Arc::default());
        room.server.readers.wait(Duration::from_millis(10));
        room.server.readers.count() == 0
    });
    assert!(gone);
}

#[test]
fn an_enter_is_for_the_run_that_plays_or_the_start_before_it() {
    let mut room = Room::new();
    room.line();
    room.server.board.publish(Arc::new(State {
        run: Some("r1".into()),
        ..State::default()
    }));
    room.line();
    let start = r#"{"do":"start","run":"r2","beatsPerMinute":96,"beats":4,"unit":4,"listen":true}"#;
    let enter = |run: &str| format!("{{\"do\":\"enter\",\"run\":\"{run}\",\"beat\":5}}\n");
    let lines = [enter("r2"), enter("r1"), format!("{start}\n"), enter("r2")].concat();
    room.client.write_all(lines.as_bytes()).unwrap();
    assert_eq!(
        room.line(),
        "{\"refused\":\"run: got \\\"r2\\\", want \\\"r1\\\"\",\"do\":\"enter\"}\n"
    );
    // The answer to the next line says that the ones before it are passed on.
    room.client.write_all(b"{}\n").unwrap();
    room.line();
    let taken: Vec<_> = std::iter::from_fn(|| room.server.commands.take()).collect();
    let run = |command: &Command| match command {
        Command::Enter { run, .. } | Command::Start { run, .. } => run.clone(),
        other => panic!("got {other:?}"),
    };
    assert_eq!(
        taken.iter().map(run).collect::<Vec<_>>(),
        ["r1", "r2", "r2"]
    );
}
