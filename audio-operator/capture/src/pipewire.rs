//! The client of PipeWire. It exists only while the server answers a request.
//!
//! Everything here runs in the thread that calls [`PipeWire::run`], also the callback with the
//! samples. PipeWire makes a stream like this one asynchronous, so nothing in the graph waits for
//! it.
//!
//! WirePlumber links the stream to the node. By its defaults, it gives a stream whose target
//! doesn't exist the default endpoint, and it moves one whose target goes away. Both would record
//! another room, so the stream forbids them, and no sample counts before its link is there.

use crate::graph::{Direction, Found, Graph, Link};
use crate::panics;
use crate::recorder::{Fault, Job, Recorder, Recording};
use pipewire as pw;
use pw::context::ContextRc;
use pw::core::{CoreRc, PW_ID_CORE};
use pw::loop_::Timeout;
use pw::main_loop::MainLoopRc;
use pw::metadata::{Metadata, MetadataListener};
use pw::node::{Node, NodeListener};
use pw::properties::{PropertiesBox, properties};
use pw::registry::{GlobalObject, RegistryRc};
use pw::spa::param::ParamType;
use pw::spa::param::audio::{AudioFormat, AudioInfoRaw, AudioInfoRawFlags};
use pw::spa::pod::deserialize::PodDeserializer;
use pw::spa::pod::serialize::PodSerializer;
use pw::spa::pod::{ChoiceValue, Object, Pod, Value};
use pw::spa::support::system::IoFlags;
use pw::spa::sys;
use pw::spa::utils::dict::DictRef;
use pw::spa::utils::{ChoiceEnum, Direction as StreamDirection, SpaTypes};
use pw::stream::{Stream, StreamFlags, StreamRc, StreamState};
use pw::types::ObjectType;
use std::cell::{Cell, RefCell};
use std::io;
use std::os::fd::AsFd;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::rc::Rc;
use std::time::{Duration, Instant};

/// How long PipeWire can take to describe its graph.
const ANSWERS_WITHIN: Duration = Duration::from_secs(10);

/// How long WirePlumber can take to link the stream.
const LINKS_WITHIN: Duration = Duration::from_secs(3);

/// The PipeWire of this node, at the socket that the environment names.
pub struct PipeWire;

impl Recorder for PipeWire {
    fn run(&self, job: Job) -> Result<(), Fault> {
        pw::init();
        let client = MainLoopRc::new(None)
            .and_then(|main_loop| Ok((ContextRc::new(&main_loop, None)?, main_loop)));
        let (context, main_loop) =
            client.map_err(|error| unread(format!("the client doesn't start: {error}")))?;
        let core = context.connect_rc(None).map_err(|_| {
            let error = io::Error::last_os_error().to_string();
            let words = error.split(" (os error").next().unwrap_or_default();
            unread(format!("can't connect: {words}"))
        })?;
        let connection = Connection::new(&main_loop, core, &job.node, job.direction)
            .map_err(|error| unread(error.to_string()))?;
        let found = connection.find(&job.node, job.direction)?;
        match (job.takes)(found) {
            Some(recording) => connection.record(&job.node, job.direction, &found, recording),
            None => Ok(()),
        }
    }
}

fn unread(why: String) -> Fault {
    Fault::Unavailable(format!("the PipeWire graph cannot be read: {why}"))
}

/// What PipeWire said on this connection.
#[derive(Default)]
struct News {
    graph: RefCell<Graph>,
    synced: Cell<i32>,
    /// Why there is no connection any more.
    closed: RefCell<Option<String>>,
    /// The objects that the client listens to, each behind its listener.
    nodes: RefCell<Vec<(NodeListener, Node)>>,
    settings: RefCell<Option<(MetadataListener, Metadata)>>,
}

/// Runs a callback of PipeWire. Its library is in C, and a panic that goes through C ends the
/// process. So a panic ends this connection in place of that.
fn guard(news: &News, callback: impl FnOnce()) {
    if catch_unwind(AssertUnwindSafe(callback)).is_err() {
        news.closed.replace(Some(panics::FAULT.to_string()));
    }
}

