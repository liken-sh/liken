//! `media-sidecar command` as the kubelet runs it, between a broker and an mpv that the
//! test plays. Each test holds one end of both, so it decides what arrives when.

use std::io::{BufRead, BufReader, Read, Write};
use std::net::{Shutdown, TcpStream};
use std::os::unix::net::{UnixListener, UnixStream};
use std::process::{Child, Command, Stdio};
use std::time::Duration;

use mqtt_client::fake_broker::{FakeBroker, Publish, Session};
use progress_clock::Version;
use serde_json::{Value, json};
use tempfile::TempDir;

const STATUS: &str = "liken/media/plays/house/movie/status";
const AVAILABILITY: &str = "liken/media/plays/house/movie/availability";
const PLAYER: &str = "liken/media/players/house/theater/commands";

/// A playback pod without its containers: the volume with mpv's socket, and the broker.
struct Pod {
    volume: TempDir,
    mpv: UnixListener,
    broker: FakeBroker,
}

impl Pod {
    fn new() -> Self {
        let volume = tempfile::tempdir().unwrap();
        let mpv = UnixListener::bind(volume.path().join("mpv.sock")).unwrap();
        Self {
            volume,
            mpv,
            broker: FakeBroker::new(),
        }
    }

    fn command(&self) -> Command {
        let mut command = Command::new(env!("CARGO_BIN_EXE_media-sidecar"));
        command
            .arg("command")
            .env("MEDIA_IPC_DIRECTORY", self.volume.path())
            .env("MEDIA_BUS_ADDRESS", self.broker.address())
            .env("MEDIA_PLAY_NAMESPACE", "house")
            .env("MEDIA_PLAY_NAME", "movie")
            .env("MEDIA_PLAY_UID", "play-1")
            .env("MEDIA_PLAY_ATTEMPT", "1")
            .env("MEDIA_PLAYER_NAME", "theater")
            .env("MEDIA_POD_UID", "pod-1")
            .env("MEDIA_NEXT", r#"{"title":"The Next","request":{"id":7}}"#);
        command
    }

    /// Starts the container, and gives the two ends that the test holds.
    fn start(&self) -> Running {
        let sidecar = Sidecar(self.command().spawn().unwrap());
        let mut running = Running {
            sidecar,
            session: self.broker.accept(),
            mpv: Mpv::accept(&self.mpv),
        };
        assert_eq!(running.message().payload, b"online pod-1");
        running
    }
}

/// The container. A test that fails leaves none behind.
struct Sidecar(Child);

impl Sidecar {
    fn signal(&self, name: &str) {
        let pid = self.0.id().to_string();
        let sent = Command::new("kill").args([name, &pid]).status().unwrap();
        assert!(sent.success());
    }
}

impl Drop for Sidecar {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

struct Mpv {
    socket: UnixStream,
    lines: BufReader<UnixStream>,
}

impl Mpv {
    /// Waits for the sidecar, and reads the ten properties that it observes.
    fn accept(listener: &UnixListener) -> Self {
        let (socket, _) = listener.accept().unwrap();
        let limit = Some(Duration::from_secs(5));
        socket.set_read_timeout(limit).unwrap();
        let mut mpv = Self {
            lines: BufReader::new(socket.try_clone().unwrap()),
            socket,
        };
        for _ in 0..10 {
            assert_eq!(mpv.next()[0], "observe_property");
        }
        mpv
    }

    fn next(&mut self) -> Value {
        let mut line = String::new();
        self.lines.read_line(&mut line).unwrap();
        serde_json::from_str::<Value>(&line).unwrap()["command"].take()
    }

    fn write(&mut self, event: &Value) {
        writeln!(self.socket, "{event}").unwrap();
    }

    fn property(&mut self, name: &str, value: impl Into<Value>) {
        let value = value.into();
        self.write(&json!({"event": "property-change", "name": name, "data": value}));
    }

    fn says(&mut self, word: &str) {
        self.write(&json!({"event": "client-message", "args": [word]}));
    }

