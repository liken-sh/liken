//! The PipeWire client: one stream that captures the whole source.
//!
//! This module copies audio and clock readings into the
//! [`ring`](crate::ring), and reports whether the stream is linked. It
//! decides nothing about what is missing, so the other modules' tests need
//! no PipeWire.
//!
//! Everything here runs on one thread, except [`Tap::process`], which
//! PipeWire calls on its realtime data thread.
//!
//! WirePlumber links the stream to the source. The client checks each link
//! before it reports that it's capturing, because a port without a link
//! delivers silence, and a wrong link hears another instrument.

use std::cell::{Cell, RefCell};
use std::ptr;
use std::rc::Rc;
use std::sync::atomic::{AtomicBool, AtomicPtr, AtomicU32, Ordering};
use std::sync::{Arc, Mutex, PoisonError};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use pipewire as pw;
use pw::context::ContextRc;
use pw::core::CoreRc;
use pw::loop_::Timeout;
use pw::main_loop::MainLoopRc;
use pw::properties::properties;
use pw::registry::GlobalObject;
use pw::spa::buffer::Data;
use pw::spa::param::ParamType;
use pw::spa::param::audio::{AudioFormat, AudioInfoRaw};
use pw::spa::pod::serialize::PodSerializer;
use pw::spa::pod::{Object, Pod, Value};
use pw::spa::sys as spa_sys;
use pw::spa::utils::dict::DictRef;
use pw::spa::utils::{Direction as StreamDirection, SpaTypes};
use pw::stream::{Stream, StreamFlags, StreamListener, StreamRc, StreamState};
use pw::types::ObjectType;

use playback::client::fill;
use playback::graph::{self, Direction, Graph};
use playback::links::Watch;

use crate::clock::{Arrival, Cause, Reading};
use crate::ring::{Producer, Waker};

/// How long to wait before connecting to PipeWire again, or making
/// another stream after one failed. PipeWire's socket sends no event
/// when a daemon starts to listen on it.
const RETRY: Duration = Duration::from_secs(1);

/// How long to wait for the source's node on a new connection.
/// PipeWire accepts clients before WirePlumber has made the nodes of the
/// sound cards, and nothing says when it has made all of them.
const NODE_LIMIT: Duration = Duration::from_secs(30);

/// The errno that PipeWire reports on the core object when the daemon
/// has closed the connection.
const EPIPE: i32 = 32;

/// Who captures, for the log, the messages, and the graph.
#[derive(Clone, Copy, Debug)]
pub struct Program {
    /// Also the name of the stream's node.
    pub name: &'static str,
    pub description: &'static str,
    /// What a message says before the number of a channel that the source
    /// doesn't have, such as "the session records".
    pub takes: &'static str,
}

/// How PipeWire's driver schedules the stream.
///
/// A driver counts the synchronous nodes of its graph in each cycle, and the cycle ends
/// when all of them are done (`node_ready` in src/pipewire/impl-node.c). One whose process
/// is stopped or has no processor holds up the others, and the driver counts an overrun and
/// starts the next cycle without them. It doesn't count an asynchronous node, and no other
/// node waits for one (`PW_KEY_NODE_ASYNC`, and "Async scheduling" in
/// doc/dox/internals/scheduling.dox).
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Scheduling {
    /// The graph waits for the stream, so it gets each cycle.
    Synchronous,
    /// The graph never waits for the stream. A program that is late or stopped loses only
    /// its own sound. From a source that isn't the driver, the sound comes one cycle later.
    Asynchronous,
}