struct Connection<'a> {
    main_loop: &'a MainLoopRc,
    news: Rc<News>,
    // The listeners go before the objects that they listen to.
    _registry_listener: pw::registry::Listener,
    _core_listener: pw::core::Listener,
    _registry: RegistryRc,
    core: CoreRc,
}

impl<'a> Connection<'a> {
    fn new(
        main_loop: &'a MainLoopRc,
        core: CoreRc,
        name: &str,
        direction: Direction,
    ) -> Result<Self, pw::Error> {
        let news = Rc::new(News::default());
        let core_listener = core
            .add_listener_local()
            .done({
                let news = news.clone();
                move |id, sequence| {
                    if id == PW_ID_CORE {
                        news.synced.set(sequence.seq());
                    }
                }
            })
            .error({
                let news = news.clone();
                move |id, _, _, message| {
                    // An error on the core object is one of the connection. An error on another
                    // object needs no answer: a node that doesn't play has no format, and an error
                    // of the stream is in the stream's state.
                    if id == PW_ID_CORE {
                        news.closed.replace(Some(message.to_string()));
                    }
                }
            })
            .register();
        let registry = core.get_registry_rc()?;
        let registry_listener = registry
            .add_listener_local()
            .global({
                let (news, name, registry) =
                    (Rc::downgrade(&news), name.to_string(), registry.downgrade());
                move |global| {
                    if let (Some(news), Some(registry)) = (news.upgrade(), registry.upgrade()) {
                        guard(&news, || add(&news, &registry, global, &name, direction));
                    }
                }
            })
            .global_remove({
                let news = news.clone();
                move |id| guard(&news, || news.graph.borrow_mut().remove(id))
            })
            .register();
        Ok(Connection {
            main_loop,
            news,
            _registry_listener: registry_listener,
            _core_listener: core_listener,
            _registry: registry,
            core,
        })
    }

    /// Runs the loop until something happened, or until the deadline.
    fn turn(&self, deadline: Option<Instant>) -> Result<(), String> {
        let timeout = match deadline {
            // PipeWire counts in whole milliseconds, so a shorter wait would become none.
            Some(deadline) => Timeout::Finite(
                deadline.saturating_duration_since(Instant::now()) + Duration::from_millis(1),
            ),
            None => Timeout::Infinite,
        };
        self.main_loop.loop_().iterate(timeout);
        self.news.closed.borrow().clone().map_or(Ok(()), Err)
    }

    /// Reads the graph, and finds the node in it.
    fn find(&self, name: &str, direction: Direction) -> Result<Found, Fault> {
        let deadline = Instant::now() + ANSWERS_WITHIN;
        // PipeWire answers in order. Before the first answer it has named every object, and
        // before the second one it has described those that the client then asked about.
        for _ in 0..2 {
            let sequence = self
                .core
                .sync(0)
                .map_err(|error| unread(error.to_string()))?;
            while self.news.synced.get() != sequence.seq() {
                if Instant::now() >= deadline {
                    let seconds = ANSWERS_WITHIN.as_secs();
                    return Err(unread(format!("no answer within {seconds}s")));
                }
                self.turn(Some(deadline)).map_err(unread)?;
            }
        }
        let found = self.news.graph.borrow().find(name, direction);
        found.ok_or_else(|| {
            let direction = direction.name();
            Fault::NoSuchNode(format!("PipeWire has no {direction} node named {name}"))
        })
    }

