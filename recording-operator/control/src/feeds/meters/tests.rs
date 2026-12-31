use std::sync::atomic::{AtomicUsize, Ordering};

use serde::Deserialize;
use tokio::sync::mpsc;

use super::*;
use crate::time::Span;

const MIXER: &str = "mixer.example.com";

/// How long a subscription lasts.
const SUBSCRIPTION: Duration = Duration::from_secs(10);

/// A mixer in memory. It answers a request for levels as a mixer does, and refuses to be
/// sent anything else.
#[derive(Clone, Default)]
struct FakeMixer(Arc<Mutex<State>>);

#[derive(Default)]
struct State {
    off: bool,
    /// How many of the next requests get lost.
    drops: usize,
    dials: usize,
    requests: usize,
    subscriber: Option<(mpsc::UnboundedSender<Vec<u8>>, Instant)>,
}

struct Connection {
    mixer: FakeMixer,
    here: mpsc::UnboundedSender<Vec<u8>>,
    packets: tokio::sync::Mutex<mpsc::UnboundedReceiver<Vec<u8>>>,
    open: Arc<AtomicUsize>,
}

impl Mixer for Connection {
    fn send<'a>(&'a self, packet: &'a [u8]) -> Attempt<'a, ()> {
        assert_eq!(
            packet,
            levels::REQUEST,
            "a request for levels, and no setting"
        );
        let mut mixer = lock(&self.mixer.0);
        mixer.requests += 1;
        if mixer.drops > 0 {
            mixer.drops -= 1;
        } else if !mixer.off {
            mixer.subscriber = Some((self.here.clone(), Instant::now() + SUBSCRIPTION));
        }
        Box::pin(async { Ok(()) })
    }

    fn receive<'a>(&'a self, packet: &'a mut [u8]) -> Attempt<'a, usize> {
        Box::pin(async move {
            let sent = self.packets.lock().await.recv().await.expect("a sender");
            if sent.is_empty() {
                return Err(io::Error::from_raw_os_error(111));
            }
            packet[..sent.len()].copy_from_slice(&sent);
            Ok(sent.len())
        })
    }
}

impl Drop for Connection {
    fn drop(&mut self) {
        self.open.fetch_sub(1, Ordering::Relaxed);
    }
}

impl FakeMixer {
    fn dial(&self, open: Arc<AtomicUsize>) -> Dial {
        let mixer = self.clone();
        Arc::new(move |endpoint| {
            assert_eq!(endpoint.to_string(), "mixer.example.com:10024");
            lock(&mixer.0).dials += 1;
            open.fetch_add(1, Ordering::Relaxed);
            let (here, packets) = mpsc::unbounded_channel();
            let connection = Connection {
                mixer: mixer.clone(),
                here,
                packets: tokio::sync::Mutex::new(packets),
                open: open.clone(),
            };
            Box::pin(async { Ok(Box::new(connection) as Box<dyn Mixer>) })
        })
    }

    /// Sends a packet to a subscriber.
    fn sends(&self, packet: Vec<u8>) {
        if let Some((to, until)) = &lock(&self.0).subscriber
            && Instant::now() < *until
        {
            let _ = to.send(packet);
        }
    }

    /// Sends the bank every 50 ms with one level in it.
    async fn plays(&self, time: Duration, level: f64) {
        for _ in 0..time.as_millis() / 50 {
            self.sends(packet(&[(6, level)]));
            sleep(Duration::from_millis(50)).await;
        }
    }
}

#[expect(clippy::cast_possible_truncation, reason = "a level of a test fits")]
fn packet(levels: &[(usize, f64)]) -> Vec<u8> {
    let mut packet = b"/meters/1\0\0\0,b\0\0\0\0\0\x54\x28\0\0\0".to_vec();
    let mut bank = [-32768_i16; BANK_SIZE];
    for (place, level) in levels {
        bank[*place] = (level * 256.0) as i16;
    }
    packet.extend(bank.iter().flat_map(|level| level.to_le_bytes()));
    packet
}

type Delivered = Arc<Mutex<Vec<Result<Levels, String>>>>;

struct Rig {
    mixer: FakeMixer,
    delivered: Delivered,
    open: Arc<AtomicUsize>,
    task: Task,
}

/// Follows the levels of a mixer.
async fn rig() -> Rig {
    let (mixer, delivered, open) = (FakeMixer::default(), Delivered::default(), Arc::default());
    let to = delivered.clone();
    let task = Task(tokio::spawn(follow(
        mixer.dial(Arc::clone(&open)),
        MIXER.to_owned(),
        move |levels| lock(&to).push(levels),
    )));
    settled().await;
    Rig {
        mixer,
        delivered,
        open,
        task,
    }
}

/// Lets every task do what it can now.
async fn settled() {
    sleep(Duration::from_nanos(1)).await;
}

impl Rig {
    fn levels(&self) -> Vec<Levels> {
        lock(&self.delivered).iter().flatten().copied().collect()
    }

    fn failures(&self) -> Vec<String> {
        let delivered = lock(&self.delivered);
        delivered.iter().filter_map(|d| d.clone().err()).collect()
    }
}

#[derive(Deserialize)]
struct Shared {
    request: String,
    places: Vec<String>,
    packets: Vec<Packet>,
}

#[derive(Deserialize)]
struct Packet {
    name: String,
    packet: String,
    levels: Option<Vec<f64>>,
}

fn shared() -> Shared {
    let text = include_str!("../../../../../studio-operator/behringer/testdata/levels.json");
    serde_json::from_str(text).expect("the file has the packets")
}

