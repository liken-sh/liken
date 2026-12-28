//! The PipeWire client: streams that stay linked to the channels of a mixer.
//!
//! This module opens the streams of a [`Program`], checks their links, and
//! opens them again when something is gone. What a stream plays or hears is
//! up to its [`Tap`].
//!
//! Everything here runs on one thread, except [`Tap::process`], which PipeWire
//! calls on its realtime data thread. The graph waits for it, so it must not
//! allocate, lock, log, or make a system call that can block.

use std::cell::{Cell, RefCell};
use std::ptr;
use std::rc::Rc;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicPtr, AtomicU32, Ordering};
use std::sync::{Mutex, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use pipewire as pw;
use pw::context::ContextRc;
use pw::core::CoreRc;
use pw::loop_::Timeout;
use pw::main_loop::MainLoopRc;
use pw::properties::{PropertiesBox, properties};
use pw::registry::GlobalObject;
use pw::spa::param::ParamType;
use pw::spa::param::audio::{AudioFormat, AudioInfoRaw, AudioInfoRawFlags};
use pw::spa::pod::serialize::PodSerializer;
use pw::spa::pod::{Object, Pod, Value};
use pw::spa::sys as spa_sys;
use pw::spa::utils::dict::DictRef;
use pw::spa::utils::{Direction as StreamDirection, SpaTypes};
use pw::stream::{Stream, StreamFlags, StreamListener, StreamRc, StreamState};
use pw::types::ObjectType;

use crate::graph::{self, Direction, Graph};
use crate::links::Watch;
use crate::profiler::{self, Clocks, Profiler};

/// How long to wait before connecting to PipeWire again, or making another
/// stream after one failed. PipeWire's socket sends no event when a daemon
/// starts to listen on it.
const RETRY: Duration = Duration::from_secs(1);

/// How long something can be missing before the state says so. The nodes and
/// the links appear one after another when PipeWire or the splitter starts.
const PATIENCE: Duration = Duration::from_secs(5);

/// The errno that PipeWire reports on the core object when the daemon has
/// closed the connection.
const EPIPE: i32 = 32;

/// PipeWire's clock at the start of a cycle.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Reading {
    pub clock_id: u32,
    /// The frames since the clock started.
    pub position: u64,
    pub rate: u32,
    /// `CLOCK_MONOTONIC` at that position.
    pub nanoseconds: u64,
    /// The length of the cycle, in frames.
    pub duration: u64,
    /// The frames that are in the buffers of the device at that moment: on
    /// their way out, or captured and not read yet. 0 for a device that
    /// doesn't say it.
    pub delay: i64,
}

/// What PipeWire says about one cycle of a stream.
#[derive(Clone, Copy, Debug)]
pub struct Cycle {
    /// Absent while the stream has no driver.
    pub reading: Option<Reading>,
    /// Without its links, a stream delivers silence and nobody hears it.
    pub is_linked: bool,
}

/// What a program does with the audio of one stream. One stream after another
/// uses the same tap.
pub trait Tap: Send + 'static {
    /// Another stream begins. This runs on the PipeWire thread, before the
    /// first cycle.
    fn begin(&mut self) {}

    /// One cycle, on the data thread.
    fn process(&mut self, stream: &Stream, cycle: Cycle);
}

/// A stream that is linked to every channel of a device.
pub struct Line {
    /// The name of the device's node.
    pub device: String,
    /// The direction of the device's ports: `Output` for a Source, `Input` for
    /// a Sink.
    pub direction: Direction,
    /// The channels that the tap uses, from 0. The device must have them.
    pub used: Vec<u32>,
    /// The name of the stream's node.
    pub stream: &'static str,
    /// The `node.group`. One driver runs everything in a group.
    pub group: Option<&'static str>,
    pub tap: Box<dyn Tap>,
}

/// A node that other programs can capture.
pub struct Offer {
    pub node: &'static str,
    pub description: &'static str,
    pub channels: u32,
    pub tap: Box<dyn Tap>,
}

/// What a client keeps open.
pub struct Program {
    /// The name in the log, in the messages, and in the descriptions of the
    /// nodes.
    pub name: &'static str,
    pub lines: Vec<Line>,
    pub offer: Option<Offer>,
    /// Who hears the clock of another device.
    pub clocks: Option<Clocks>,
    pub trouble: Trouble,
}

