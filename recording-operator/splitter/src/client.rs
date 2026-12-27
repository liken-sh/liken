//! The PipeWire client: a stream that captures the Source, a stream that
//! plays on the Sink, and a node that a recorder can capture.
//!
//! This module moves audio between PipeWire and the [`ring`](crate::ring)s,
//! and reports what is missing. It decides nothing about the song, so the
//! other modules' tests need no PipeWire.
//!
//! Everything here runs on one thread, except the `process` callbacks, which
//! PipeWire calls on its realtime data thread. The graph waits for them, so
//! they must not allocate, lock, log, or make a system call that can block.

use std::cell::{Cell, RefCell};
use std::ptr;
use std::rc::Rc;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicPtr, AtomicU32, Ordering};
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

use crate::align::Played;
use crate::feed::{CUSHION, Trouble};
use crate::graph::{self, Direction, Graph};
use crate::links::Watch;
use crate::ring::{InletWriter, OutletReader, Reading};

/// The node that has the whole song and every part.
pub const NODE: &str = "liken.play-along";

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

/// How far ahead of the clock a frame of the node can be, in seconds.
const FARTHEST: u64 = 2;

/// Where the song comes from and goes to. The channels count from 0.
#[derive(Clone, Debug)]
pub struct Target {
    pub source: String,
    /// One or two channels.
    pub inputs: Vec<u32>,
    pub sink: String,
    /// One or two channels.
    pub returns: Vec<u32>,
}

/// The realtime ends of the rings.
pub struct Ends {
    pub phone: InletWriter,
    pub sink: OutletReader,
    pub node: OutletReader,
    pub played: rtrb::Producer<Played>,
}

struct Stop;

/// The running client.
pub struct Client {
    stop: pw::channel::Sender<Stop>,
    thread: JoinHandle<()>,
}

impl Client {
    /// Starts the client on a thread of its own.
    pub fn start(target: Target, ends: Ends, trouble: Trouble) -> std::io::Result<Self> {
        let (stop, stopped) = pw::channel::channel();
        let thread = thread::Builder::new()
            .name("pipewire".into())
            .spawn(move || run(&target, ends, &trouble, stopped))?;
        Ok(Self { stop, thread })
    }

    /// Ends the streams.
    pub fn stop(self) {
        // The send fails when the thread has already ended.
        let _ = self.stop.send(Stop);
        let _ = self.thread.join();
    }
}

/// Something that one stream after another uses on the data thread. It goes
/// back to its owner when the stream's listener is dropped.
type Owner<T> = Rc<RefCell<Option<T>>>;

struct Loan<T> {
    item: Option<T>,
    owner: Owner<T>,
}

impl<T> Loan<T> {
    fn new(owner: &Owner<T>) -> Self {
        Self {
            item: owner.borrow_mut().take(),
            owner: Rc::clone(owner),
        }
    }
}

impl<T> Drop for Loan<T> {
    fn drop(&mut self) {
        *self.owner.borrow_mut() = self.item.take();
    }
}

type Speaker = (OutletReader, rtrb::Producer<Played>);

/// What the streams of every connection use.
struct Owners {
    phone: Owner<InletWriter>,
    sink: Owner<Speaker>,
    node: Owner<OutletReader>,
}

/// Why a connection ended.
enum End {
    Stopped,
    Disconnected(String),
}

