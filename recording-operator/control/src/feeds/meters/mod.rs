//! The levels of the inputs of a mixer, from the mixer itself. It is a Behringer of the X
//! Air series, and speaks Open Sound Control over UDP. The mixer measures its own
//! signals and sends numbers, so nobody can hear the room through this.
//!
//! `studio-operator` has the same protocol in its Go package `behringer`, for the names
//! and the mutes. The tests of both read `behringer/testdata/levels.json`.

mod endpoint;
mod levels;

use std::future::Future;
use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use tokio::net::{UdpSocket, lookup_host};
use tokio::time::{Instant, MissedTickBehavior, interval, sleep, sleep_until, timeout};

pub use endpoint::Endpoint;
pub use levels::{BANK_SIZE, Levels, place};

use super::http::{Task, words};
use super::{Tell, lock};
use crate::now::Clock;
use crate::room::loudness::Loudness;
use crate::time::Time;

/// A subscription ends after 10 seconds, and after 5 with some requests of this kind, as
/// others have measured. One lost request must not end it.
const RENEWAL: Duration = Duration::from_secs(4);

/// How long the mixer can send no levels. One renewal happens in that time.
const SILENCE: Duration = Duration::from_secs(5);

/// A mixer that is off stays off for hours, and nothing announces that it came back: UDP
/// has no connection to refuse or accept, and the mixer sends nothing until a client
/// asks. So the client has to ask on a timer. The wait doubles up to the longest, because
/// an attempt resolves the mixer's name and sends to a network where nobody listens. The
/// longest is also about how long a person waits after they turn the mixer on.
const FIRST_WAIT: Duration = Duration::from_secs(5);
const LONGEST_WAIT: Duration = Duration::from_secs(60);

const DIAL_PATIENCE: Duration = Duration::from_secs(5);

/// Far more than any packet that this module asks for. What doesn't fit is lost.
const MOST_IN_A_PACKET: usize = 8192;

pub type Attempt<'a, T> = Pin<Box<dyn Future<Output = io::Result<T>> + Send + 'a>>;

/// A socket that sends to one mixer and receives from it.
pub trait Mixer: Send + Sync {
    fn send<'a>(&'a self, packet: &'a [u8]) -> Attempt<'a, ()>;
    /// Returns the size of the next packet.
    fn receive<'a>(&'a self, packet: &'a mut [u8]) -> Attempt<'a, usize>;
}

/// Opens a socket.
pub type Dial = Arc<dyn Fn(Endpoint) -> Attempt<'static, Box<dyn Mixer>> + Send + Sync>;

impl Mixer for UdpSocket {
    fn send<'a>(&'a self, packet: &'a [u8]) -> Attempt<'a, ()> {
        Box::pin(async move { self.send(packet).await.map(|_| ()) })
    }

    fn receive<'a>(&'a self, packet: &'a mut [u8]) -> Attempt<'a, usize> {
        Box::pin(self.recv(packet))
    }
}

#[must_use]
pub fn udp() -> Dial {
    Arc::new(|endpoint| {
        Box::pin(async move {
            let to = (endpoint.host.as_str(), endpoint.number()?);
            let mut failure = io::Error::other("the host has no address");
            for address in lookup_host(to).await? {
                let any = if address.is_ipv4() {
                    "0.0.0.0:0"
                } else {
                    "[::]:0"
                };
                let socket = UdpSocket::bind(any).await?;
                match socket.connect(address).await {
                    Ok(()) => return Ok(Box::new(socket) as Box<dyn Mixer>),
                    Err(error) => failure = error,
                }
            }
            Err(failure)
        })
    })
}

/// Delivers the levels of a mixer for as long as it is polled. When they stop, `deliver`
/// gets the reason once. The next levels show that the mixer is back.
pub async fn follow(
    dial: Dial,
    address: String,
    mut deliver: impl FnMut(Result<Levels, String>) + Send,
) {
    let endpoint = Endpoint::of(&address);
    let (mut wait, mut reported) = (FIRST_WAIT, false);
    loop {
        let why = follow_once(&dial, &endpoint, |levels| {
            (wait, reported) = (FIRST_WAIT, false);
            deliver(Ok(levels));
        })
        .await;
        if !reported {
            deliver(Err(why));
            reported = true;
        }
        sleep(wait).await;
        wait = LONGEST_WAIT.min(2 * wait);
    }
}

/// Delivers levels from one socket, and returns why they stopped.
async fn follow_once(dial: &Dial, endpoint: &Endpoint, mut deliver: impl FnMut(Levels)) -> String {
    let opening = |why: String| format!("opening a connection to {endpoint}: {why}");
    let mixer = match timeout(DIAL_PATIENCE, dial(endpoint.clone())).await {
        Err(_) => return opening("the lookup of the host took too long".to_owned()),
        Ok(Err(error)) => return opening(words(&error)),
        Ok(Ok(mixer)) => mixer,
    };
    let mut renewal = interval(RENEWAL);
    renewal.set_missed_tick_behavior(MissedTickBehavior::Skip);
    let mut until = Instant::now() + SILENCE;
    let mut packet = [0; MOST_IN_A_PACKET];
    loop {
        tokio::select! {
            // The first tick comes at once.
            _ = renewal.tick() => {
                if let Err(error) = mixer.send(&levels::REQUEST).await {
                    return format!("asking {endpoint} for its levels: {}", words(&error));
                }
            }
            received = mixer.receive(&mut packet) => match received {
                Err(error) => return format!("reading from {endpoint}: {}", words(&error)),
                Ok(size) => {
                    if let Some(levels) = Levels::read(&packet[..size]) {
                        until = Instant::now() + SILENCE;
                        deliver(levels);
                    }
                }
            },
            () = sleep_until(until) => {
                return format!("{endpoint} sent no levels for {SILENCE:?}");
            }
        }
    }
}

/// The levels of every input of one mixer.
pub struct MeterFeed {
    pub address: String,
    shared: Arc<Mutex<(Loudness, Time)>>,
    _task: Task,
}

impl MeterFeed {
    #[must_use]
    pub fn start(dial: Dial, address: String, clock: Clock, tell: Tell) -> Self {
        let shared = Arc::new(Mutex::new((Loudness::default(), Time::NEVER)));
        let hears = shared.clone();
        let task = follow(dial, address.clone(), move |levels| {
            // Without news, the levels get old by themselves.
            let Ok(Levels(levels)) = levels else { return };
            {
                let (held, heard_at) = &mut *lock(&hears);
                held.add(&Loudness::measured(&levels, &[]));
                *heard_at = clock.now();
            }
            tell();
        });
        Self {
            address,
            shared,
            _task: Task(tokio::spawn(task)),
        }
    }

    /// Returns what arrived since the last call, and when the last levels came. [`place`]
    /// finds the peak of a signal.
    #[must_use]
    pub fn take(&self) -> (Loudness, Time) {
        let (held, heard_at) = &mut *lock(&self.shared);
        (std::mem::take(held), *heard_at)
    }
}

#[cfg(test)]
mod tests;
