//! The parts of a first process, each on its own. The programs that use them test the whole.

use std::fs;
use std::io::Write;
use std::os::fd::AsFd;
use std::os::unix::net::{UnixListener, UnixStream};
use std::process::Command;
use std::time::{Duration, Instant};

use rustix::process::{Signal, getpid, kill_process};
use supervise::arrivals::Arrivals;
use supervise::daemon::{Daemon, code, ready};
use supervise::scene::{LIMIT, Scene};
use supervise::signals::Signals;

fn wait(file: &impl AsFd) -> bool {
    ready(&[file.as_fd()], Some(Instant::now() + LIMIT))[0]
}

#[test]
fn a_file_or_a_socket_with_the_name_arrives() {
    let scene = Scene::default();
    let (path, staged) = (scene.path("file"), scene.path("staged"));
    let watch = Arrivals::of(&path).unwrap();
    assert!(!watch.arrived());
    fs::write(&staged, "").unwrap();
    assert!(wait(&watch) && !watch.arrived(), "another name");
    fs::rename(&staged, &path).unwrap();
    assert!(
        wait(&watch) && watch.arrived(),
        "a file that is renamed to the name"
    );
    fs::remove_file(&path).unwrap();
    let _socket = UnixListener::bind(&path).unwrap();
    assert!(wait(&watch) && watch.arrived(), "a socket");
    assert!(!watch.arrived());
}

#[test]
fn a_directory_that_goes_away_counts_as_an_arrival() {
    let scene = Scene::default();
    let directory = scene.path("directory");
    fs::create_dir(&directory).unwrap();
    let watch = Arrivals::of(&directory.join("file")).unwrap();
    fs::remove_dir(&directory).unwrap();
    assert!(wait(&watch) && watch.arrived());
    assert!(Arrivals::of(&directory.join("file")).is_err());
}

#[test]
fn a_signal_arrives_once_and_sigterm_wins() {
    let (terminate, mut told_to_terminate) = UnixStream::pair().unwrap();
    let (interrupt, mut told_to_interrupt) = UnixStream::pair().unwrap();
    let signals = Signals::from_sockets(terminate, interrupt).unwrap();
    assert_eq!(signals.arrived(), None);
    told_to_interrupt.write_all(&[1]).unwrap();
    assert_eq!(signals.arrived(), Some(Signal::INT));
    told_to_interrupt.write_all(&[1]).unwrap();
    told_to_terminate.write_all(&[1, 1]).unwrap();
    assert_eq!(signals.arrived(), Some(Signal::TERM));
    assert_eq!(signals.arrived(), None);
}

/// The handlers belong to the whole process, and no other test here sends it a signal.
#[test]
fn a_signal_to_the_process_arrives() {
    let signals = Signals::install().unwrap();
    for (signal, descriptor) in [(Signal::TERM, 0), (Signal::INT, 1)] {
        kill_process(getpid(), signal).unwrap();
        assert!(wait(&signals.descriptors()[descriptor]));
        assert_eq!(signals.arrived(), Some(signal));
    }
}

/// A daemon that ignores SIGTERM gets SIGKILL after the grace, and one that obeys does not
/// wait for it.
#[test]
fn a_daemon_ends_within_its_grace() {
    for (script, grace) in [
        ("trap '' TERM; echo > $STARTS; while :; do sleep 1; done", 0),
        ("echo > $STARTS; exec sleep 60", 60),
    ] {
        let mut scene = Scene::default();
        let mut daemon = Daemon::start(&mut Command::new(scene.daemon(script))).unwrap();
        scene.started();
        assert_eq!(daemon.pid() as i32, scene.pid());
        let began = Instant::now();
        daemon.end(Duration::from_secs(grace));
        assert!(began.elapsed() < LIMIT);
        scene.reaped();
        daemon.signal(Signal::TERM);
    }
}

#[test]
fn a_status_reads_as_a_shell_reports_it() {
    for (script, expected) in [
        ("exit 3", 3),
        ("exit 0", 0),
        ("kill -KILL $$", 137),
        ("kill -TERM $$", 143),
    ] {
        let scene = Scene::default();
        let mut daemon = Daemon::start(&mut Command::new(scene.daemon(script))).unwrap();
        assert!(wait(&daemon));
        assert_eq!(code(daemon.wait().unwrap()), expected, "{script}");
    }
    assert!(Daemon::start(&mut Command::new("/absent")).is_err());
}

#[test]
fn a_wait_ends_at_its_deadline() {
    let (quiet, _other) = UnixStream::pair().unwrap();
    assert_eq!(ready(&[quiet.as_fd()], Some(Instant::now())), [false]);
}