/// What to capture.
#[derive(Clone, Debug)]
pub struct Target {
    pub program: Program,
    pub scheduling: Scheduling,
    /// The name of the source's node.
    pub node: String,
    /// The channel of each track, from 0.
    pub channels: Vec<u32>,
    /// The sample rate that the stream must have, as the one of a session's
    /// files. Without one, the stream takes the rate of PipeWire's graph, and
    /// keeps it.
    pub sample_rate: Option<u32>,
    /// Whether the node can come and go, as one that a program makes. The
    /// client then waits for it without a limit.
    pub comes_and_goes: bool,
    /// What the stream does on the node.
    pub does: Does,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Does {
    /// It takes the audio of a Source.
    Capture,
    /// It plays silence on a Sink, for a program that needs only the clock
    /// of its node.
    KeepTime,
}

impl Target {
    fn channels_of(&self, graph: &Graph, node: u32) -> u32 {
        match self.does {
            Does::Capture => graph.channels(node, Direction::Output),
            Does::KeepTime => graph.channels(node, Direction::Input),
        }
    }

    fn is_linked(&self, graph: &Graph, node: u32, stream: u32) -> bool {
        match self.does {
            Does::Capture => graph.is_linked(node, stream, stream),
            Does::KeepTime => graph.plays_on(stream, node),
        }
    }
}

/// What the stream waits for.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Wait {
    /// PipeWire, the source at first, or the links.
    Connecting,
    /// A source that went away, and that can come back.
    SignalLost,
    /// The source has only these channels, and the program needs more.
    ChannelMissing { has: u32 },
}

/// Whether the stream delivers the source's audio.
#[derive(Clone, Debug, PartialEq)]
pub enum Link {
    /// Every channel of the source is linked to the same channel of the
    /// stream.
    Linked,
    /// It can still become linked.
    Waiting(Wait, String),
    /// PipeWire is there, and the source didn't appear for a while. Only a
    /// new container can get the name of another source.
    SourceMissing(String),
}

/// The link's state, shared with the reader's thread.
#[derive(Clone)]
pub struct Status {
    program: &'static str,
    link: Arc<Mutex<Link>>,
    waker: Waker,
}

impl Status {
    /// `program` is the name in the log.
    pub fn new(program: &'static str, waker: Waker) -> Self {
        let waiting = Link::Waiting(Wait::Connecting, format!("The {program} is starting"));
        Self {
            program,
            link: Arc::new(Mutex::new(waiting)),
            waker,
        }
    }

    pub fn get(&self) -> Link {
        self.link
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }

    pub fn set(&self, link: Link) {
        let mut current = self.link.lock().unwrap_or_else(PoisonError::into_inner);
        if *current == link {
            return;
        }
        // The state of the program has the same text, and the log keeps its
        // history.
        let program = self.program;
        match &link {
            Link::Linked => eprintln!("{program}: the source is linked"),
            Link::Waiting(_, message) | Link::SourceMissing(message) => {
                eprintln!("{program}: {message}");
            }
        }
        *current = link;
        self.waker.wake();
    }
}

struct Stop;

/// The running client.
pub struct Capture {
    stop: pw::channel::Sender<Stop>,
    thread: JoinHandle<()>,
}

impl Capture {
    /// Starts the client on a thread of its own.
    pub fn start(target: Target, producer: Producer, status: Status) -> std::io::Result<Self> {
        let (stop, stopped) = pw::channel::channel();
        let thread = thread::Builder::new()
            .name("pipewire".into())
            .spawn(move || run(target, producer, &status, stopped))?;
        Ok(Self { stop, thread })
    }

    /// Ends the stream. After this returns, nothing adds to the ring.
    pub fn stop(self) {
        // The send fails when the thread has already ended.
        let _ = self.stop.send(Stop);
        let _ = self.thread.join();
    }
}

/// Why a connection ended.
enum End {
    Stopped,
    Disconnected(String),
    SourceMissing(String),
}