    /// Records the node until nobody wants more, or until PipeWire ends it.
    fn record(
        &self,
        name: &str,
        direction: Direction,
        found: &Found,
        recording: Recording,
    ) -> Result<(), Fault> {
        let Recording {
            stream: stream_name,
            linked,
            mut samples,
        } = recording;
        let broken = |error: &dyn std::fmt::Display| {
            Fault::Unavailable(format!("the stream of the tap: {error}"))
        };
        samples.starts(found);
        let is_over = Rc::new(Cell::new(false));
        let gone = samples.gone().try_clone_to_owned();
        let gone = gone.map_err(|error| broken(&error))?;
        let _gone = self.main_loop.loop_().add_io(gone.as_fd(), IoFlags::IN, {
            let is_over = is_over.clone();
            move |_| is_over.set(true)
        });

        let properties = properties(name, &stream_name, direction);
        let stream = StreamRc::new(self.core.clone(), &stream_name, properties)
            .map_err(|error| broken(&error))?;
        let ended = Rc::new(RefCell::new(None));
        let is_linked = Rc::new(Cell::new(false));
        let _listener = stream
            .add_local_listener_with_user_data(())
            .state_changed({
                let ended = ended.clone();
                move |_, (), old, new| match new {
                    StreamState::Error(why) => *ended.borrow_mut() = Some(why),
                    StreamState::Unconnected if old != StreamState::Unconnected => {
                        *ended.borrow_mut() = Some("PipeWire removed it".to_string());
                    }
                    _ => {}
                }
            })
            .process({
                let (is_over, is_linked) = (is_over.clone(), is_linked.clone());
                let (news, samples) = (self.news.clone(), RefCell::new(samples));
                move |stream, ()| {
                    let each = |block: &[u8]| {
                        if is_linked.get() && !is_over.get() && !samples.borrow_mut().push(block) {
                            is_over.set(true);
                        }
                    };
                    guard(&news, || take(stream, each));
                }
            })
            .register()
            .map_err(|error| broken(&error))?;
        let format = format(found, direction).ok_or_else(|| {
            broken(&format!(
                "PipeWire has no format with {} channels",
                found.channels
            ))
        })?;
        let format = Pod::from_bytes(&format).ok_or_else(|| broken(&"no format"))?;
        stream
            .connect(
                StreamDirection::Input,
                None,
                StreamFlags::AUTOCONNECT | StreamFlags::MAP_BUFFERS,
                &mut [format],
            )
            .map_err(|error| broken(&error))?;

        let id = found.id;
        let deadline = Instant::now() + LINKS_WITHIN;
        let mut linked = Some(linked);
        while !is_over.get() {
            self.turn(linked.is_some().then_some(deadline))
                .map_err(|why| broken(&why))?;
            if let Some(why) = ended.borrow_mut().take() {
                return Err(match linked {
                    Some(_) => {
                        Fault::WrongTarget(format!("PipeWire made no link to the node {id}: {why}"))
                    }
                    None => broken(&why),
                });
            }
            let graph = self.news.graph.borrow();
            match graph.link(stream.node_id(), id) {
                Link::Target => {
                    if let Some(linked) = linked.take() {
                        is_linked.set(true);
                        linked();
                    }
                }
                Link::Elsewhere => {
                    return Err(Fault::WrongTarget(format!(
                        "PipeWire linked the tap to a node other than the {id} this request named"
                    )));
                }
                Link::Nothing if linked.is_some() && Instant::now() >= deadline => {
                    return Err(Fault::WrongTarget(format!(
                        "PipeWire made no link to the node {id} within {}s",
                        LINKS_WITHIN.as_secs()
                    )));
                }
                Link::Nothing => {}
            }
            if !graph.has(id) {
                return Err(broken(&format!("the node {id} went away")));
            }
        }
        Ok(())
    }
}

/// Reads an object that the registry names. The client asks for the format of the node that it
/// looks for, and for the settings of the graph.
fn add(
    news: &Rc<News>,
    registry: &RegistryRc,
    global: &GlobalObject<&DictRef>,
    wanted: &str,
    direction: Direction,
) {
    let Some(props) = global.props else { return };
    let number = |key| props.get(key).and_then(|text| text.parse().ok());
    match global.type_ {
        ObjectType::Node => {
            let class = props.get("media.class").and_then(Direction::of);
            let (Some(name), Some(class)) = (props.get("node.name"), class) else {
                return;
            };
            news.graph.borrow_mut().add_node(global.id, name, class);
            if name == wanted && class == direction {
                listen_to_node(news, registry, global);
            }
        }
        ObjectType::Link => {
            if let (Some(from), Some(to)) = (number("link.output.node"), number("link.input.node"))
            {
                news.graph.borrow_mut().add_link(global.id, from, to);
            }
        }
        ObjectType::Metadata if props.get("metadata.name") == Some("settings") => {
            listen_to_settings(news, registry, global);
        }
        _ => {}
    }
}