/// What is wrong with the connection to PipeWire, if anything is.
#[derive(Clone)]
pub struct Trouble {
    program: &'static str,
    /// What the log says when nothing is wrong anymore.
    fine: &'static str,
    current: Arc<Mutex<Option<String>>>,
}

impl Trouble {
    pub fn new(program: &'static str, fine: &'static str) -> Self {
        Self {
            program,
            fine,
            current: Arc::default(),
        }
    }

    pub fn get(&self) -> Option<String> {
        self.current
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }

    pub fn set(&self, trouble: Option<String>) {
        let mut current = self.current.lock().unwrap_or_else(PoisonError::into_inner);
        if *current != trouble {
            let message = trouble.as_deref();
            eprintln!("{}: {}", self.program, message.unwrap_or(self.fine));
            *current = trouble;
        }
    }
}

/// What the owner of a client asks for.
enum Order {
    Stop,
    /// Opens the streams of the lines, at this rate or at the graph's.
    Open(Option<u32>),
    Close,
}

/// What the lines should be: closed, or open at a rate.
type Wanted = Option<Option<u32>>;

/// The running client.
pub struct Client {
    orders: pw::channel::Sender<Order>,
    thread: JoinHandle<()>,
}

impl Client {
    /// Starts the client on a thread of its own. The lines are closed until
    /// [`open`](Self::open).
    pub fn start(program: Program) -> std::io::Result<Self> {
        let (orders, received) = pw::channel::channel();
        let thread = thread::Builder::new()
            .name("pipewire".into())
            .spawn(move || run(program, received))?;
        Ok(Self { orders, thread })
    }

    /// Keeps the lines open. PipeWire converts when `rate` isn't the one of
    /// its graph. Without a rate, the lines have the graph's.
    pub fn open(&self, rate: Option<u32>) {
        // A send fails when the thread has already ended.
        let _ = self.orders.send(Order::Open(rate));
    }

    pub fn close(&self) {
        let _ = self.orders.send(Order::Close);
    }

    /// Ends the streams.
    pub fn stop(self) {
        let _ = self.orders.send(Order::Stop);
        let _ = self.thread.join();
    }
}

/// A tap that one stream after another uses on the data thread. It goes back
/// to its owner when the stream's listener is dropped.
type Owner = Rc<RefCell<Option<Box<dyn Tap>>>>;

struct Loan {
    tap: Option<Box<dyn Tap>>,
    owner: Owner,
}

impl Loan {
    fn new(owner: &Owner) -> Self {
        let mut tap = owner.borrow_mut().take();
        if let Some(tap) = &mut tap {
            tap.begin();
        }
        Self {
            tap,
            owner: Rc::clone(owner),
        }
    }
}

impl Drop for Loan {
    fn drop(&mut self) {
        *self.owner.borrow_mut() = self.tap.take();
    }
}

/// A line whose tap is lent out.
struct Port {
    device: String,
    direction: Direction,
    used: Vec<u32>,
    stream: &'static str,
    group: Option<&'static str>,
    owner: Owner,
}

/// What the streams of every connection use.
struct Kept {
    name: &'static str,
    ports: Vec<Port>,
    offer: Option<(Offer, Owner)>,
    clocks: Option<Clocks>,
    trouble: Trouble,
    wanted: Cell<Wanted>,
    stopped: Cell<bool>,
}

struct Nothing;

impl Tap for Nothing {
    fn process(&mut self, _: &Stream, _: Cycle) {}
}

impl Kept {
    fn new(program: Program) -> Self {
        let owner = |tap| Rc::new(RefCell::new(Some(tap)));
        let ports = program.lines.into_iter().map(|line| Port {
            device: line.device,
            direction: line.direction,
            used: line.used,
            stream: line.stream,
            group: line.group,
            owner: owner(line.tap),
        });
        Self {
            name: program.name,
            ports: ports.collect(),
            offer: program.offer.map(|mut offer| {
                let tap = std::mem::replace(&mut offer.tap, Box::new(Nothing));
                (offer, owner(tap))
            }),
            clocks: program.clocks,
            trouble: program.trouble,
            wanted: Cell::new(None),
            stopped: Cell::new(false),
        }
    }
}

/// Why a connection ended.
enum End {
    Stopped,
    Disconnected(String),
}