fn run(target: &Target, ends: Ends, trouble: &Trouble, stop: pw::channel::Receiver<Stop>) {
    pw::init();
    let client = MainLoopRc::new(None)
        .and_then(|main_loop| Ok((ContextRc::new(&main_loop, None)?, main_loop)));
    let (context, main_loop) = match client {
        Ok(client) => client,
        Err(error) => {
            // The image lacks a file, so no retry can help.
            trouble.set(Some(format!("The PipeWire client can't start: {error}")));
            return;
        }
    };
    let stopped = Rc::new(Cell::new(false));
    let _stop = stop.attach(main_loop.loop_(), {
        let stopped = Rc::clone(&stopped);
        move |Stop| stopped.set(true)
    });

    let owner = |item| Rc::new(RefCell::new(Some(item)));
    let owners = Owners {
        phone: owner(ends.phone),
        sink: Rc::new(RefCell::new(Some((ends.sink, ends.played)))),
        node: Rc::new(RefCell::new(Some(ends.node))),
    };
    loop {
        let lost = match context.connect_rc(None) {
            Ok(core) => match Connection::new(&core, &owners, trouble) {
                Ok(connection) => match connection.run(&main_loop, target, &stopped) {
                    End::Stopped => return,
                    End::Disconnected(message) => message,
                },
                Err(error) => error.to_string(),
            },
            Err(error) => error.to_string(),
        };
        trouble.set(Some(format!("PipeWire isn't available: {lost}")));
        let retry_at = Instant::now() + RETRY;
        while !stopped.get() && Instant::now() < retry_at {
            main_loop.loop_().iterate(until(Some(retry_at)));
        }
        if stopped.get() {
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
    synced: i32,
    disconnected: Option<String>,
}

/// One connection to PipeWire.
struct Connection<'a> {
    core: CoreRc,
    news: Rc<RefCell<News>>,
    owners: &'a Owners,
    trouble: &'a Trouble,
    // The listeners must go before the objects that they listen to.
    _registry_listener: pw::registry::Listener,
    _core_listener: pw::core::Listener,
    _registry: pw::registry::RegistryRc,
}

impl<'a> Connection<'a> {
    fn new(core: &CoreRc, owners: &'a Owners, trouble: &'a Trouble) -> Result<Self, pw::Error> {
        let news = Rc::new(RefCell::new(News::default()));
        let core_listener = core
            .add_listener_local()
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
                move |id, _, result, message| {
                    if id == pw::core::PW_ID_CORE && result == -EPIPE {
                        news.borrow_mut().disconnected = Some(message.to_owned());
                    } else {
                        eprintln!("splitter: PipeWire reports an error on object {id}: {message}");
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
                    if let Some(object) = describe(global) {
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
            owners,
            trouble,
            _registry_listener: registry_listener,
            _core_listener: core_listener,
            _registry: registry,
        })
    }

    fn run(self, main_loop: &MainLoopRc, target: &Target, stopped: &Cell<bool>) -> End {
        let mut source = Side::new(&target.source, Direction::Output, &target.inputs);
        let mut sink = Side::new(&target.sink, Direction::Input, &target.returns);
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

            if let Some(reason) = node.as_ref().and_then(Open::ended) {
                eprintln!("splitter: the node {NODE} ended: {reason}");
                node = None;
                node_retry_at = Some(now + RETRY);
            }
            if node.is_none() && node_retry_at.is_none() {
                match self.offer() {
                    Ok(open) => node = Some(open),
                    Err(error) => {
                        eprintln!("splitter: making the node {NODE}: {error}");
                        node_retry_at = Some(now + RETRY);
                    }
                }
            }

            let changed = {
                let graph = &self.news.borrow().graph;
                source.look(graph) | sink.look(graph)
            };
            if changed {
                settled = match self.core.sync(0) {
                    Ok(sequence) => sequence.seq(),
                    Err(error) => return End::Disconnected(error.to_string()),
                };
            }
            if self.news.borrow().synced == settled {
                let trouble = source
                    .turn(&self, now, |side, channels| self.capture(side, channels))
                    .or(sink.turn(&self, now, |side, channels| self.play(side, channels)));
                match trouble {
                    None => {
                        missing = None;
                        self.trouble.set(None);
                    }
                    Some(message) => {
                        let since = *missing.get_or_insert(now);
                        if now.duration_since(since) >= PATIENCE || self.trouble.get().is_some() {
                            self.trouble.set(Some(message));
                        }
                    }
                }
            }

            let patience = missing.map(|since| since + PATIENCE).filter(|at| *at > now);
            let next = [node_retry_at, patience, source.deadline(), sink.deadline()]
                .into_iter()
                .flatten()
                .min();
            main_loop.loop_().iterate(until(next));
            if stopped.get() {
                return End::Stopped;
            }
        }
    }

    /// Opens the stream that captures the Source.
    fn capture(&self, side: &Side, channels: u32) -> Result<Open, pw::Error> {
        let mut properties = stream_properties("Capture", "splitter", side.name);
        // The Source then drives this stream and the node, whether a
        // recorder is there or not. The stream to the Sink must not be in
        // the group: PipeWire would give the Source and the Sink one driver,
        // and a recording of the Source would get a gap when that changes.
        properties.insert("node.group", NODE);
        let tap = CaptureTap {
            phone: Loan::new(&self.owners.phone),
            left: side.first(),
            right: side.last(),
            shared: Arc::default(),
        };
        let shared = Arc::clone(&tap.shared);
        self.open(
            (properties, StreamDirection::Input, StreamFlags::AUTOCONNECT),
            &format(channels, false),
            shared,
            tap,
            |stream, tap| tap.process(stream),
        )
    }

    /// Opens the stream that plays on the Sink.
    fn play(&self, side: &Side, channels: u32) -> Result<Open, pw::Error> {
        let properties = stream_properties("Playback", "splitter-return", side.name);
        let mut speaker = Loan::new(&self.owners.sink);
        // What an earlier stream didn't play is old by now.
        if let Some((ring, _)) = &mut speaker.item {
            ring.clear();
        }
        let tap = ReturnTap {
            speaker,
            left: side.first(),
            right: side.last(),
            shared: Arc::default(),
        };
        let shared = Arc::clone(&tap.shared);
        self.open(
            (
                properties,
                StreamDirection::Output,
                StreamFlags::AUTOCONNECT,
            ),
            &format(channels, false),
            shared,
            tap,
            |stream, tap| tap.process(stream),
        )
    }

    /// Opens the node for a recorder.
    fn offer(&self) -> Result<Open, pw::Error> {
        let properties = properties! {
            *pw::keys::MEDIA_CLASS => "Audio/Source",
            *pw::keys::NODE_NAME => NODE,
            *pw::keys::NODE_DESCRIPTION => "The song and its parts",
            "node.virtual" => "true",
            "node.group" => NODE,
            // WirePlumber makes the Source with the highest priority the
            // default one. A sound card's has 0 or more.
            "priority.session" => "-1",
            "state.restore-props" => "false",
        };
        let tap = NodeTap {
            node: Loan::new(&self.owners.node),
            shared: Arc::default(),
        };
        let channels = tap.node.item.as_ref().map_or(0, OutletReader::channels);
        let shared = Arc::clone(&tap.shared);
        self.open(
            (properties, StreamDirection::Output, StreamFlags::empty()),
            &format(channels as u32, true),
            shared,
            tap,
            |stream, tap| tap.process(stream),
        )
    }

    fn open<T: 'static>(
        &self,
        (properties, direction, flags): (PropertiesBox, StreamDirection, StreamFlags),
        format: &[u8],
        shared: Arc<Shared>,
        tap: T,
        process: impl Fn(&Stream, &mut T) + 'static,
    ) -> Result<Open, pw::Error> {
        let name = properties.get("node.name").unwrap_or_default().to_owned();
        let stream = StreamRc::new(self.core.clone(), &name, properties)?;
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
            .add_local_listener_with_user_data(tap)
            .process(process)
            .register()?;
        let format = Pod::from_bytes(format).ok_or(pw::Error::CreationFailed)?;
        stream.connect(
            direction,
            None,
            flags | StreamFlags::MAP_BUFFERS | StreamFlags::RT_PROCESS,
            &mut [format],
        )?;
        Ok(Open {
            _audio: Box::new(audio),
            _events: events,
            stream,
            shared,
            ended,
        })
    }
}

