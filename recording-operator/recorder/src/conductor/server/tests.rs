use super::*;

use std::sync::mpsc::{Receiver, channel};

use crate::conductor::contract::{Phase, State};

struct Room {
    _directory: tempfile::TempDir,
    server: Server,
    commands: Receiver<Command>,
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
        let (sender, commands) = channel();
        let server = Server {
            board: Board::default(),
            commands: sender,
            bell: Bell::new().unwrap(),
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
            commands,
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
    room.server.board.publish(State {
        state: Phase::Starting,
        run: Some("r1".into()),
        ..State::default()
    });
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
    let command = room.commands.recv_timeout(PATIENCE);
    assert_eq!(command, Ok(Command::Stop { now: false }));
    let refused = room.line();
    assert!(
        refused.starts_with("{\"refused\":\"missing field"),
        "{refused}"
    );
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
        room.server.board.publish(State::default());
        room.server.readers.wait(Duration::from_millis(10));
        room.server.readers.count() == 0
    });
    assert!(gone);
}