fn run(mut target: Target, producer: Producer, status: &Status, stop: pw::channel::Receiver<Stop>) {
    pw::init();
    let client = MainLoopRc::new(None)
        .and_then(|main_loop| Ok((ContextRc::new(&main_loop, None)?, main_loop)));
    let (context, main_loop) = match client {
        Ok(client) => client,
        Err(error) => {
            // The image lacks a file, so no retry can help.
            status.set(Link::SourceMissing(format!(
                "The PipeWire client can't start: {error}"
            )));
            return;
        }
    };
    let stopped = Rc::new(Cell::new(false));
    let _stop = stop.attach(main_loop.loop_(), {
        let stopped = Rc::clone(&stopped);
        move |Stop| stopped.set(true)
    });

    let program = target.program.name;
    let producer = Rc::new(RefCell::new(Some(producer)));
    for number in 1.. {
        let lost = match context.connect_rc(None) {
            Ok(core) => {
                let connection = Connection::new(program, number, &core, &producer, status);
                match connection.map(|c| c.run(&main_loop, &mut target, &stopped)) {
                    Ok(End::Stopped) => return,
                    Ok(End::SourceMissing(message)) => {
                        status.set(Link::SourceMissing(message));
                        return;
                    }
                    Ok(End::Disconnected(message)) => message,
                    Err(error) => error.to_string(),
                }
            }
            Err(error) => error.to_string(),
        };
        status.set(Link::Waiting(
            Wait::Connecting,
            format!("PipeWire isn't available, and the {program} tries again every second: {lost}"),
        ));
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
    /// The number that the daemon chose when it started.
    cookie: u32,
    disconnected: Option<String>,
}

/// One connection to PipeWire.
struct Connection<'a> {
    program: &'static str,
    number: u32,
    core: CoreRc,
    news: Rc<RefCell<News>>,
    producer: &'a Rc<RefCell<Option<Producer>>>,
    status: &'a Status,
    streams: u32,
    /// Why the next stream replaces the last one.
    reopened: Cause,
    // The listeners must go before the objects that they listen to.
    _registry_listener: pw::registry::Listener,
    _core_listener: pw::core::Listener,
    _registry: pw::registry::RegistryRc,
}

impl<'a> Connection<'a> {
    fn new(
        program: &'static str,
        number: u32,
        core: &CoreRc,
        producer: &'a Rc<RefCell<Option<Producer>>>,
        status: &'a Status,
    ) -> Result<Self, pw::Error> {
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
                move |id, _, result, message| {
                    if id == pw::core::PW_ID_CORE && result == -EPIPE {
                        news.borrow_mut().disconnected = Some(message.to_owned());
                    } else {
                        eprintln!("{program}: PipeWire reports an error on object {id}: {message}");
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
            program,
            number,
            core: core.clone(),
            news,
            producer,
            status,
            streams: 0,
            reopened: Cause::SignalLost,
            _registry_listener: registry_listener,
            _core_listener: core_listener,
            _registry: registry,
        })
    }

    /// Asks for a `done` event, which arrives after every event that the
    /// daemon has already sent.
    fn sync(&self) -> Result<i32, pw::Error> {
        Ok(self.core.sync(0)?.seq())
    }