fn run(program: Program, orders: pw::channel::Receiver<Order>) {
    pw::init();
    let kept = Rc::new(Kept::new(program));
    let client = MainLoopRc::new(None)
        .and_then(|main_loop| Ok((ContextRc::new(&main_loop, None)?, main_loop)));
    let (context, main_loop) = match client {
        Ok(client) => client,
        Err(error) => {
            // The image lacks a file, so no retry can help.
            kept.trouble
                .set(Some(format!("The PipeWire client can't start: {error}")));
            return;
        }
    };
    if kept.clocks.is_some() && !profiler::load(&context) {
        eprintln!(
            "{}: PipeWire's profiler can't be loaded, so nothing hears the Source's clock",
            kept.name
        );
    }
    let _orders = orders.attach(main_loop.loop_(), {
        let kept = Rc::clone(&kept);
        move |order| match order {
            Order::Stop => kept.stopped.set(true),
            Order::Open(rate) => kept.wanted.set(Some(rate)),
            Order::Close => kept.wanted.set(None),
        }
    });

    loop {
        let lost = match context.connect_rc(None) {
            Ok(core) => match Connection::new(&core, &kept) {
                Ok(connection) => match connection.run(&main_loop) {
                    End::Stopped => return,
                    End::Disconnected(message) => message,
                },
                Err(error) => error.to_string(),
            },
            Err(error) => error.to_string(),
        };
        kept.trouble
            .set(Some(format!("PipeWire isn't available: {lost}")));
        let retry_at = Instant::now() + RETRY;
        while !kept.stopped.get() && Instant::now() < retry_at {
            main_loop.loop_().iterate(until(Some(retry_at)));
        }
        if kept.stopped.get() {
            return;
        }
    }
}

fn until(deadline: Option<Instant>) -> Timeout {
    match deadline {
        // PipeWire counts in whole milliseconds, so a shorter wait would
        // become none.
        Some(deadline) => Timeout::Finite(
            deadline.saturating_duration_since(Instant::now()) + Duration::from_millis(1),
        ),
        None => Timeout::Infinite,
    }
}

/// What PipeWire has told the client on one connection.
#[derive(Default)]
struct News {
    graph: Graph,
    /// The object that knows the clocks of all devices.
    profiler: Option<u32>,
    synced: i32,
    /// The number that the daemon chose when it started.
    cookie: u32,
    disconnected: Option<String>,
}

/// One connection to PipeWire.
struct Connection<'a> {
    core: CoreRc,
    news: Rc<RefCell<News>>,
    kept: &'a Kept,
    // The listeners must go before the objects that they listen to.
    _registry_listener: pw::registry::Listener,
    _core_listener: pw::core::Listener,
    registry: pw::registry::RegistryRc,
    /// The log says that there is no profiler.
    is_deaf: Cell<bool>,
}

impl<'a> Connection<'a> {
    fn new(core: &CoreRc, kept: &'a Kept) -> Result<Self, pw::Error> {
        let news = Rc::new(RefCell::new(News::default()));
        let core_listener = core
            .add_listener_local()
            .info({
                let news = Rc::clone(&news);
                move |info| news.borrow_mut().cookie = info.cookie()
            })
            .done({
                let news = Rc::clone(&news);
                move |id, sequence| {
                    if id == pw::core::PW_ID_CORE {
                        news.borrow_mut().synced = sequence.seq();
                    }
                }
            })
            .error({
                let news = Rc::clone(&news);
                let name = kept.name;
                move |id, _, result, message| {
                    if id == pw::core::PW_ID_CORE && result == -EPIPE {
                        news.borrow_mut().disconnected = Some(message.to_owned());
                    } else {
                        eprintln!("{name}: PipeWire reports an error on object {id}: {message}");
                    }
                }
            })
            .register();
        let registry = core.get_registry_rc()?;
        let registry_listener = registry
            .add_listener_local()
            .global({
                let news = Rc::clone(&news);
                move |global| {
                    if global.type_ == ObjectType::Profiler {
                        news.borrow_mut().profiler = Some(global.id);
                    } else if let Some(object) = describe(global) {
                        news.borrow_mut().graph.add(global.id, object);
                    }
                }
            })
            .global_remove({
                let news = Rc::clone(&news);
                move |id| news.borrow_mut().graph.remove(id)
            })
            .register();
        Ok(Self {
            core: core.clone(),
            news,
            kept,
            _registry_listener: registry_listener,
            _core_listener: core_listener,
            registry,
            is_deaf: Cell::new(false),
        })
    }

