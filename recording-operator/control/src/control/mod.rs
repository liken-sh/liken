//! The loop of `control`, the part of a Recorder's screen that reads the keyboard and the
//! cluster. It runs in the container `control` of the screen's pod and serves what the other
//! container draws.
//!
//! Only the loop changes what it knows. Everything that waits, such as a request or a
//! connection, runs beside it and wakes it.

mod clock;
mod facts;
mod layers;
mod live;
mod mixers;
mod overview;
mod parts;
mod served;
mod session;
mod show;
mod splitter;
mod tuner;
mod turn;

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicI64, Ordering};
use std::time::Duration;

use futures::future::BoxFuture;
use tokio::sync::{Notify, mpsc};
use tokio::task::yield_now;
use tokio::time::{Instant, MissedTickBehavior, interval_at, sleep_until, timeout};

use crate::cluster::{Cluster, Watch};
use crate::feeds::http::{Client, Task};
use crate::feeds::{Log, Tell, meters};
use crate::keyboard::{KeyQueue, Keyboard, Node};
use crate::now::Clock;
use crate::pages::Pages;
use crate::requests::Underway;
use crate::room::press::Answer;
use crate::room::song_room::SongRoom;

pub use served::Served;

/// The screen shows Unknown when it got no line for 5 seconds, so a line goes out this often,
/// also when nothing changes. The loop also has to look at the time and at the watches then,
/// because a watch that waits for an answer of the API server tells nobody.
const HEARTBEAT: Duration = Duration::from_secs(1);

/// How long the requests that are under way at the end can take, such as the end of a session.
/// The pod has 5 seconds to end (`screenGrace` in `screenpod.go`).
const LAST_REQUESTS: Duration = Duration::from_secs(4);

/// Opens each input node that has a space bar.
pub type OpenKeyboard = Arc<dyn Fn() -> BoxFuture<'static, Vec<Box<dyn Node>>> + Send + Sync>;

/// The connections of `control`.
pub struct Connections {
    pub cluster: Cluster,
    /// The programs in the pods of the studio.
    pub programs: Client,
    pub mixers: meters::Dial,
    pub keyboard: OpenKeyboard,
    pub clock: Clock,
    pub log: Log,
}

/// What wakes the loop. Several calls before it looks count as one.
#[derive(Default)]
struct Wakes {
    /// Something in the cluster changed, or a keyboard came.
    cluster: Notify,
    /// A program or a mixer said something.
    programs: Notify,
    /// The listener of the Sequencers said something.
    sequencers: Notify,
}

/// What became of a request of the loop.
enum Outcome {
    Press(Answer),
    /// It's missing when the request failed.
    Parts(Option<parts::Choice>),
    Spec(clock::Written),
}

#[derive(Default)]
struct KeyboardSeen {
    is_lost: AtomicBool,
    /// Counts the times that one was found.
    found: AtomicI64,
}

struct Control {
    namespace: String,
    name: String,
    cluster: Cluster,
    programs: Client,
    dial: meters::Dial,
    now: Clock,
    log: Log,
    wakes: Arc<Wakes>,
    underway: Arc<Underway>,
    outcomes: mpsc::UnboundedSender<Outcome>,
    served: Arc<Served>,

    keys: Arc<KeyQueue>,
    keyboard: Arc<KeyboardSeen>,
    pages: Pages,

    session: session::Session,
    /// Starts and ends the Recordings of songs.
    room: SongRoom,
    live: live::LiveSide,
    tuner: tuner::TunerSide,
    mixers: mixers::Rack,
    splitter: splitter::SplitterSide,
    parts: parts::PartKeys,
    layers: layers::LayerSide,
    clock: clock::ClockSide,
    shown: show::Shown,
    /// Wakes the loop while a song or the clock goes.
    next_turn: Option<Instant>,
}