    fn run(mut self, main_loop: &MainLoopRc, target: &mut Target, stopped: &Cell<bool>) -> End {
        let mut stream: Option<Capturing> = None;
        let mut retry_at: Option<Instant> = None;
        // The number of channels that the source had at the last look,
        // and the sync that says that no more of its ports are on the
        // way.
        let mut channels = 0;
        let mut settled = match self.sync() {
            Ok(sequence) => sequence,
            Err(error) => return End::Disconnected(error.to_string()),
        };
        // Until when to wait for the source to appear for the first time.
        let mut node_limit = (!target.comes_and_goes).then(|| Instant::now() + NODE_LIMIT);
        loop {
            let link_limit = stream.as_ref().and_then(|s| s.links.borrow().deadline());
            let next = [retry_at, node_limit, link_limit]
                .into_iter()
                .flatten()
                .min();
            main_loop.loop_().iterate(until(next));
            if stopped.get() {
                return End::Stopped;
            }
            // Every wait below is for an event, so a deadline that has
            // passed must not end the next wait at once.
            retry_at = retry_at.filter(|at| *at > Instant::now());
            if let Some(message) = self.news.borrow_mut().disconnected.take() {
                return End::Disconnected(message);
            }

            let source = self.news.borrow().graph.node(&target.node);
            let found = source.map_or(0, |id| target.channels_of(&self.news.borrow().graph, id));
            if let Some(current) = &stream {
                let ended = current.ended.borrow_mut().take();
                if source != Some(current.source) || found != current.channels || ended.is_some() {
                    if let Some(reason) = ended {
                        eprintln!("{}: the capture stream ended: {reason}", self.program);
                        retry_at = Some(Instant::now() + RETRY);
                    }
                    self.reopened = Cause::SignalLost;
                    stream = None;
                } else if let Some(rate) = current.sample_rate()
                    && rate != *target.sample_rate.get_or_insert(rate)
                {
                    // The program can't change its rate, as a recorder can't
                    // change the one of its files, and the first stream
                    // follows the rate of the graph. The next one asks for
                    // the program's rate, and PipeWire converts.
                    eprintln!(
                        "{}: the graph changed its sample rate to {rate} Hz",
                        self.program
                    );
                    self.reopened = Cause::ClockChanged;
                    stream = None;
                } else {
                    if !self.check_links(current, target) {
                        continue;
                    }
                    eprintln!(
                        "{0}: a link is missing, and the {0} opens another stream",
                        self.program
                    );
                    self.reopened = Cause::SignalLost;
                    stream = None;
                    // When a source goes away, its links go first. After
                    // this sync, the graph says whether it's still there.
                    settled = match self.sync() {
                        Ok(sequence) => sequence,
                        Err(error) => return End::Disconnected(error.to_string()),
                    };
                }
            }

            if found != channels {
                channels = found;
                settled = match self.sync() {
                    Ok(sequence) => sequence,
                    Err(error) => return End::Disconnected(error.to_string()),
                };
            }
            if self.news.borrow().synced != settled {
                continue;
            }
            let Some(source) = source else {
                let message = format!("PipeWire has no node named {}", target.node);
                let reason = match node_limit {
                    Some(at) if Instant::now() >= at => return End::SourceMissing(message),
                    Some(_) => Wait::Connecting,
                    None => Wait::SignalLost,
                };
                self.status.set(Link::Waiting(reason, message));
                continue;
            };
            node_limit = None;
            if channels == 0 {
                self.status.set(Link::Waiting(
                    Wait::Connecting,
                    format!("Waiting for the ports of {}", target.node),
                ));
                continue;
            }
            // People count the channels from 1.
            if let Some(highest) = target.channels.iter().max().filter(|c| **c >= channels) {
                self.status.set(Link::Waiting(
                    Wait::ChannelMissing { has: channels },
                    format!(
                        "{} has {channels} channels, and {} channel {}",
                        target.node,
                        target.program.takes,
                        highest + 1
                    ),
                ));
                continue;
            }
            if retry_at.is_some() {
                continue;
            }
            self.streams += 1;
            match self.capture(source, channels, target) {
                Ok(new) => stream = Some(new),
                Err(error) => {
                    self.status.set(Link::Waiting(
                        Wait::Connecting,
                        format!("Opening a stream to {} failed: {error}", target.node),
                    ));
                    retry_at = Some(Instant::now() + RETRY);
                }
            }
        }
    }

    /// Reports whether the stream is linked, and returns whether to open
    /// another one.
    fn check_links(&self, stream: &Capturing, target: &Target) -> bool {
        // `run` replaces a stream whose rate isn't the target's.
        let has_format = stream.sample_rate().is_some();
        let has_links = target.is_linked(
            &self.news.borrow().graph,
            stream.source,
            stream.stream.node_id(),
        );
        let linked = has_links && has_format;
        // The realtime thread keeps no audio until this is true, because
        // a port without a link delivers silence.
        stream.shared.linked.store(linked, Ordering::Release);
        self.status.set(if linked {
            Link::Linked
        } else {
            Link::Waiting(
                Wait::Connecting,
                format!(
                    "Waiting for PipeWire to link {} to the {}",
                    target.node, self.program
                ),
            )
        });
        stream
            .links
            .borrow_mut()
            .observe(has_links, has_format, Instant::now())
    }