    fn run(self, main_loop: &MainLoopRc) -> End {
        let kept = self.kept;
        let mut sides: Vec<Side> = kept.ports.iter().map(Side::new).collect();
        let mut wanted = None;
        let mut profiler: Option<Profiler> = None;
        let mut node: Option<Open> = None;
        let mut node_retry_at: Option<Instant> = None;
        // What is missing, and since when.
        let mut missing: Option<Instant> = None;
        // The sync after which no more ports of what is there are on the way.
        let mut settled = match self.core.sync(0) {
            Ok(sequence) => sequence.seq(),
            Err(error) => return End::Disconnected(error.to_string()),
        };
        loop {
            let news = self.news.borrow_mut().disconnected.take();
            if let Some(message) = news {
                return End::Disconnected(message);
            }
            let now = Instant::now();
            node_retry_at = node_retry_at.filter(|at| *at > now);

            if let Some(offer) = &kept.offer {
                let name = offer.0.node;
                if let Some(reason) = node.as_ref().and_then(Open::ended) {
                    eprintln!("{}: the node {name} ended: {reason}", kept.name);
                    node = None;
                    node_retry_at = Some(now + RETRY);
                }
                if node.is_none() && node_retry_at.is_none() {
                    match self.offer(offer) {
                        Ok(open) => node = Some(open),
                        Err(error) => {
                            eprintln!("{}: making the node {name}: {error}", kept.name);
                            node_retry_at = Some(now + RETRY);
                        }
                    }
                }
            }

            // A line at another rate is another stream.
            if wanted != kept.wanted.get() {
                wanted = kept.wanted.get();
                sides.iter_mut().for_each(Side::close);
                missing = None;
            }
            let looks = {
                let graph = &self.news.borrow().graph;
                sides.iter_mut().map(|side| side.look(graph)).collect()
            };
            let looks: Vec<bool> = looks;
            if looks.contains(&true) {
                settled = match self.core.sync(0) {
                    Ok(sequence) => sequence.seq(),
                    Err(error) => return End::Disconnected(error.to_string()),
                };
            }
            if self.news.borrow().synced == settled {
                let trouble = match wanted {
                    Some(rate) => sides.iter_mut().fold(None, |trouble, side| {
                        let found = side.turn(&self, now, rate);
                        trouble.or(found)
                    }),
                    None => None,
                };
                match trouble {
                    None => {
                        missing = None;
                        kept.trouble.set(None);
                    }
                    Some(message) => {
                        let since = *missing.get_or_insert(now);
                        if now.duration_since(since) >= PATIENCE || kept.trouble.get().is_some() {
                            kept.trouble.set(Some(message));
                        }
                    }
                }
                self.follow_clocks(&mut profiler, wanted.is_some());
            }

            let patience = missing.map(|since| since + PATIENCE).filter(|at| *at > now);
            let next = sides
                .iter()
                .map(Side::deadline)
                .chain([node_retry_at, patience])
                .flatten()
                .min();
            main_loop.loop_().iterate(until(next));
            if kept.stopped.get() {
                return End::Stopped;
            }
        }
    }

    /// Listens to the clocks for as long as the lines are open. The daemon
    /// makes no record of its cycles while nobody listens.
    fn follow_clocks(&self, profiler: &mut Option<Profiler>, is_wanted: bool) {
        let Some(clocks) = self.kept.clocks.as_ref().filter(|_| is_wanted) else {
            *profiler = None;
            return;
        };
        let news = self.news.borrow();
        clocks.look(news.graph.node(&clocks.device), news.cookie);
        if profiler.is_some() {
            return;
        }
        *profiler = news
            .profiler
            .and_then(|id| Profiler::bind(&self.registry, id, clocks.clone()));
        if profiler.is_none() && !self.is_deaf.replace(true) {
            eprintln!(
                "{}: this PipeWire has no profiler, so the clock of {} is unknown. A take gets its place from the time of day only, and can land late. Load libpipewire-module-profiler in PipeWire",
                self.kept.name, clocks.device
            );
        }
    }

