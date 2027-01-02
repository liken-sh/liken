//! The watch of the registration on real sockets. The test gives the watch its time, so the
//! minutes of the rules take no time here.

mod bus;

use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use audio_daemons::registration::ANSWER_LIMIT;
use audio_daemons::watch::RegistrationWatch;
use audio_daemons::wireplumber::Watch;
use bus::{FakeBus, State, bluetoothd, changed};
use supervise::daemon::ready;
use supervise::scene::{LIMIT, Scene};
use zbus::Message;

/// A watch whose clock the test moves.
struct Clocked {
    watch: RegistrationWatch,
    began: Instant,
    now: Instant,
}

impl Clocked {
    fn new(address: &str) -> Clocked {
        let began = Instant::now();
        let mut clocked = Clocked {
            watch: RegistrationWatch::new(address, began),
            began,
            now: began,
        };
        assert!(!clocked.at(0));
        clocked
    }

    /// Moves the clock, and lets the bus answer. It reports whether the registration is lost.
    fn at(&mut self, seconds: u64) -> bool {
        self.now = self.began + Duration::from_secs(seconds);
        let limit = Instant::now() + LIMIT;
        let mut lost = self.watch.is_lost(self.now);
        while !lost && self.waits_for_an_answer() {
            assert!(Instant::now() < limit, "the bus did not answer");
            ready(&[self.watch.socket().unwrap()], Some(limit));
            lost = self.watch.is_lost(self.now);
        }
        lost
    }

    fn waits_for_an_answer(&self) -> bool {
        self.watch.socket().is_some() && self.watch.deadline() == self.now + ANSWER_LIMIT
    }

    /// Waits for a message that the bus sends by itself.
    fn hears(&mut self, seconds: u64) -> bool {
        assert!(
            ready(
                &[self.watch.socket().unwrap()],
                Some(Instant::now() + LIMIT)
            )[0]
        );
        self.at(seconds)
    }

    /// The seconds from the start to the next thing that is due.
    fn next(&self) -> u64 {
        (self.watch.deadline() - self.began).as_secs()
    }
}

fn registered() -> State {
    State {
        adapter: true,
        registered: true,
        ..State::default()
    }
}

fn address(scene: &Scene) -> String {
    format!("unix:path={}", scene.path("bus").display())
}

#[test]
fn a_loss_is_reported_at_the_third_check() {
    let scene = Scene::default();
    let bus = FakeBus::start(&scene.path("bus"), registered());
    let mut watch = Clocked::new(&address(&scene));
    assert_eq!(watch.next(), 300);

    bus.change(|state| state.registered = false);
    bus.send(&changed());
    assert!(!watch.hears(10));
    assert!(!watch.at(30));
    assert!(!watch.at(49));
    assert!(watch.at(50));
}

/// The loss of the old bluetoothd says nothing about the new one.
#[test]
fn another_owner_of_the_name_starts_a_new_connection() {
    let scene = Scene::default();
    let bus = FakeBus::start(&scene.path("bus"), registered());
    let mut watch = Clocked::new(&address(&scene));
    bus.change(|state| state.registered = false);
    bus.send(&changed());
    assert!(!watch.hears(10));
    assert!(!watch.at(30));

    let owner = Message::signal(
        "/org/freedesktop/DBus",
        "org.freedesktop.DBus",
        "NameOwnerChanged",
    )
    .build(&("org.bluez", ":1.6", ":1.9"))
    .unwrap();
    bus.send(&owner);
    assert!(!watch.hears(40));
    assert!(watch.watch.socket().is_none());
    assert_eq!(watch.next(), 41);
    assert!(!watch.at(41));
    assert!(!watch.at(61));
    assert!(watch.at(81));
}

#[test]
fn a_bus_that_closes_gets_a_new_connection() {
    let scene = Scene::default();
    let bus = FakeBus::start(&scene.path("bus"), registered());
    let mut watch = Clocked::new(&address(&scene));
    bus.close();
    assert!(!watch.hears(10));
    assert!(watch.watch.socket().is_none());
    assert!(!watch.at(11));
    assert_eq!(watch.next(), 311);
}

/// A bus that says nothing gets its three seconds, and the watch never waits for it.
#[test]
fn a_bus_that_does_not_answer_is_given_up() {
    for hangs in ["Hello", "AddMatch", "GetManagedObjects"] {
        let scene = Scene::default();
        let _bus = FakeBus::start(
            &scene.path("bus"),
            State {
                hangs,
                ..registered()
            },
        );
        let began = Instant::now();
        let mut watch = RegistrationWatch::new(&address(&scene), began);
        assert!(!watch.is_lost(began));
        assert!(!watch.is_lost(began + Duration::from_secs(3)));
        assert!(watch.socket().is_none(), "{hangs}");
        assert_eq!(watch.deadline(), began + Duration::from_secs(4), "{hangs}");
    }
}

#[test]
fn a_bus_that_cannot_be_used_is_tried_again() {
    let scene = Scene::default();
    let _bus = FakeBus::start(
        &scene.path("bus"),
        State {
            rejects: true,
            ..registered()
        },
    );
    let absent = format!("unix:path={}", scene.path("absent").display());
    for address in [address(&scene), absent, "tcp:host=localhost".into()] {
        let mut watch = Clocked::new(&address);
        assert!(watch.watch.socket().is_none(), "{address}");
        assert_eq!(watch.next(), 1, "{address}");
        assert!(!watch.at(1));
        assert_eq!(watch.next(), 3, "{address}");
    }
}

/// The rules and the signals with a real dbus-daemon, which checks each rule and delivers only
/// what a rule asks for.
#[test]
fn a_real_bus_accepts_the_rules_and_delivers_the_signals() {
    let scene = Scene::default();
    let path = scene.path("bus");
    let mut daemon = std::process::Command::new("dbus-daemon")
        .args(["--session", "--nofork", "--nopidfile", "--print-address"])
        .arg(format!("--address=unix:path={}", path.display()))
        .stdout(std::process::Stdio::piped())
        .spawn()
        .expect("the package dbus-daemon is installed");
    // The daemon prints its address when it accepts connections.
    let mut printed = std::io::BufReader::new(daemon.stdout.take().unwrap());
    std::io::BufRead::read_line(&mut printed, &mut String::new()).unwrap();
    let state = Arc::new(Mutex::new(registered()));
    let mut bluez = bluetoothd(&path, state.clone());
    let mut watch = Clocked::new(&address(&scene));
    assert_eq!(watch.next(), 300);

    state.lock().unwrap().registered = false;
    std::io::Write::write_all(&mut bluez, changed().data()).unwrap();
    assert!(!watch.hears(10));
    assert_eq!(watch.next(), 30);

    bluez.shutdown(std::net::Shutdown::Both).unwrap();
    assert!(!watch.hears(20));
    assert!(
        watch.watch.socket().is_none(),
        "the end of bluetoothd changes the owner of its name"
    );
    daemon.kill().unwrap();
    daemon.wait().unwrap();
}
