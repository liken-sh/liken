//! What a daemon inherits from the program, and the program's own signals. The handlers of a
//! signal belong to a whole process, so these tests run this test program once more, with one
//! test that stands for the program.

use std::fs;
use std::os::unix::net::UnixListener;
use std::process::{Child, Command};

use audio_daemons::pipewire;
use rustix::process::{Pid, Signal, kill_process};
use supervise::scene::Scene;
use supervise::signals::Signals;

const SCENE: &str = "AUDIO_DAEMONS_SCENE";

/// The program, with other paths. Only the tests below run it.
#[test]
#[ignore = "the other tests run it as a process"]
fn the_program() {
    let signals = Signals::install().unwrap();
    let scene = std::path::PathBuf::from(std::env::var_os(SCENE).unwrap());
    let paths = pipewire::Paths {
        program: scene.join("daemon").into(),
        drop_in: scene.join("60-liken-outputs.conf"),
        socket: scene.join("pipewire-0"),
    };
    std::process::exit(pipewire::run(&paths, &signals));
}

fn program(scene: &Scene) -> Child {
    Command::new(std::env::current_exe().unwrap())
        .args(["--ignored", "--exact", "the_program", "--nocapture"])
        .env(SCENE, scene.path(""))
        .spawn()
        .unwrap()
}

fn send(program: &Child, signal: Signal) {
    kill_process(Pid::from_child(program), signal).unwrap();
}

/// A blocked or an ignored signal stays so after an exec, and PipeWire would never see its
/// SIGTERM.
#[test]
fn the_daemon_starts_with_no_signal_blocked_or_ignored() {
    let mut scene = Scene::default();
    let status = scene.path("status");
    scene.daemon(&format!(
        "cat /proc/self/status > {}; echo start > $STARTS",
        status.display()
    ));
    let code = program(&scene).wait().unwrap().code();
    scene.started();

    assert_eq!(code, Some(0));
    let status = fs::read_to_string(status).unwrap();
    for field in ["SigBlk:", "SigIgn:"] {
        let signals = status
            .lines()
            .find_map(|line| line.strip_prefix(field))
            .unwrap();
        // The last digits are the standard signals. The process that runs the tests can pass on an
        // ignored realtime signal.
        assert!(signals.ends_with("00000000"), "{field} {signals}");
    }
}

#[test]
fn the_program_passes_its_signals_to_the_daemon() {
    for (signal, name) in [(Signal::TERM, "TERM"), (Signal::INT, "INT")] {
        let mut scene = Scene::default();
        scene.daemon(&format!(
            "sleep 60 & child=$!; trap 'kill $child; exit 7' {name}; echo start > $STARTS; wait $child"
        ));
        let mut program = program(&scene);
        scene.started();
        send(&program, signal);
        assert_eq!(program.wait().unwrap().code(), Some(7), "{name}");
    }
}

#[test]
fn a_daemon_that_is_killed_ends_the_program_with_137() {
    let mut scene = Scene::default();
    scene.daemon("echo start > $STARTS; exec sleep 60");
    let mut program = program(&scene);
    scene.started();
    scene.signal(Signal::KILL);
    assert_eq!(program.wait().unwrap().code(), Some(137));
}

/// Two restarts in a row leave the program, and so the container, as they were.
#[test]
fn a_planned_restart_keeps_the_program() {
    let mut scene = Scene::default();
    let _pipewire = UnixListener::bind(scene.path("pipewire-0")).unwrap();
    scene.daemon("echo start > $STARTS; exec sleep 60");
    let mut program = program(&scene);
    scene.started();
    for _ in 0..2 {
        let staged = scene.path("staged");
        fs::write(&staged, "new").unwrap();
        let later = std::time::SystemTime::now() + std::time::Duration::from_secs(1);
        fs::File::options()
            .write(true)
            .open(&staged)
            .unwrap()
            .set_modified(later)
            .unwrap();
        fs::rename(&staged, scene.path("60-liken-outputs.conf")).unwrap();
        scene.started();
        assert!(program.try_wait().unwrap().is_none());
    }
    send(&program, Signal::TERM);
    assert_eq!(program.wait().unwrap().code(), Some(143));
}

#[test]
fn a_directory_that_is_not_there_ends_the_program() {
    let scene = Scene::default();
    let paths = pipewire::Paths {
        program: "/bin/true".into(),
        drop_in: scene.path("absent/60-liken-outputs.conf"),
        socket: scene.path("pipewire-0"),
    };
    let (_stop, terminate) = std::os::unix::net::UnixStream::pair().unwrap();
    let (_stop_too, interrupt) = std::os::unix::net::UnixStream::pair().unwrap();
    assert_eq!(
        pipewire::run(
            &paths,
            &Signals::from_sockets(terminate, interrupt).unwrap()
        ),
        1
    );
}

#[test]
fn an_unknown_mode_is_refused() {
    let program = Command::new(env!("CARGO_BIN_EXE_audio-daemons"))
        .arg("operate")
        .output()
        .unwrap();
    assert_eq!(program.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&program.stderr).contains("usage: audio-daemons"));
}