fn bytes(hex: &str) -> Vec<u8> {
    (0..hex.len() / 2)
        .map(|at| u8::from_str_radix(&hex[2 * at..2 * at + 2], 16).expect("a byte"))
        .collect()
}

#[test]
fn a_packet_has_the_levels_that_the_operator_reads_in_it() {
    let shared = shared();
    assert_eq!(bytes(&shared.request), levels::REQUEST);
    for case in shared.packets {
        let got = Levels::read(&bytes(&case.packet)).map(|levels| levels.0.to_vec());
        assert_eq!(got, case.levels, "{}", case.name);
    }
}

#[test]
fn every_signal_has_its_place_in_the_bank() {
    let places = shared().places;
    for (at, signal) in places.iter().enumerate() {
        assert_eq!(place(signal), Some(at), "{signal}");
    }
    for other in [
        "", "Ch17", "Ch00", "Ch1", "Ch+1", "Fx5L", "Fx1", "Bus7", "Send5", "l",
    ] {
        assert_eq!(place(other), None, "{other}");
    }
}

#[test]
fn the_address_of_a_mixer_has_one_form() {
    for (address, want) in [
        ("192.0.2.7", "192.0.2.7:10024"),
        ("192.0.2.7:10023", "192.0.2.7:10023"),
        ("Mixer.Example.com", "mixer.example.com:10024"),
        ("mixer.example.com:", "mixer.example.com:10024"),
        ("2001:DB8:0::1", "[2001:db8::1]:10024"),
        ("[2001:db8::1]", "[2001:db8::1]:10024"),
        ("[2001:db8:0:0::1]:10023", "[2001:db8::1]:10023"),
        ("fe80::1%ETH0", "[fe80::1%eth0]:10024"),
    ] {
        assert_eq!(Endpoint::of(address).to_string(), want, "{address}");
    }
}

/// The subscription ends 10 seconds after a request, and one lost request must not end
/// it.
#[tokio::test(start_paused = true)]
async fn the_levels_keep_coming_through_a_lost_renewal() {
    let rig = rig().await;
    rig.mixer.plays(Duration::from_secs(30), -20.0).await;
    lock(&rig.mixer.0).drops = 1;
    rig.mixer.plays(Duration::from_secs(30), -20.0).await;
    assert_eq!((rig.levels().len(), rig.failures()), (1200, vec![]));
    let mixer = lock(&rig.mixer.0);
    assert_eq!((mixer.dials, mixer.requests), (1, 16));
}

/// A mixer that turns off is one failure, however often the feed tries again.
#[tokio::test(start_paused = true)]
async fn the_levels_stop_and_come_back_with_the_mixer() {
    let rig = rig().await;
    rig.mixer.plays(Duration::from_secs(1), -20.0).await;
    {
        let mut mixer = lock(&rig.mixer.0);
        (mixer.off, mixer.subscriber) = (true, None);
    }
    sleep(Duration::from_secs(600)).await;
    let why = "mixer.example.com:10024 sent no levels for 5s";
    assert_eq!(rig.failures(), [why]);
    assert!(lock(&rig.mixer.0).dials <= 15);
    let before = rig.levels().len();
    lock(&rig.mixer.0).off = false;
    rig.mixer.plays(Duration::from_secs(120), -20.0).await;
    assert!(rig.levels().len() > before);
}

#[tokio::test(start_paused = true)]
async fn a_refused_connection_is_one_failure_with_its_reason() {
    let rig = rig().await;
    for _ in 0..3 {
        rig.mixer.sends(vec![]);
        settled().await;
    }
    let why = "reading from mixer.example.com:10024: connection refused";
    assert_eq!(rig.failures(), [why]);
}

#[tokio::test(start_paused = true)]
async fn a_socket_that_does_not_open_is_one_failure_with_its_reason() {
    let failures = Arc::new(Mutex::new(vec![]));
    let to = failures.clone();
    let dial: Dial = Arc::new(|_| Box::pin(async { Err(io::Error::other("no more files")) }));
    let task = Task(tokio::spawn(follow(
        dial,
        MIXER.to_owned(),
        move |levels| {
            lock(&to).push(levels.err());
        },
    )));
    sleep(Duration::from_secs(60)).await;
    drop(task);
    let why = "opening a connection to mixer.example.com:10024: no more files";
    assert_eq!(*lock(&failures), [Some(why.to_owned())]);
}

#[tokio::test(start_paused = true)]
async fn the_socket_closes_with_the_feed() {
    let rig = rig().await;
    assert_eq!(rig.open.load(Ordering::Relaxed), 1);
    drop(rig.task);
    settled().await;
    assert_eq!(rig.open.load(Ordering::Relaxed), 0);
}

/// The screen draws less often than the mixer sends, and a clip can be one hit of a drum.
#[tokio::test(start_paused = true)]
async fn the_highest_levels_since_the_last_look_stay() {
    let mixer = FakeMixer::default();
    let clock = Clock::at(Time::from_nanoseconds(1_798_000_000_000_000_000));
    let feed = MeterFeed::start(
        mixer.dial(Arc::default()),
        MIXER.to_owned(),
        clock.clone(),
        Arc::new(|| {}),
    );
    settled().await;
    assert_eq!(feed.take(), (Loudness::default(), Time::NEVER));
    for levels in [[(6, -3.0), (7, -30.0)], [(6, -18.0), (7, -12.0)]] {
        mixer.sends(packet(&levels));
        sleep(Duration::from_millis(50)).await;
    }
    let (loudness, heard_at) = feed.take();
    assert_eq!(loudness.peaks()[6..9], [-3.0, -12.0, -128.0]);
    assert_eq!(heard_at, clock.now() - Span::millis(50));
    assert_eq!(feed.take().0, Loudness::default());
}