fn listen_to_node(news: &Rc<News>, registry: &RegistryRc, global: &GlobalObject<&DictRef>) {
    let Ok(node) = registry.bind::<Node, _>(global) else {
        return;
    };
    let id = global.id;
    let listener = node
        .add_listener_local()
        .param({
            let news = Rc::downgrade(news);
            move |_, kind, _, _, param| {
                let (Some(news), Some(param)) = (news.upgrade(), param) else {
                    return;
                };
                guard(&news, || {
                    let rate = audio_number(param, sys::SPA_FORMAT_AUDIO_rate);
                    let channels = audio_number(param, sys::SPA_FORMAT_AUDIO_channels);
                    let mut graph = news.graph.borrow_mut();
                    if kind == ParamType::Format {
                        graph.set_format(id, rate, channels);
                    } else {
                        graph.set_offer(id, channels);
                    }
                });
            }
        })
        .register();
    for kind in [ParamType::Format, ParamType::EnumFormat] {
        node.enum_params(0, Some(kind), 0, u32::MAX);
    }
    news.nodes.borrow_mut().push((listener, node));
}

fn listen_to_settings(news: &Rc<News>, registry: &RegistryRc, global: &GlobalObject<&DictRef>) {
    let Ok(metadata) = registry.bind::<Metadata, _>(global) else {
        return;
    };
    let listener = metadata
        .add_listener_local()
        .property({
            let news = Rc::downgrade(news);
            move |_, key, _, value| {
                let rate = value.and_then(|value| value.parse().ok());
                if let (Some("clock.rate"), Some(news)) = (key, news.upgrade()) {
                    guard(&news, || {
                        news.graph.borrow_mut().set_rate(rate.unwrap_or(0))
                    });
                }
                0
            }
        })
        .register();
    news.settings.replace(Some((listener, metadata)));
}

/// Reads a number of a format. In the formats that a node offers it can be a choice, whose
/// default is what the node takes when no client wants another one. It is 0 when there is none.
fn audio_number(format: &Pod, key: u32) -> u32 {
    let Ok((_, Value::Object(format))) = PodDeserializer::deserialize_any_from(format.as_bytes())
    else {
        return 0;
    };
    let property = format.properties.into_iter().find(|it| it.key == key);
    let number = match property.map(|property| property.value) {
        Some(Value::Int(number)) => number,
        Some(Value::Choice(ChoiceValue::Int(choice))) => match choice.1 {
            ChoiceEnum::None(number) => number,
            ChoiceEnum::Range { default, .. }
            | ChoiceEnum::Step { default, .. }
            | ChoiceEnum::Enum { default, .. }
            | ChoiceEnum::Flags { default, .. } => default,
        },
        _ => 0,
    };
    u32::try_from(number).unwrap_or(0)
}

/// What the stream is, for WirePlumber and for somebody who looks at the graph. Its name has the
/// id of the request and not the name of the endpoint.
fn properties(node: &str, stream: &str, direction: Direction) -> PropertiesBox {
    let mut properties = properties! {
        *pw::keys::APP_NAME => "audio-capture",
        *pw::keys::MEDIA_TYPE => "Audio",
        *pw::keys::MEDIA_CATEGORY => "Capture",
        *pw::keys::MEDIA_ROLE => "Music",
        *pw::keys::NODE_NAME => stream,
        "target.object" => node,
        "node.dont-reconnect" => "true",
        "node.dont-fallback" => "true",
        // WirePlumber would give the stream the volume and the target of an earlier one.
        "state.restore-props" => "false",
        "state.restore-target" => "false",
    };
    match direction {
        // The stream gets what the Sink plays, from before its mute.
        Direction::Sink => properties.insert("stream.capture.sink", "true"),
        // The channels of a Source are the inputs of an interface. PipeWire would mix them or
        // change their order to match the speakers of the stream.
        Direction::Source => properties.insert("stream.dont-remix", "true"),
    }
    properties
}

