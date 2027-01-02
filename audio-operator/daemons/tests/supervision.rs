//! The supervision of each daemon, with a shell script as the daemon. Each daemon here is a
//! real child process. `testdata/supervision.json` has what happens, how often the daemon
//! starts, and the status at the end.

use std::fs;
use std::io::{Read, Write};
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use std::time::{Duration, Instant, SystemTime};

use audio_daemons::{pipewire, wireplumber};
use rustix::net::{AddressFamily, SocketAddrUnix, SocketType, bind, listen, socket};
use rustix::process::Signal;
use serde::Deserialize;
use supervise::scene::{LIMIT, Scene};
use supervise::signals::Signals;

#[derive(Deserialize)]
struct Case {
    name: String,
    daemon: String,
    script: String,
    events: Option<Vec<String>>,
    starts: usize,
    status: i32,
}

/// The daemon and PipeWire's socket, as the containers have them.
struct Pod {
    scene: Scene,
    drop_in: PathBuf,
    socket: PathBuf,
    pipewire: Option<UnixListener>,
    terminate: UnixStream,
    interrupt: UnixStream,
    /// A byte here loses the registration.
    bluetoothd: UnixStream,
}

/// A watch that reports a loss when a byte arrives. It counts the watches that exist.
struct Watch {
    lost: UnixStream,
    watches: Arc<AtomicUsize>,
}

impl wireplumber::Watch for Watch {
    fn socket(&self) -> Option<BorrowedFd<'_>> {
        Some(self.lost.as_fd())
    }

    fn deadline(&self) -> Instant {
        Instant::now() + LIMIT
    }

    fn is_lost(&mut self, _: Instant) -> bool {
        // The watch of the last WirePlumber has to be gone when the next one starts.
        assert_eq!(self.watches.load(Ordering::SeqCst), 1);
        self.lost.read(&mut [0]).is_ok()
    }
}

impl Drop for Watch {
    fn drop(&mut self) {
        self.watches.fetch_sub(1, Ordering::SeqCst);
    }
}

impl Pod {
    fn write(&self, path: &PathBuf, at: SystemTime) {
        let staged = path.with_extension("new");
        fs::write(&staged, "new").unwrap();
        fs::File::options()
            .write(true)
            .open(&staged)
            .unwrap()
            .set_modified(at)
            .unwrap();
        fs::rename(staged, path).unwrap();
    }

    fn end_pipewire(&mut self) {
        self.pipewire = None;
    }

    fn start_pipewire(&mut self) {
        let _ = fs::remove_file(&self.socket);
        self.pipewire = Some(UnixListener::bind(&self.socket).unwrap());
    }

    /// Does one event, and returns how many starts it waited for.
    fn happens(&mut self, event: &str) -> usize {
        let hour = Duration::from_secs(3600);
        match event {
            "write the drop-in" => {
                self.write(&self.drop_in, SystemTime::now() + Duration::from_secs(1));
                self.scene.started();
                return 1;
            }
            "started" => {
                self.scene.started();
                return 1;
            }
            "write an old drop-in" => self.write(&self.drop_in, SystemTime::now() - hour),
            "write another file" => {
                self.write(
                    &self.drop_in.with_file_name("70-other.conf"),
                    SystemTime::now() + hour,
                );
            }
            "remove the drop-in" => fs::remove_file(&self.drop_in).unwrap(),
            "replace PipeWire" => {
                self.end_pipewire();
                self.start_pipewire();
            }
            "end PipeWire" => self.end_pipewire(),
            "start PipeWire" => self.start_pipewire(),
            // A server binds its socket, and accepts connections only after the next step.
            "bind PipeWire" => {
                let socket = socket(AddressFamily::UNIX, SocketType::STREAM, None).unwrap();
                fs::remove_file(&self.socket).unwrap();
                bind(&socket, &SocketAddrUnix::new(&self.socket).unwrap()).unwrap();
                self.pipewire = Some(socket.into());
            }
            "listen" => listen(self.pipewire.as_ref().unwrap(), 8).unwrap(),
            "reaped" => self.scene.reaped(),
            "lose the registration" => self.bluetoothd.write_all(&[1]).unwrap(),
            "stop TERM" => self.terminate.write_all(&[1]).unwrap(),
            "stop INT" => self.interrupt.write_all(&[1]).unwrap(),
            _ => self.scene.signal(match event {
                "kill KILL" => Signal::KILL,
                "kill TERM" => Signal::TERM,
                "kill USR1" => Signal::USR1,
                _ => panic!("unknown event {event}"),
            }),
        }
        0
    }
}