    /// Opens a stream with all of the source's channels.
    fn capture(&self, source: u32, channels: u32, target: &Target) -> Result<Capturing, pw::Error> {
        let (category, direction) = match target.does {
            Does::Capture => ("Capture", StreamDirection::Input),
            Does::KeepTime => ("Playback", StreamDirection::Output),
        };
        let is_async = target.scheduling == Scheduling::Asynchronous;
        let mut properties = properties! {
                *pw::keys::MEDIA_TYPE => "Audio",
                *pw::keys::MEDIA_CATEGORY => category,
                *pw::keys::MEDIA_ROLE => "Production",
                *pw::keys::NODE_NAME => target.program.name,
                *pw::keys::NODE_DESCRIPTION => target.program.description,
                "target.object" => target.node.as_str(),
                // By default, WirePlumber moves a stream whose target is
                // gone to another input, and starts one whose target
                // doesn't exist on the default input. Both would record
                // another room.
                "node.dont-reconnect" => "true",
                "node.dont-fallback" => "true",
                // Each port keeps its own channel, whatever positions the
                // source gives its channels.
                "stream.dont-remix" => "true",
                // WirePlumber would restore the volume that an earlier
                // stream with this name had.
                "state.restore-props" => "false",
                "state.restore-target" => "false",
        };
        if is_async {
            properties.insert("node.async", "true");
        }
        let stream = StreamRc::new(self.core.clone(), target.program.name, properties)?;
        let shared = Arc::new(Shared::default());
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
                        // The connection checks the new rate before the
                        // data thread may keep any audio at it.
                        shared.linked.store(false, Ordering::Release);
                        shared
                            .sample_rate
                            .store(negotiated_rate(param, channels), Ordering::Release);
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
        // other callback, so its data is never used on two threads at
        // once.
        let tap = Tap {
            producer: Loan {
                producer: self.producer.borrow_mut().take(),
                owner: Rc::clone(self.producer),
            },
            does: target.does,
            source,
            is_async,
            channels: target.channels.clone(),
            connection: self.number,
            stream: self.streams,
            cookie: self.news.borrow().cookie,
            reopened: self.reopened,
            shared: Arc::clone(&shared),
        };
        let audio = stream
            .add_local_listener_with_user_data(tap)
            .process(|stream, tap| tap.process(stream))
            .register()?;

        let format = capture_format(channels, target.sample_rate);
        let format = Pod::from_bytes(&format).ok_or(pw::Error::CreationFailed)?;
        stream.connect(
            direction,
            None,
            StreamFlags::AUTOCONNECT | StreamFlags::MAP_BUFFERS | StreamFlags::RT_PROCESS,
            &mut [format],
        )?;
        Ok(Capturing {
            _audio: audio,
            _events: events,
            stream,
            source,
            channels,
            shared,
            ended,
            links: RefCell::new(Watch::new(Instant::now())),
        })
    }
}

/// Reads the properties that the client needs from an object that the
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