    /// Opens the stream of a line.
    fn connect(&self, port: &Port, channels: u32, rate: Option<u32>) -> Result<Open, pw::Error> {
        let (category, direction) = match port.direction {
            Direction::Output => ("Capture", StreamDirection::Input),
            Direction::Input => ("Playback", StreamDirection::Output),
        };
        let mut properties = properties! {
            *pw::keys::MEDIA_TYPE => "Audio",
            *pw::keys::MEDIA_CATEGORY => category,
            *pw::keys::MEDIA_ROLE => "Production",
            *pw::keys::NODE_NAME => port.stream,
            *pw::keys::NODE_DESCRIPTION => format!("recording-operator's {}", self.kept.name),
            "target.object" => port.device.as_str(),
            // By default, WirePlumber moves a stream whose target is gone to
            // another device, and starts one whose target doesn't exist on the
            // default device.
            "node.dont-reconnect" => "true",
            "node.dont-fallback" => "true",
            // Each port keeps its own channel, whatever positions the device
            // gives its channels.
            "stream.dont-remix" => "true",
            // WirePlumber would restore the volume that an earlier stream with
            // this name had.
            "state.restore-props" => "false",
            "state.restore-target" => "false",
        };
        // Without a group, the stream has the driver of its device. A stream
        // to the Sink must never be in the group of the Source: PipeWire
        // would give both one driver, and a recording of the Source would get
        // a gap when that changes.
        if let Some(group) = port.group {
            properties.insert("node.group", group);
        }
        self.open(
            (properties, direction, StreamFlags::AUTOCONNECT),
            &format(channels, rate, false),
            Loan::new(&port.owner),
        )
    }

    /// Opens the node for other programs.
    fn offer(&self, (offer, owner): &(Offer, Owner)) -> Result<Open, pw::Error> {
        let properties = properties! {
            *pw::keys::MEDIA_CLASS => "Audio/Source",
            *pw::keys::NODE_NAME => offer.node,
            *pw::keys::NODE_DESCRIPTION => offer.description,
            "node.virtual" => "true",
            "node.group" => offer.node,
            // WirePlumber makes the Source with the highest priority the
            // default one. A sound card's has 0 or more.
            "priority.session" => "-1",
            "state.restore-props" => "false",
        };
        self.open(
            (properties, StreamDirection::Output, StreamFlags::empty()),
            &format(offer.channels, None, true),
            Loan::new(owner),
        )
    }

    fn open(
        &self,
        (properties, direction, flags): (PropertiesBox, StreamDirection, StreamFlags),
        format: &[u8],
        loan: Loan,
    ) -> Result<Open, pw::Error> {
        let name = properties.get("node.name").unwrap_or_default().to_owned();
        let stream = StreamRc::new(self.core.clone(), &name, properties)?;
        let shared = Arc::<Shared>::default();
        let ended = Rc::new(RefCell::new(None));
        let events = stream
            .add_local_listener_with_user_data(())
            .state_changed({
                let ended = Rc::clone(&ended);
                move |_, (), old, new| match new {
                    StreamState::Error(message) => *ended.borrow_mut() = Some(message),
                    StreamState::Unconnected if old != StreamState::Unconnected => {
                        *ended.borrow_mut() = Some("PipeWire removed it".into());
                    }
                    _ => {}
                }
            })
            .param_changed({
                let shared = Arc::clone(&shared);
                move |_, (), id, param| {
                    if id == ParamType::Format.as_raw() {
                        shared.rate.store(negotiated_rate(param), Ordering::Release);
                    }
                }
            })
            .io_changed({
                let shared = Arc::clone(&shared);
                move |_, (), id, area, size| {
                    if id == spa_sys::SPA_IO_Position {
                        shared.set_position(area.cast(), size);
                    }
                }
            })
            .register()?;
        // The stream calls only the first listener that has a `process`
        // callback, and calls it on the data thread. This listener has no
        // other callback, so its data is never used on two threads at once.
        let audio = stream
            .add_local_listener_with_user_data((loan, Arc::clone(&shared)))
            .process(|stream, (loan, shared)| {
                // The clock comes first, because the driver doesn't wait for
                // a late client and may start the next cycle at any moment.
                let cycle = Cycle {
                    reading: shared.read_clock(),
                    is_linked: shared.linked.load(Ordering::Acquire),
                };
                if let Some(tap) = &mut loan.tap {
                    tap.process(stream, cycle);
                }
            })
            .register()?;
        let format = Pod::from_bytes(format).ok_or(pw::Error::CreationFailed)?;
        stream.connect(
            direction,
            None,
            flags | StreamFlags::MAP_BUFFERS | StreamFlags::RT_PROCESS,
            &mut [format],
        )?;
        Ok(Open {
            _audio: audio,
            _events: events,
            stream,
            shared,
            ended,
        })
    }
}

