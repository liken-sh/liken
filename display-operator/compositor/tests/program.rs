//! The whole program, with a shell script as weston, which is a real child process.
//! `testdata/supervision.json` has what happens, how often weston starts, and the status at the
//! end.

use std::fs;
use std::io::Write;
use std::os::unix::fs::PermissionsExt;
use std::os::unix::net::UnixStream;
use std::process::{Child, Command};
use std::thread::{self, JoinHandle};

use display_compositor::{Paths, run};
use rustix::process::{Pid, Signal, kill_process};
use serde::Deserialize;
use supervise::scene::Scene;
use supervise::signals::Signals;

const SCENE: &str = "DISPLAY_COMPOSITOR_SCENE";

/// Writes what weston writes to show that it runs, and waits for a signal.
const WAITS: &str = "echo start > $STARTS; exec sleep 60";

#[derive(Deserialize)]
struct Case {
    name: String,
    script: String,
    events: Option<Vec<String>>,
    starts: usize,
    status: i32,
    requests_left: Vec<String>,
}

/// A container with one card, and weston.ini, unless a test takes one of them away.
struct Container {
    scene: Scene,
    terminate: UnixStream,
    interrupt: UnixStream,
    signals: Option<Signals>,
}

fn paths(directory: &std::path::Path) -> Paths {
    Paths {
        weston: directory.join("daemon"),
        cards: directory.join("dri"),
        config: directory.join("etc/weston.ini"),
        restarts: directory.join("etc/restarts"),
    }
}

impl Container {
    fn new(script: &str) -> Container {
        let scene = Scene::default();
        scene.daemon(script);
        for directory in ["dri", "etc"] {
            fs::create_dir(scene.path(directory)).unwrap();
        }
        for file in ["dri/card1", "dri/renderD128", "etc/weston.ini"] {
            fs::write(scene.path(file), "").unwrap();
        }
        let (stop, terminate) = UnixStream::pair().unwrap();
        let (stop_too, interrupt) = UnixStream::pair().unwrap();
        let signals = Some(Signals::from_sockets(stop, stop_too).unwrap());
        Container {
            scene,
            terminate,
            interrupt,
            signals,
        }
    }

    fn run(&mut self) -> JoinHandle<i32> {
        let (paths, signals) = (paths(&self.scene.path("")), self.signals.take().unwrap());
        let sockets = self.scene.path("run/sockets").to_str().unwrap().to_owned();
        thread::spawn(move || {
            run(&paths, &signals, |name| {
                (name == "SOCKET_DIR").then(|| sockets.clone())
            })
        })
    }

    /// Asks for the restart of this process, as the operator does.
    fn request(&self, pid: i32) {
        fs::create_dir_all(self.scene.path("etc/restarts")).unwrap();
        fs::write(self.scene.path("etc/restarts").join(pid.to_string()), "").unwrap();
    }

    /// Does one event, and returns how many starts it waited for.
    fn happens(&mut self, event: &str) -> usize {
        match event {
            "request" => self.request(self.scene.pid()),
            "request another" => self.request(1),
            "stop TERM" => self.terminate.write_all(&[1]).unwrap(),
            "stop INT" => self.interrupt.write_all(&[1]).unwrap(),
            "kill KILL" => self.scene.signal(Signal::KILL),
            "kill TERM" => self.scene.signal(Signal::TERM),
            "kill USR1" => self.scene.signal(Signal::USR1),
            "started" => {
                self.scene.started();
                return 1;
            }
            _ => panic!("unknown event {event}"),
        }
        0
    }

    fn requests_left(&self) -> Vec<String> {
        let left = fs::read_dir(self.scene.path("etc/restarts"))
            .into_iter()
            .flatten();
        left.map(|entry| entry.unwrap().file_name().into_string().unwrap())
            .collect()
    }
}

#[test]
fn weston_starts_and_ends_as_recorded() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../testdata/supervision.json")).unwrap();
    assert!(cases.len() >= 12);
    for case in cases {
        let mut container = Container::new(&case.script);
        let program = container.run();
        let mut starts = 0;
        if !case.script.is_empty() {
            starts += container.happens("started");
        }
        for event in case.events.iter().flatten() {
            starts += container.happens(event);
        }
        let status = program.join().unwrap();
        starts += container.scene.more_starts();
        assert_eq!(
            (starts, status),
            (case.starts, case.status),
            "{}",
            case.name
        );
        assert_eq!(
            container.requests_left(),
            case.requests_left,
            "{}",
            case.name
        );
    }
}