/// The format of the samples: 16 bits at the rate and with the channels of the node, so that
/// nothing else converts them.
fn format(found: &Found, direction: Direction) -> Option<Vec<u8>> {
    let channels = found.channels as usize;
    let mut positions = [0; sys::SPA_AUDIO_MAX_CHANNELS as usize];
    let mut info = AudioInfoRaw::new();
    info.set_format(AudioFormat::S16LE);
    info.set_rate(found.rate);
    info.set_channels(found.channels);
    match speakers(found.channels) {
        Some(speakers) if direction == Direction::Sink || channels == 1 => {
            positions.get_mut(..channels)?.copy_from_slice(speakers);
            info.set_position(positions);
        }
        _ if direction == Direction::Sink => {
            positions.get(..channels)?;
            info.set_flags(AudioInfoRawFlags::UNPOSITIONED);
        }
        // The inputs of an interface have numbers in place of positions.
        _ => {
            for (position, input) in positions.get_mut(..channels)?.iter_mut().zip(0..) {
                *position = sys::SPA_AUDIO_CHANNEL_AUX0 + input;
            }
            info.set_position(positions);
        }
    }
    let object = Value::Object(Object {
        type_: SpaTypes::ObjectParamFormat.as_raw(),
        id: ParamType::EnumFormat.as_raw(),
        properties: info.into(),
    });
    let written = PodSerializer::serialize(io::Cursor::new(Vec::new()), &object);
    written.ok().map(|(bytes, _)| bytes.into_inner())
}

/// Where the speakers of a layout are, by their number. PipeWire's own programs take the same.
fn speakers(channels: u32) -> Option<&'static [u32]> {
    use sys::{
        SPA_AUDIO_CHANNEL_FC as FC, SPA_AUDIO_CHANNEL_FL as FL, SPA_AUDIO_CHANNEL_FR as FR,
        SPA_AUDIO_CHANNEL_LFE as LFE, SPA_AUDIO_CHANNEL_MONO as MONO, SPA_AUDIO_CHANNEL_RL as RL,
        SPA_AUDIO_CHANNEL_RR as RR, SPA_AUDIO_CHANNEL_SL as SL, SPA_AUDIO_CHANNEL_SR as SR,
    };
    Some(match channels {
        1 => &[MONO],
        2 => &[FL, FR],
        3 => &[FL, FR, LFE],
        4 => &[FL, FR, RL, RR],
        5 => &[FL, FR, FC, SL, SR],
        6 => &[FL, FR, FC, LFE, SL, SR],
        7 => &[FL, FR, FC, RL, RR, SL, SR],
        8 => &[FL, FR, FC, LFE, RL, RR, SL, SR],
        _ => return None,
    })
}

/// Hands over each block that PipeWire has for the stream.
fn take(stream: &Stream, mut each: impl FnMut(&[u8])) {
    while let Some(mut buffer) = stream.dequeue_buffer() {
        let Some(data) = buffer.datas_mut().first_mut() else {
            continue;
        };
        let (offset, size) = (data.chunk().offset() as usize, data.chunk().size() as usize);
        if let Some(block) = data.data().and_then(|data| data.get(offset..offset + size)) {
            each(block);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_panic_in_a_callback_ends_the_connection() {
        let news = News::default();
        guard(&news, || {});
        assert_eq!(*news.closed.borrow(), None);
        guard(&news, || panic!("a fault"));
        assert!(news.closed.borrow().is_some());
    }
}