/// The properties of the two streams that WirePlumber links.
fn stream_properties(category: &str, name: &str, target: &str) -> PropertiesBox {
    properties! {
        *pw::keys::MEDIA_TYPE => "Audio",
        *pw::keys::MEDIA_CATEGORY => category,
        *pw::keys::MEDIA_ROLE => "Production",
        *pw::keys::NODE_NAME => name,
        *pw::keys::NODE_DESCRIPTION => "recording-operator's splitter",
        "target.object" => target,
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
    }
}

/// The Source or the Sink, and the stream that is linked to it.
struct Side<'a> {
    name: &'a str,
    /// The direction of the device's ports.
    direction: Direction,
    /// The channels that the splitter uses, from 0.
    used: &'a [u32],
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
    fn new(name: &'a str, direction: Direction, used: &'a [u32]) -> Self {
        Self {
            name,
            direction,
            used,
            device: None,
            channels: 0,
            linked: None,
            retry_at: None,
        }
    }

    /// The channel of the left side. One channel is both sides.
    fn first(&self) -> usize {
        self.used.first().copied().unwrap_or_default() as usize
    }

    fn last(&self) -> usize {
        self.used.last().copied().unwrap_or_default() as usize
    }

    /// Finds the device again, and returns whether it changed.
    fn look(&mut self, graph: &Graph) -> bool {
        let device = graph.node(self.name);
        let channels = device.map_or(0, |id| graph.channels(id, self.direction));
        let changed = (device, channels) != (self.device, self.channels);
        (self.device, self.channels) = (device, channels);
        changed
    }

    fn deadline(&self) -> Option<Instant> {
        let links = self.linked.as_ref().and_then(|l| l.links.deadline());
        [self.retry_at, links].into_iter().flatten().min()
    }

    /// Keeps a stream linked to the device, and returns what is missing.
    fn turn(
        &mut self,
        connection: &Connection,
        now: Instant,
        open: impl FnOnce(&Self, u32) -> Result<Open, pw::Error>,
    ) -> Option<String> {
        let name = self.name;
        // Every wait is for an event, so a deadline that has passed must not
        // end the next wait at once.
        self.retry_at = self.retry_at.filter(|at| *at > now);
        if let Some(linked) = &mut self.linked {
            let ended = linked.open.ended();
            if let Some(reason) = &ended {
                eprintln!("splitter: the stream to {name} ended: {reason}");
                self.retry_at = Some(now + RETRY);
            }
            let same = Some(linked.device) == self.device && linked.channels == self.channels;
            if ended.is_some() || !same {
                self.linked = None;
            }
        }
        if let Some(linked) = &mut self.linked {
            let stream = linked.open.stream.node_id();
            let (from, to) = match self.direction {
                Direction::Output => (linked.device, stream),
                Direction::Input => (stream, linked.device),
            };
            let has_links = connection.news.borrow().graph.is_linked(from, to, stream);
            let has_format = linked.open.shared.rate.load(Ordering::Acquire) != 0;
            // The data thread moves no audio until this is true.
            linked
                .open
                .shared
                .linked
                .store(has_links, Ordering::Release);
            let replace = linked.links.observe(has_links, has_format, now);
            if !replace {
                return (!has_links || !has_format)
                    .then(|| format!("PipeWire hasn't linked {name} to the splitter"));
            }
            eprintln!(
                "splitter: a link to {name} is missing, and the splitter opens another stream"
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
        if let Some(highest) = self.used.iter().max().filter(|c| **c >= self.channels) {
            return Some(format!(
                "{name} has {} channels, and the splitter uses channel {}",
                self.channels,
                highest + 1
            ));
        }
        if self.retry_at.is_none() {
            match open(self, self.channels) {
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
        Some(format!("PipeWire hasn't linked {name} to the splitter"))
    }
}

/// Reads the properties that the splitter needs from an object that the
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
/// channel, which is the graph's own format, at the graph's rate. So nothing
/// converts the samples.
fn format(channels: u32, is_unpositioned: bool) -> Vec<u8> {
    let mut info = AudioInfoRaw::new();
    info.set_format(AudioFormat::F32P);
    info.set_channels(channels);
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
    // data is a tap, whose loan goes back then.
    _audio: Box<dyn Listener>,
    _events: StreamListener<()>,
    stream: StreamRc,
    shared: Arc<Shared>,
    /// Why PipeWire ended the stream.
    ended: Rc<RefCell<Option<String>>>,
}

/// A listener with any data. It's only kept.
trait Listener {}

impl<T> Listener for StreamListener<T> {}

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
                })
        };
        self.reading.store(false, Ordering::SeqCst);
        reading.filter(|reading| reading.rate != 0)
    }
}