/// A device, and the stream that is linked to it.
struct Side<'a> {
    port: &'a Port,
    /// The device's node and how many channels it has, at the last look.
    device: Option<u32>,
    channels: u32,
    linked: Option<Linked>,
    retry_at: Option<Instant>,
}

struct Linked {
    open: Open,
    device: u32,
    channels: u32,
    links: Watch,
}

impl<'a> Side<'a> {
    fn new(port: &'a Port) -> Self {
        Self {
            port,
            device: None,
            channels: 0,
            linked: None,
            retry_at: None,
        }
    }

    fn close(&mut self) {
        (self.linked, self.retry_at) = (None, None);
    }

    /// Finds the device again, and returns whether it changed.
    fn look(&mut self, graph: &Graph) -> bool {
        let device = graph.node(&self.port.device);
        let channels = device.map_or(0, |id| graph.channels(id, self.port.direction));
        let changed = (device, channels) != (self.device, self.channels);
        (self.device, self.channels) = (device, channels);
        changed
    }

    fn deadline(&self) -> Option<Instant> {
        let links = self.linked.as_ref().and_then(|l| l.links.deadline());
        [self.retry_at, links].into_iter().flatten().min()
    }

    /// Keeps a stream linked to the device, and returns what is missing.
    fn turn(&mut self, connection: &Connection, now: Instant, rate: Option<u32>) -> Option<String> {
        let name = &self.port.device;
        let program = connection.kept.name;
        // Every wait is for an event, so a deadline that has passed must not
        // end the next wait at once.
        self.retry_at = self.retry_at.filter(|at| *at > now);
        if let Some(linked) = &mut self.linked {
            let ended = linked.open.ended();
            if let Some(reason) = &ended {
                eprintln!("{program}: the stream to {name} ended: {reason}");
                self.retry_at = Some(now + RETRY);
            }
            let same = Some(linked.device) == self.device && linked.channels == self.channels;
            if ended.is_some() || !same {
                self.linked = None;
            }
        }
        if let Some(linked) = &mut self.linked {
            let stream = linked.open.stream.node_id();
            let (from, to) = match self.port.direction {
                Direction::Output => (linked.device, stream),
                Direction::Input => (stream, linked.device),
            };
            let has_links = connection.news.borrow().graph.is_linked(from, to, stream);
            let has_format = linked.open.shared.rate.load(Ordering::Acquire) != 0;
            // The data thread hears about it with each cycle.
            linked
                .open
                .shared
                .linked
                .store(has_links, Ordering::Release);
            let replace = linked.links.observe(has_links, has_format, now);
            if !replace {
                return (!has_links || !has_format)
                    .then(|| format!("PipeWire hasn't linked {name} to the {program}"));
            }
            eprintln!(
                "{program}: a link to {name} is missing, and the {program} opens another stream"
            );
            self.linked = None;
        }

        let Some(device) = self.device else {
            return Some(format!("PipeWire has no node named {name}"));
        };
        if self.channels == 0 {
            return Some(format!("{name} has no channels"));
        }
        // The flags count from 1.
        let used = self.port.used.iter().max();
        if let Some(highest) = used.filter(|c| **c >= self.channels) {
            return Some(format!(
                "{name} has {} channels, and the {program} uses channel {}",
                self.channels,
                highest + 1
            ));
        }
        if self.retry_at.is_none() {
            match connection.connect(self.port, self.channels, rate) {
                Ok(open) => {
                    self.linked = Some(Linked {
                        open,
                        device,
                        channels: self.channels,
                        links: Watch::new(now),
                    });
                }
                Err(error) => {
                    self.retry_at = Some(now + RETRY);
                    return Some(format!("opening a stream to {name}: {error}"));
                }
            }
        }
        Some(format!("PipeWire hasn't linked {name} to the {program}"))
    }
}