/// A file of the last container names a process that can be another one now.
#[test]
fn the_requests_of_the_last_container_are_gone() {
    let mut container = Container::new(WAITS);
    container.request(4711);
    let program = container.run();
    container.scene.started();
    assert!(container.requests_left().is_empty());
    container.happens("stop TERM");
    assert_eq!(program.join().unwrap(), 143);
}

#[test]
fn a_claim_without_exactly_one_card_ends_the_program() {
    let mut container = Container::new(WAITS);
    fs::remove_file(container.scene.path("dri/card1")).unwrap();
    assert_eq!(container.run().join().unwrap(), 1);

    let mut container = Container::new(WAITS);
    fs::write(container.scene.path("dri/card0"), "").unwrap();
    let cards = container.scene.path("dri");
    assert_eq!(
        display_compositor::card::claimed(&cards).unwrap_err(),
        "this pod holds 2 card nodes ([card0 card1]), and one compositor drives one card"
    );
    assert_eq!(container.run().join().unwrap(), 1);
}

#[test]
fn weston_starts_when_its_config_arrives() {
    let mut container = Container::new(WAITS);
    let config = container.scene.path("etc/weston.ini");
    fs::remove_file(&config).unwrap();
    let program = container.run();
    fs::write(&config, "").unwrap();
    container.scene.started();
    container.happens("stop INT");
    assert_eq!(program.join().unwrap(), 130);
}

#[test]
fn a_stop_ends_the_wait_for_the_config() {
    let mut container = Container::new(WAITS);
    fs::remove_file(container.scene.path("etc/weston.ini")).unwrap();
    let program = container.run();
    container.happens("stop TERM");
    assert_eq!(program.join().unwrap(), 143);
    assert_eq!(container.scene.more_starts(), 0);
}

#[test]
fn a_config_that_does_not_arrive_is_an_error() {
    let container = Container::new(WAITS);
    let absent = container.scene.path("absent/weston.ini");
    let signals = container.signals.as_ref().unwrap();
    let error =
        display_compositor::config::wait(&absent, signals, std::time::Duration::ZERO).unwrap_err();
    assert!(
        error.ends_with("absent/weston.ini did not appear within 0 seconds"),
        "{error}"
    );
}

/// The program with the handlers of a real process, which belong to the whole process. Only the
/// tests below run it.
#[test]
#[ignore = "the other tests run it as a process"]
fn the_program() {
    let scene = std::path::PathBuf::from(std::env::var_os(SCENE).unwrap());
    let signals = Signals::install().unwrap();
    std::process::exit(run(&paths(&scene), &signals, |name| {
        std::env::var(name).ok()
    }));
}

fn program(container: &Container) -> Child {
    Command::new(std::env::current_exe().unwrap())
        .args(["--ignored", "--exact", "the_program", "--nocapture"])
        .env(SCENE, container.scene.path(""))
        .env("SOCKET_DIR", container.scene.path("run/sockets"))
        .spawn()
        .unwrap()
}

/// A blocked or an ignored signal stays so after an exec, and a client with another uid can't
/// connect to a socket that weston creates under another umask.
#[test]
fn weston_starts_with_no_signal_blocked_or_ignored_and_no_umask() {
    let mut container =
        Container::new("cat /proc/self/status > ${STARTS%starts}status; echo start > $STARTS");
    let code = program(&container).wait().unwrap().code();
    container.scene.started();
    assert_eq!(code, Some(0));
    let status = fs::read_to_string(container.scene.path("status")).unwrap();
    for (field, expected) in [
        ("SigBlk:", "00000000"),
        ("SigIgn:", "00000000"),
        ("Umask:", "0000"),
    ] {
        let value = status
            .lines()
            .find_map(|line| line.strip_prefix(field))
            .unwrap();
        // The last digits are the standard signals. The process that runs the tests can pass on an
        // ignored realtime signal.
        assert!(value.ends_with(expected), "{field} {value}");
    }
    let sockets = fs::metadata(container.scene.path("run/sockets")).unwrap();
    assert_eq!(sockets.permissions().mode() & 0o777, 0o755);
}

/// A restart that the operator asked for leaves the program, and so the container, as it was.
#[test]
fn a_requested_restart_keeps_the_program() {
    let mut container = Container::new(WAITS);
    let mut program = program(&container);
    container.scene.started();
    for signal in ["kill TERM", "kill KILL"] {
        container.happens("request");
        container.happens(signal);
        container.scene.started();
        assert!(program.try_wait().unwrap().is_none());
    }
    kill_process(Pid::from_child(&program), Signal::TERM).unwrap();
    assert_eq!(program.wait().unwrap().code(), Some(143));
}