/// Takes the song from the Source, on the data thread.
struct CaptureTap {
    phone: Loan<InletWriter>,
    left: usize,
    right: usize,
    shared: Arc<Shared>,
}

impl CaptureTap {
    fn process(&mut self, stream: &Stream) {
        // The clock comes first, because the driver doesn't wait for a late
        // client and may start the next cycle at any moment.
        let reading = self.shared.read_clock();
        let Some(mut buffer) = stream.dequeue_buffer() else {
            return;
        };
        while let Some(newer) = stream.dequeue_buffer() {
            buffer = newer;
        }
        let (Some(phone), Some(reading)) = (&mut self.phone.item, reading) else {
            return;
        };
        // Without the links, the ports deliver silence. The song has to go
        // on in time, so the silence counts.
        let datas = &*buffer.datas_mut();
        let channel = |index: usize| datas.get(index).map_or(&[][..], samples);
        let (left, right) = (channel(self.left), channel(self.right));
        if !left.is_empty() && left.len() == right.len() {
            phone.push(reading, left, right);
        }
    }
}

/// The samples of one channel.
fn samples(data: &pw::spa::buffer::Data) -> &[f32] {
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
fn fill(stream: &Stream, fill: impl FnOnce(usize, &mut [&mut [f32]])) {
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

/// Plays what a player hears on the Sink, on the data thread.
struct ReturnTap {
    speaker: Loan<Speaker>,
    left: usize,
    right: usize,
    shared: Arc<Shared>,
}

impl ReturnTap {
    fn process(&mut self, stream: &Stream) {
        let reading = self.shared.read_clock();
        let is_linked = self.shared.linked.load(Ordering::Acquire);
        let (left, right) = (self.left, self.right);
        let speaker = self.speaker.item.as_mut();
        fill(stream, |frames, channels| {
            let (Some((ring, played)), Some(reading)) = (speaker, reading) else {
                return;
            };
            if !is_linked || left.max(right) >= channels.len() {
                return;
            }
            let cushion = (CUSHION.as_secs_f32() * reading.rate as f32) as usize;
            // The ring must not be empty before the feeder's next block.
            let first = ring.pull_next(frames, cushion.max(3 * frames), |done, part| {
                for (index, frame) in part.as_chunks::<2>().0.iter().enumerate() {
                    if left == right {
                        channels[left][done + index] = (frame[0] + frame[1]) * 0.5;
                    } else {
                        channels[left][done + index] = frame[0];
                        channels[right][done + index] = frame[1];
                    }
                }
            });
            if let Some(frame) = first {
                // Without space, the feeder is stuck, and this one is old by
                // the time that it reads it.
                let _ = played.push(Played {
                    frame,
                    nanoseconds: reading.nanoseconds,
                });
            }
        });
    }
}

/// Gives a recorder the song and its parts, on the data thread.
struct NodeTap {
    node: Loan<OutletReader>,
    shared: Arc<Shared>,
}

impl NodeTap {
    fn process(&mut self, stream: &Stream) {
        let reading = self.shared.read_clock();
        let node = self.node.item.as_mut();
        fill(stream, |frames, channels| {
            let (Some(node), Some(reading)) = (node, reading) else {
                return;
            };
            let farthest = FARTHEST * u64::from(reading.rate);
            let count = node.channels();
            node.pull_at(reading.position, frames, farthest, |done, part| {
                for (index, frame) in part.chunks_exact(count).enumerate() {
                    for (channel, sample) in channels.iter_mut().zip(frame) {
                        channel[done + index] = *sample;
                    }
                }
            });
        });
    }
}