/// Reads the properties that the graph needs from an object that the
/// registry announces.
fn describe(global: &GlobalObject<&DictRef>) -> Option<graph::Object> {
    let props = global.props?;
    let number = |key| props.get(key)?.parse().ok();
    match global.type_ {
        ObjectType::Node => Some(graph::Object::Node {
            name: props.get("node.name")?.to_owned(),
        }),
        ObjectType::Port => Some(graph::Object::Port {
            node: number("node.id")?,
            direction: match props.get("port.direction")? {
                "in" => Direction::Input,
                _ => Direction::Output,
            },
            number: number("port.id")?,
            monitor: props.get("port.monitor") == Some("true"),
        }),
        ObjectType::Link => Some(graph::Object::Link {
            output: number("link.output.port")?,
            input: number("link.input.port")?,
        }),
        _ => None,
    }
}

/// The format that a stream offers: 32-bit floats with a buffer for each
/// channel, which is the graph's own format. Without a rate, it has the
/// graph's, and nothing converts the samples.
fn format(channels: u32, rate: Option<u32>, is_unpositioned: bool) -> Vec<u8> {
    let mut info = AudioInfoRaw::new();
    info.set_format(AudioFormat::F32P);
    info.set_channels(channels);
    info.set_rate(rate.unwrap_or(0));
    if is_unpositioned {
        info.set_flags(AudioInfoRawFlags::UNPOSITIONED);
    } else {
        // An auxiliary position has no place in a room, so nothing mixes the
        // channels.
        let mut position = [0; spa_sys::SPA_AUDIO_MAX_CHANNELS as usize];
        for (position, channel) in position.iter_mut().zip(0..channels) {
            *position = spa_sys::SPA_AUDIO_CHANNEL_AUX0 + channel;
        }
        info.set_position(position);
    }
    let object = Value::Object(Object {
        type_: SpaTypes::ObjectParamFormat.as_raw(),
        id: ParamType::EnumFormat.as_raw(),
        properties: info.into(),
    });
    match PodSerializer::serialize(std::io::Cursor::new(Vec::new()), &object) {
        Ok((bytes, _)) => bytes.into_inner(),
        Err(_) => Vec::new(),
    }
}

/// The sample rate that PipeWire chose, or 0 when the stream has no format.
fn negotiated_rate(param: Option<&Pod>) -> u32 {
    let mut info = AudioInfoRaw::new();
    match param.map(|param| info.parse(param)) {
        Some(Ok(_)) if info.format() == AudioFormat::F32P => info.rate(),
        _ => 0,
    }
}

/// An open stream.
struct Open {
    // The listeners are dropped before the stream. Dropping the one with
    // the `process` callback waits until the data thread isn't in it. Its
    // data has the tap, whose loan goes back then.
    _audio: StreamListener<(Loan, Arc<Shared>)>,
    _events: StreamListener<()>,
    stream: StreamRc,
    shared: Arc<Shared>,
    /// Why PipeWire ended the stream.
    ended: Rc<RefCell<Option<String>>>,
}

impl Open {
    fn ended(&self) -> Option<String> {
        self.ended.borrow_mut().take()
    }
}

/// What the PipeWire thread tells the data thread about a stream.
#[derive(Default)]
struct Shared {
    linked: AtomicBool,
    /// 0 until the stream has a format.
    rate: AtomicU32,
    /// The clock of the graph's driver, in memory that the daemon and every
    /// client share. Null when the stream has no driver.
    position: AtomicPtr<spa_sys::spa_io_position>,
    /// The data thread is reading through `position`.
    reading: AtomicBool,
}

impl Shared {
    /// Changes the clock. PipeWire can unmap the memory of the old one after
    /// this returns, so this waits until the data thread isn't reading it.
    /// That read is a few loads long.
    fn set_position(&self, position: *mut spa_sys::spa_io_position, size: u32) {
        let whole = size as usize >= size_of::<spa_sys::spa_io_position>();
        let position = if whole { position } else { ptr::null_mut() };
        self.position.store(position, Ordering::SeqCst);
        while self.reading.load(Ordering::SeqCst) {
            std::hint::spin_loop();
        }
    }