/// The format that the stream offers: 32-bit floats with a buffer for
/// each channel, which is the graph's own format, so nothing converts
/// the samples. Every channel gets an auxiliary position, which has no
/// place in a room, so nothing mixes them.
fn capture_format(channels: u32, sample_rate: Option<u32>) -> Vec<u8> {
    let mut info = AudioInfoRaw::new();
    info.set_format(AudioFormat::F32P);
    info.set_channels(channels);
    let mut position = [0; spa_sys::SPA_AUDIO_MAX_CHANNELS as usize];
    for (position, channel) in position.iter_mut().zip(0..channels) {
        *position = spa_sys::SPA_AUDIO_CHANNEL_AUX0 + channel;
    }
    info.set_position(position);
    info.set_rate(sample_rate.unwrap_or(0));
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

/// The sample rate that PipeWire chose, or 0 when the stream has no
/// format or one with another number of channels.
fn negotiated_rate(param: Option<&Pod>, channels: u32) -> u32 {
    let mut info = AudioInfoRaw::new();
    match param.map(|param| info.parse(param)) {
        Some(Ok(_)) if info.channels() == channels && info.format() == AudioFormat::F32P => {
            info.rate()
        }
        _ => 0,
    }
}

/// An open stream.
struct Capturing {
    // The listeners are dropped before the stream. Dropping the one with
    // the `process` callback waits until the data thread isn't in it.
    _audio: StreamListener<Tap>,
    _events: StreamListener<()>,
    stream: StreamRc,
    /// The id of the source's node.
    source: u32,
    channels: u32,
    shared: Arc<Shared>,
    /// Why PipeWire ended the stream.
    ended: Rc<RefCell<Option<String>>>,
    links: RefCell<Watch>,
}

impl Capturing {
    fn sample_rate(&self) -> Option<u32> {
        Some(self.shared.sample_rate.load(Ordering::Acquire)).filter(|rate| *rate != 0)
    }
}

/// What the PipeWire thread tells the data thread about a stream.
#[derive(Default)]
struct Shared {
    linked: AtomicBool,
    /// 0 until the stream has a format.
    sample_rate: AtomicU32,
    /// The clock of the graph's driver, in memory that the daemon and
    /// every client share. Null when the stream has no driver.
    position: AtomicPtr<spa_sys::spa_io_position>,
    /// The data thread is reading through `position`.
    reading: AtomicBool,
}

impl Shared {
    /// Changes the clock. PipeWire can unmap the memory of the old one
    /// after this returns, so this waits until the data thread isn't
    /// reading it. That read is a few loads long.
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
        // Both threads use a sequentially consistent order. So either
        // this load sees the new pointer, or set_position sees that a
        // read is in progress and waits.
        self.reading.store(true, Ordering::SeqCst);
        let position = self.position.load(Ordering::SeqCst);
        let reading = if position.is_null() {
            None
        } else {
            // SAFETY: PipeWire passed this pointer with the size of a
            // whole spa_io_position, and its memory stays mapped until
            // set_position returns.
            let read = || unsafe { ptr::read_volatile(&raw const (*position).clock) };
            // The driver writes the clock before it starts a cycle. When
            // this thread is late, that can be in the middle of this read,
            // so a reading counts when a second one agrees with it. The
            // driver writes once in a cycle, so the loop is short.
            let mut clock = read();
            for _ in 0..4 {
                let again = read();
                let agrees = (again.position, again.nsec, again.xrun)
                    == (clock.position, clock.nsec, clock.xrun);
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
                    discontinuity: clock.flags & spa_sys::SPA_IO_CLOCK_FLAG_DISCONT != 0,
                    position: clock.position,
                    duration: clock.duration,
                    rate,
                    nanoseconds: clock.nsec,
                    overrun: clock.xrun,
                })
        };
        self.reading.store(false, Ordering::SeqCst);
        reading.filter(|reading| reading.rate != 0)
    }
}

/// The ring's producer, lent to one stream after another. It goes back
/// to its owner when the stream's listener is dropped.
struct Loan {
    producer: Option<Producer>,
    owner: Rc<RefCell<Option<Producer>>>,
}

impl Drop for Loan {
    fn drop(&mut self) {
        *self.owner.borrow_mut() = self.producer.take();
    }
}