/// Follows the cluster and the keyboard of one Recorder and tells the screen, until `end`.
pub async fn run(
    with: Connections,
    (namespace, name): (&str, &str),
    served: Arc<Served>,
    end: impl Future,
) {
    let wakes = Arc::new(Wakes::default());
    let keyboard = Arc::new(KeyboardSeen::default());
    let keys = Arc::new(KeyQueue::new(with.clock.clone(), &Pages::default().id()));
    let (outcomes, mut came) = mpsc::unbounded_channel();
    let session = session::Session::start(
        &with.cluster,
        (namespace, name),
        &wakes.tell_cluster(),
        &with.log,
    );
    let underway = Arc::<Underway>::default();
    let mut control = Control {
        room: SongRoom::new(
            session.presser().clone(),
            with.clock.clone(),
            Arc::clone(&underway),
            wakes.tell_cluster(),
        ),
        session,
        namespace: namespace.to_owned(),
        name: name.to_owned(),
        cluster: with.cluster,
        programs: with.programs,
        dial: with.mixers,
        now: with.clock,
        log: with.log.clone(),
        wakes: Arc::clone(&wakes),
        underway,
        outcomes,
        served,
        keys: Arc::clone(&keys),
        keyboard: Arc::clone(&keyboard),
        pages: Pages::default(),
        live: live::LiveSide::default(),
        tuner: tuner::TunerSide::default(),
        mixers: mixers::Rack::default(),
        splitter: splitter::SplitterSide::default(),
        parts: parts::PartKeys::default(),
        layers: layers::LayerSide::default(),
        clock: clock::ClockSide::default(),
        shown: show::Shown::default(),
        next_turn: None,
    };
    let reader = Keyboard {
        open: move || (with.keyboard)(),
        keys: Arc::clone(&keys),
        found: {
            let wakes = Arc::clone(&wakes);
            move |is_found: bool| {
                if is_found {
                    keyboard.found.fetch_add(1, Ordering::Relaxed);
                }
                if keyboard.is_lost.swap(!is_found, Ordering::Relaxed) == is_found || is_found {
                    wakes.cluster.notify_one();
                }
            }
        },
        log: with.log,
    };
    let _reader = Task(tokio::spawn(reader.run()));

    let mut beat = interval_at(Instant::now() + HEARTBEAT, HEARTBEAT);
    beat.set_missed_tick_behavior(MissedTickBehavior::Skip);
    let mut end = std::pin::pin!(end);
    loop {
        let (mut is_beat, mut key) = (false, None);
        tokio::select! {
            _ = &mut end => break,
            () = wakes.cluster.notified() => control.look(),
            () = wakes.programs.notified() => control.hear(),
            () = wakes.sequencers.notified() => if control.waits_for_line() {
                continue;
            },
            _ = beat.tick() => {
                control.look();
                is_beat = true;
            }
            () = reached(control.shown.dark_at) => {}
            () = reached(control.shown.line_at) => {}
            () = reached(control.next_turn) => {}
            () = keys.ready() => key = keys.next(),
            Some(outcome) = came.recv() => control.receive(outcome),
        }
        control.turn_pages(key.as_ref());
        control.show(is_beat);
    }
    control.underway.close();
    // The key can have come with the signal, and then the reader hasn't seen it yet.
    yield_now().await;
    control.press_last();
    // It fails when something is still under way then.
    let _ = timeout(LAST_REQUESTS, control.underway.end()).await;
}

async fn reached(at: Option<Instant>) {
    match at {
        Some(at) => sleep_until(at).await,
        None => std::future::pending().await,
    }
}

impl Wakes {
    fn tell_cluster(self: &Arc<Self>) -> Tell {
        let wakes = Arc::clone(self);
        Arc::new(move || wakes.cluster.notify_one())
    }

    fn tell_programs(self: &Arc<Self>) -> Tell {
        let wakes = Arc::clone(self);
        Arc::new(move || wakes.programs.notify_one())
    }

    fn tell_sequencers(self: &Arc<Self>) -> Tell {
        let wakes = Arc::clone(self);
        Arc::new(move || wakes.sequencers.notify_one())
    }
}

impl Control {
    /// Reads the watches, and starts and ends what depends on them.
    fn look(&mut self) {
        self.look_at_session();
        self.settle_press();
        self.follow_recorder();
        self.look_live();
        self.look_tuner();
        self.look_chords();
        self.look_mixers();
        self.look_splitter();
        self.look_layers();
        self.look_clock();
    }

    /// Takes what the programs and the mixers said.
    fn hear(&mut self) {
        self.hear_recorder();
        self.live.hear();
        self.hear_splitter();
    }

    fn receive(&mut self, outcome: Outcome) {
        match outcome {
            Outcome::Press(answer) => self.receive_press(answer),
            Outcome::Parts(choice) => self.receive_parts(choice),
            Outcome::Spec(written) => self.receive_spec(written),
        }
    }

    /// Runs a request beside the loop, which gets its outcome. The end of `control` ends it.
    fn request(&self, request: impl Future<Output = Outcome> + Send + 'static) {
        let (underway, outcomes) = (Arc::clone(&self.underway), self.outcomes.clone());
        self.underway.spawn(async move {
            tokio::select! {
                biased;
                () = underway.ended() => {}
                outcome = request => {
                    // Without a loop, nobody needs it.
                    let _ = outcomes.send(outcome);
                }
            }
        });
    }
}

/// The objects of a watch, as values for the rules. They are copied only when the watch has
/// others.
struct Copies<T> {
    of: Vec<Arc<T>>,
    list: Vec<T>,
}

impl<T> Default for Copies<T> {
    fn default() -> Self {
        Self {
            of: Vec::new(),
            list: Vec::new(),
        }
    }
}

impl<T: Clone + recording::Object> Copies<T> {
    fn look(&mut self, watch: &Watch<T>) {
        let now = watch.objects();
        if !is_same(&self.of, &now) {
            self.list = now.iter().map(|each| T::clone(each)).collect();
            self.of = now;
        }
    }
}

/// Whether two lists have the same versions of the same objects.
fn is_same<T>(one: &[Arc<T>], other: &[Arc<T>]) -> bool {
    one.len() == other.len()
        && one
            .iter()
            .zip(other)
            .all(|(one, other)| Arc::ptr_eq(one, other))
}