    fn close(&self) {
        self.socket.shutdown(Shutdown::Both).unwrap();
    }

    /// Plays the first item from a position that goes out at once, and seeks within the
    /// second in which no other report goes out.
    fn play_and_seek(&mut self) {
        self.property("time-pos", 60.5);
        self.property("playlist-pos", 0);
        self.property("time-pos", 61.2);
        self.property("time-pos", 4321.9);
    }
}

struct Running {
    sidecar: Sidecar,
    session: Session,
    mpv: Mpv,
}

impl Running {
    fn message(&mut self) -> Publish {
        self.session.next_message().expect("the sidecar went away")
    }

    fn report(&mut self) -> Value {
        let message = self.message();
        assert_eq!(message.topic, STATUS);
        assert!(message.retained);
        serde_json::from_slice(&message.payload).unwrap()
    }

    /// Reads the ending, and what the sidecar does after it until it exits.
    fn ends(mut self) {
        let ending = self.report();
        assert_eq!(ending["position"], "1:12:01");
        assert_eq!(ending["ended"], true);
        self.cleans_up();
    }

    fn cleans_up(mut self) {
        let cleared = self.message();
        assert_eq!((cleared.topic.as_str(), cleared.payload.len()), (STATUS, 0));
        let offline = self.message();
        assert_eq!(offline.topic, AVAILABILITY);
        assert_eq!(offline.payload, b"offline pod-1");
        assert!(cleared.retained && offline.retained);
        assert_eq!(self.session.next_message(), None);
        assert!(self.sidecar.0.wait().unwrap().success());
    }
}

#[test]
fn the_back_key_ends_the_film_with_the_last_position() {
    let pod = Pod::new();
    let mut running = pod.start();
    running.mpv.play_and_seek();
    assert_eq!(running.report()["position"], "0:01:00");
    running.mpv.says("liken-exit");
    assert_eq!(running.mpv.next()[1], "presentation");
    assert_eq!(running.mpv.next()[1], "next");
    assert_eq!(running.mpv.next(), json!(["quit", "0"]));
    running.mpv.close();
    running.ends();
}

#[test]
fn sigterm_ends_the_film_with_the_last_position() {
    let pod = Pod::new();
    let mut running = pod.start();
    running.mpv.play_and_seek();
    assert_eq!(running.report()["position"], "0:01:00");
    // mpv answers after it has written the seek, so the sidecar has read it then.
    running.session.publish(
        "liken/media/plays/house/movie/commands",
        r#"{"action":"pause"}"#,
        false,
    );
    assert_eq!(running.mpv.next()[1], "presentation");
    assert_eq!(running.mpv.next()[1], "next");
    assert_eq!(running.mpv.next(), json!(["no-osd", "cycle", "pause"]));
    running.mpv.property("pause", true);
    assert_eq!(running.report()["position"], "1:12:01");
    running.sidecar.signal("-TERM");
    running.ends();
}

#[test]
fn an_mpv_that_dies_ends_the_film_with_the_last_position() {
    let pod = Pod::new();
    let mut running = pod.start();
    running.mpv.play_and_seek();
    assert_eq!(running.report()["position"], "0:01:00");
    running.mpv.close();
    running.ends();
}

#[test]
fn a_broker_that_is_away_at_the_end_gets_the_ending_when_it_is_back() {
    let pod = Pod::new();
    let mut running = pod.start();
    running.mpv.play_and_seek();
    assert_eq!(running.report()["position"], "0:01:00");
    drop(running.session);
    running.mpv.close();
    let running = Running {
        session: pod.broker.accept(),
        ..running
    };
    running.ends();
}

#[test]
fn what_a_person_asked_for_during_an_outage_does_not_happen_after_it() {
    let pod = Pod::new();
    let mut running = pod.start();
    running.mpv.property("playlist-pos", 0);
    assert_eq!(running.report()["item"], 1);
    running.mpv.says("liken-next");
    let accepted = running.message();
    assert_eq!(
        (accepted.topic.as_str(), accepted.retained),
        (PLAYER, false)
    );
    let accepted: Value = serde_json::from_slice(&accepted.payload).unwrap();
    assert_eq!(accepted["request"], json!({"id": 7}));

    // The client reads the end of the session and dials again, and the broker answers
    // only after the person accepted the offer a second time.
    drop(running.session);
    let waiting: TcpStream = pod.broker.connection();
    running.mpv.says("liken-next");
    running.mpv.property("pause", true);
    running.mpv.says("liken-presentation-request");
    for word in ["presentation", "next", "presentation", "next"] {
        assert_eq!(running.mpv.next()[1], word);
    }
    let mut running = Running {
        session: Session::over(waiting),
        ..running
    };
    assert_eq!(running.message().payload, b"online pod-1");
    assert_eq!(running.report()["paused"], true);
    running.mpv.property("pause", false);
    assert_eq!(running.report()["paused"], false);
}

#[test]
fn a_restarted_sidecar_gives_later_versions() {
    let pod = Pod::new();
    let version = |report: &Value| {
        let version = report["positionVersion"].as_str().unwrap();
        Version::parse(version).unwrap()
    };
    let mut running = pod.start();
    running.mpv.play_and_seek();
    let first = version(&running.report());
    running.sidecar.signal("-KILL");
    drop(running);

    let mut running = pod.start();
    running.mpv.play_and_seek();
    let after = version(&running.report());
    // The first sidecar had reserved a minute of versions.
    assert!(after > first && after.millis > first.millis + 50_000);
}

#[test]
fn the_metrics_say_what_mpv_decodes() {
    let pod = Pod::new();
    let port = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let address = port.local_addr().unwrap().to_string();
    drop(port);
    let sidecar = Sidecar(
        (pod.command())
            .env("MEDIA_METRICS_ADDRESS", &address)
            .env("MEDIA_VERSION", "dev")
            .spawn()
            .unwrap(),
    );
    let mut running = Running {
        sidecar,
        session: pod.broker.accept(),
        mpv: Mpv::accept(&pod.mpv),
    };
    assert_eq!(running.message().payload, b"online pod-1");
    running.mpv.property("playlist-pos", 0);
    running.report();
    running.mpv.property("current-tracks/video/codec", "hevc");
    running.mpv.property("hwdec-current", "vaapi");
    running.mpv.property("frame-drop-count", 3);
    running.mpv.property("pause", true);
    assert_eq!(running.report()["paused"], true);

    let mut scrape = TcpStream::connect(&address).unwrap();
    write!(
        scrape,
        "GET /metrics HTTP/1.1\r\nHost: pod\r\nConnection: close\r\n\r\n"
    )
    .unwrap();
    let mut text = String::new();
    scrape.read_to_string(&mut text).unwrap();
    for line in [
        r#"liken_build_info{component="media-command",version="dev"} 1"#,
        r#"media_decode_info{codec="hevc",hardware="true"} 1"#,
        "media_dropped_frames_total 3",
        "media_av_delay_seconds 0",
    ] {
        assert!(text.lines().any(|found| found == line), "{line} in {text}");
    }
    assert!(text.contains("\nprocess_resident_memory_bytes "));
}

#[test]
fn a_sidecar_that_cannot_start_says_why() {
    let pod = Pod::new();
    for (name, value, says) in [
        ("MEDIA_BUS_ADDRESS", "nowhere", "MEDIA_BUS_ADDRESS"),
        ("MEDIA_PLAY_ATTEMPT", "0", "MEDIA_PLAY_ATTEMPT"),
        ("MEDIA_IPC_DIRECTORY", "/dev/null", "progress-clock"),
    ] {
        let output = (pod.command().env(name, value).stderr(Stdio::piped()))
            .output()
            .unwrap();
        let error = String::from_utf8(output.stderr).unwrap();
        assert!(!output.status.success() && error.contains(says), "{error}");
    }
    let output = Command::new(env!("CARGO_BIN_EXE_media-sidecar"))
        .output()
        .unwrap();
    assert!(!output.status.success());
    assert!(output.stderr.starts_with(b"usage: media-sidecar"));
}