/// The part of a stream that runs on PipeWire's data thread.
struct Tap {
    producer: Loan,
    does: Does,
    /// The id of the source's node, which is the clock's when the source drives the graph.
    source: u32,
    is_async: bool,
    channels: Vec<u32>,
    connection: u32,
    stream: u32,
    cookie: u32,
    reopened: Cause,
    shared: Arc<Shared>,
}

impl Tap {
    /// Copies the audio of one cycle into the ring.
    ///
    /// The graph waits for this function, so it must not allocate, lock,
    /// log, or make a system call that can block.
    fn process(&mut self, stream: &Stream) {
        let Some(producer) = &mut self.producer.producer else {
            return;
        };
        // The clock comes first, because the driver doesn't wait for a
        // late program and may start the next cycle at any moment. If it
        // already has, clock::Readings finds out.
        let reading = self.shared.read_clock().map(|reading| {
            let is_late = self.is_async && reading.clock_id != self.source;
            if is_late {
                reading.one_cycle_before()
            } else {
                reading
            }
        });
        if self.does == Does::KeepTime {
            fill(stream, |_, _| {});
            let sample_rate = self.shared.sample_rate.load(Ordering::Acquire);
            let is_linked = self.shared.linked.load(Ordering::Acquire);
            if let Some(reading) = reading.filter(|_| is_linked && sample_rate != 0) {
                // The files count at the stream's rate, and the clock can have
                // another one.
                let frames = reading.duration * u64::from(sample_rate) / u64::from(reading.rate);
                let arrival = Arrival {
                    connection: self.connection,
                    stream: self.stream,
                    cookie: self.cookie,
                    reopened: self.reopened,
                    reading,
                    frames: frames as u32,
                    dropped: 0,
                };
                producer.push(arrival, sample_rate, |_| &[]);
            }
            return;
        }
        // A stream without a buffer in this cycle shows as a jump of the
        // position in the next one.
        let Some(mut buffer) = stream.dequeue_buffer() else {
            return;
        };
        // PipeWire calls this once for each buffer, so there is one. If
        // an older one were here too, the clock would describe only the
        // newest, so the older one is a loss.
        while let Some(newer) = stream.dequeue_buffer() {
            producer.drop_frames(frames_in(buffer.datas_mut()) as u64);
            buffer = newer;
        }
        // After the loss of a link and before this changes, blocks of zeros can
        // get through. They aren't held back until it's known whether the
        // link is gone. That would drop audio of the other tracks, or real
        // silence, when only the format changes.
        if !self.shared.linked.load(Ordering::Acquire) {
            return;
        }
        let sample_rate = self.shared.sample_rate.load(Ordering::Acquire);
        let Some(reading) = reading.filter(|_| sample_rate != 0) else {
            return;
        };
        let datas = &*buffer.datas_mut();
        let frames = frames_in(datas);
        let track = |index: usize| {
            datas
                .get(self.channels[index] as usize)
                .map_or(&[][..], samples)
        };
        if frames == 0 {
            return;
        }
        if (0..self.channels.len()).any(|index| track(index).len() != frames) {
            producer.drop_frames(frames as u64);
            return;
        }
        let arrival = Arrival {
            connection: self.connection,
            stream: self.stream,
            cookie: self.cookie,
            reopened: self.reopened,
            reading,
            frames: frames as u32,
            dropped: 0,
        };
        producer.push(arrival, sample_rate, track);
    }
}

/// The number of frames in a buffer with one block of data for each
/// channel.
fn frames_in(datas: &[Data]) -> usize {
    datas.first().map_or(0, |data| samples(data).len())
}

/// The samples of one channel.
fn samples(data: &Data) -> &[f32] {
    let raw = data.as_raw();
    if raw.data.is_null() || raw.chunk.is_null() {
        return &[];
    }
    // SAFETY: MAP_BUFFERS makes PipeWire map `maxsize` bytes at `data`,
    // and the chunk beside them. Both stay mapped while the buffer is
    // dequeued, which the borrow of `data` ensures. The bounds check
    // covers a chunk that claims more than that.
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