    /// Reads the clock of the current cycle, on the data thread.
    fn read_clock(&self) -> Option<Reading> {
        // Both threads use a sequentially consistent order. So either this
        // load sees the new pointer, or set_position sees that a read is in
        // progress and waits.
        self.reading.store(true, Ordering::SeqCst);
        let position = self.position.load(Ordering::SeqCst);
        let reading = if position.is_null() {
            None
        } else {
            // SAFETY: PipeWire passed this pointer with the size of a whole
            // spa_io_position, and its memory stays mapped until
            // set_position returns.
            let read = || unsafe { ptr::read_volatile(&raw const (*position).clock) };
            // The driver writes the clock before it starts a cycle. When
            // this thread is late, that can be in the middle of this read,
            // so a reading counts when a second one agrees with it. The
            // driver writes once in a cycle, so the loop is short.
            let mut clock = read();
            for _ in 0..4 {
                let again = read();
                let agrees = (again.position, again.nsec) == (clock.position, clock.nsec);
                clock = again;
                if agrees {
                    break;
                }
            }
            // The rate is a fraction of a second for each sample.
            clock
                .rate
                .denom
                .checked_div(clock.rate.num)
                .map(|rate| Reading {
                    clock_id: clock.id,
                    position: clock.position,
                    rate,
                    nanoseconds: clock.nsec,
                    duration: clock.duration,
                    delay: clock.delay,
                })
        };
        self.reading.store(false, Ordering::SeqCst);
        reading.filter(|reading| reading.rate != 0)
    }
}

/// The samples of one channel.
pub fn samples(data: &pw::spa::buffer::Data) -> &[f32] {
    let raw = data.as_raw();
    if raw.data.is_null() || raw.chunk.is_null() {
        return &[];
    }
    // SAFETY: MAP_BUFFERS makes PipeWire map `maxsize` bytes at `data`, and
    // the chunk beside them. Both stay mapped while the buffer is dequeued,
    // which the borrow of `data` ensures. The bounds check covers a chunk
    // that claims more than that.
    let bytes = unsafe {
        let chunk = &*raw.chunk;
        let start = chunk.offset as usize;
        let end = start.saturating_add(chunk.size as usize);
        if end > raw.maxsize as usize {
            return &[];
        }
        std::slice::from_raw_parts(raw.data.cast::<u8>().add(start), end - start)
    };
    // SAFETY: every bit pattern is a valid f32.
    let (before, samples, _) = unsafe { bytes.align_to::<f32>() };
    if before.is_empty() { samples } else { &[] }
}

/// The most channels that a stream can have.
const MOST_CHANNELS: usize = spa_sys::SPA_AUDIO_MAX_CHANNELS as usize;

/// Fills the next buffer of a stream. `fill` gets the number of frames and a
/// slice of silence for each channel.
pub fn fill(stream: &Stream, fill: impl FnOnce(usize, &mut [&mut [f32]])) {
    // SAFETY: a dequeued buffer belongs to this function until it's queued
    // again. MAP_BUFFERS makes each data pointer valid for maxsize bytes, and
    // each channel has memory of its own. The crate's safe buffer doesn't
    // have `requested`.
    unsafe {
        let buffer = stream.dequeue_raw_buffer();
        if buffer.is_null() {
            return;
        }
        let spa = &*(*buffer).buffer;
        let count = (spa.n_datas as usize).min(MOST_CHANNELS);
        let datas = std::slice::from_raw_parts_mut(spa.datas, count);
        let room = datas.iter().map(|data| data.maxsize / 4).min();
        let frames = (*buffer).requested.min(u64::from(room.unwrap_or(0))) as usize;
        let mut channels: [&mut [f32]; MOST_CHANNELS] = std::array::from_fn(|_| &mut [][..]);
        for (channel, data) in channels.iter_mut().zip(datas) {
            if data.data.is_null() {
                stream.queue_raw_buffer(buffer);
                return;
            }
            *channel = std::slice::from_raw_parts_mut(data.data.cast::<f32>(), frames);
            channel.fill(0.0);
            let chunk = &mut *data.chunk;
            (chunk.offset, chunk.stride, chunk.size) = (0, 4, frames as u32 * 4);
        }
        fill(frames, &mut channels[..count]);
        stream.queue_raw_buffer(buffer);
    }
}