/// Runs one case, and returns how often the daemon started and the status at the end.
fn run(case: &Case) -> (usize, i32) {
    let scene = Scene::default();
    let directory = scene.path("conf");
    fs::create_dir(&directory).unwrap();
    let drop_in = directory.join("60-liken-outputs.conf");
    fs::write(&drop_in, "").unwrap();
    let socket = scene.path("pipewire-0");
    let program = scene.daemon(&case.script);
    let (stop, terminate) = UnixStream::pair().unwrap();
    let (stop_too, interrupt) = UnixStream::pair().unwrap();
    let signals = Signals::from_sockets(stop, stop_too).unwrap();
    let (lost, bluetoothd) = UnixStream::pair().unwrap();
    lost.set_nonblocking(true).unwrap();
    let mut pod = Pod {
        scene,
        drop_in,
        socket,
        pipewire: None,
        terminate,
        interrupt,
        bluetoothd,
    };
    pod.start_pipewire();

    let supervisor = if case.daemon == "pipewire" {
        let paths = pipewire::Paths {
            program,
            drop_in: pod.drop_in.clone(),
            socket: pod.socket.clone(),
        };
        thread::spawn(move || pipewire::run(&paths, &signals))
    } else {
        let paths = wireplumber::Paths {
            program,
            socket: pod.socket.clone(),
            termination_log: pod.scene.path("termination-log"),
        };
        let watches = Arc::new(AtomicUsize::new(0));
        let watch = move || {
            watches.fetch_add(1, Ordering::SeqCst);
            Some(Watch {
                lost: lost.try_clone().unwrap(),
                watches: watches.clone(),
            })
        };
        thread::spawn(move || wireplumber::run(&paths, &[], &signals, watch))
    };
    let mut starts = 0;
    if !case.script.is_empty() {
        pod.scene.started();
        starts += 1;
    }
    for event in case.events.iter().flatten() {
        starts += pod.happens(event);
    }
    let status = supervisor.join().unwrap();
    // The kubelet shows the text of this file as the reason of the restart.
    let reason = fs::read_to_string(pod.scene.path("termination-log")).unwrap_or_default();
    let lost = case
        .events
        .iter()
        .flatten()
        .any(|event| event == "lose the registration");
    assert_eq!(
        reason.contains("WirePlumber has no Bluetooth media endpoint registration"),
        lost,
        "{reason}"
    );
    (starts + pod.scene.more_starts(), status)
}

#[test]
fn each_daemon_starts_and_ends_as_recorded() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../testdata/supervision.json")).unwrap();
    assert!(cases.len() >= 19);
    for case in &cases {
        assert_eq!(run(case), (case.starts, case.status), "{}", case.name);
    }
}

/// While PipeWire is away, its container waits for the kubelet's crash backoff. WirePlumber follows
/// the new one, and a stop of the pod doesn't wait for it.
#[test]
fn wireplumber_waits_while_pipewire_is_away() {
    let waits = ["end PipeWire", "kill TERM", "reaped"];
    for (then, starts, status) in [
        (vec!["start PipeWire", "started", "kill KILL"], 2, 137),
        (
            vec!["bind PipeWire", "listen", "started", "kill KILL"],
            2,
            137,
        ),
        (vec!["stop TERM"], 1, 143),
        (vec!["stop INT"], 1, 130),
    ] {
        let case = Case {
            name: then.join(", "),
            daemon: "wireplumber".into(),
            script: "echo start >> \"$STARTS\"; exec sleep 60".into(),
            events: Some(waits.iter().chain(&then).map(ToString::to_string).collect()),
            starts,
            status,
        };
        assert_eq!(run(&case), (starts, status), "{}", case.name);
    }
}
