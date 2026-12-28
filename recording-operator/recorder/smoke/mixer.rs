//! The mixer of play.sh: a Sink and a Source with 18 channels each, and a
//! cable from every channel of the one to the same channel of the other.
//!
//! `mixer SINK SOURCE` creates the two nodes. Each one is in the group of its
//! own clock, `sink-clock` and `source-clock`, as the two sides of a card are in
//! PipeWire. A sound comes back [`TRIP`] frames after it left the Sink, by the
//! time that the two clocks say. So whoever compares the clocks has to find
//! exactly that.

use std::cell::Cell;
use std::error::Error;
use std::rc::Rc;
use std::sync::atomic::{AtomicPtr, Ordering};
use std::sync::{Arc, Mutex};
use std::{env, io, ptr};

use pipewire as pw;
use pw::context::ContextRc;
use pw::main_loop::MainLoopRc;
use pw::properties::properties;
use pw::spa::param::ParamType;
use pw::spa::param::audio::{AudioFormat, AudioInfoRaw};
use pw::spa::pod::serialize::PodSerializer;
use pw::spa::pod::{Object, Pod, Value};
use pw::spa::sys as spa_sys;
use pw::spa::utils::{Direction, SpaTypes};
use pw::stream::{Stream, StreamFlags, StreamRc};

const CHANNELS: usize = 18;
const RATE: u32 = 48_000;

/// How long the cable is: 50 ms, which is more than two cycles.
const TRIP: u64 = 2_400;

/// The frames that the cable has space for.
const ROOM: usize = 1 << 16;

type Cable = Arc<Mutex<Vec<[f32; CHANNELS]>>>;
type Clock = Arc<AtomicPtr<spa_sys::spa_io_position>>;

/// Counts the frames of one side by the time of the machine.
struct Count {
    clock: Clock,
    next: Cell<u64>,
}

impl Count {
    /// The number of the first frame of this cycle.
    fn begin(&self) -> Option<u64> {
        let position = self.clock.load(Ordering::SeqCst);
        if position.is_null() {
            return None;
        }
        // SAFETY: PipeWire keeps this memory mapped while the stream has a
        // driver.
        let nanoseconds = unsafe { ptr::read_volatile(&raw const (*position).clock.nsec) };
        let now = (u128::from(nanoseconds) * u128::from(RATE) / 1_000_000_000) as u64;
        // The time is rounded, and a frame must not be there twice.
        let next = self.next.get();
        Some(if now.abs_diff(next) <= 2 { next } else { now })
    }
}

/// Calls `each` with the data of each channel and the frames in it.
fn with_buffer(stream: &Stream, is_output: bool, mut each: impl FnMut(&mut [&mut [f32]])) {
    // SAFETY: a dequeued buffer belongs to this function until it is queued
    // again. MAP_BUFFERS makes each data pointer valid for maxsize bytes.
    unsafe {
        let buffer = stream.dequeue_raw_buffer();
        if buffer.is_null() {
            return;
        }
        let spa = &*(*buffer).buffer;
        let datas = std::slice::from_raw_parts_mut(spa.datas, spa.n_datas as usize);
        let mut channels: Vec<&mut [f32]> = Vec::with_capacity(CHANNELS);
        for data in datas {
            let chunk = &mut *data.chunk;
            if is_output {
                let frames = (*buffer).requested.min(u64::from(data.maxsize) / 4) as u32;
                (chunk.offset, chunk.stride, chunk.size) = (0, 4, frames * 4);
            }
            let start = data
                .data
                .cast::<u8>()
                .add(chunk.offset as usize)
                .cast::<f32>();
            channels.push(std::slice::from_raw_parts_mut(
                start,
                chunk.size as usize / 4,
            ));
        }
        each(&mut channels);
        stream.queue_raw_buffer(buffer);
    }
}

fn main() -> Result<(), Box<dyn Error>> {
    let names: Vec<String> = env::args().skip(1).collect();
    let [sink, source] = &names[..] else {
        return Err("usage: mixer SINK SOURCE".into());
    };
    pw::init();
    let main_loop = MainLoopRc::new(None)?;
    let context = ContextRc::new(&main_loop, None)?;
    let core = context.connect_rc(None)?;
    let cable: Cable = Arc::new(Mutex::new(vec![[0.0; CHANNELS]; ROOM]));

    let mut held = Vec::new();
    for (name, class, group) in [
        (sink, "Audio/Sink", "sink-clock"),
        (source, "Audio/Source", "source-clock"),
    ] {
        let is_source = class == "Audio/Source";
        let stream = StreamRc::new(
            core.clone(),
            name,
            properties! {
                *pw::keys::MEDIA_CLASS => class,
                *pw::keys::NODE_NAME => name.as_str(),
                "node.group" => group,
                "node.always-process" => "true",
            },
        )?;
        let clock = Clock::default();
        let count = Rc::new(Count {
            clock: Arc::clone(&clock),
            next: Cell::new(0),
        });
        let cable = Arc::clone(&cable);
        let listener = stream
            .add_local_listener_with_user_data(())
            .io_changed(move |_, (), id, area, _| {
                if id == spa_sys::SPA_IO_Position {
                    clock.store(area.cast(), Ordering::SeqCst);
                }
            })
            .process(move |stream, ()| {
                let Some(begin) = count.begin() else { return };
                let mut cable = cable.lock().unwrap();
                with_buffer(stream, is_source, |channels| {
                    let frames = channels.first().map_or(0, |channel| channel.len());
                    // What a Source gives was captured before the cycle.
                    let first = if is_source {
                        begin - frames as u64
                    } else {
                        begin + TRIP
                    };
                    for index in 0..frames {
                        let held = &mut cable[(first as usize + index) % ROOM];
                        for (channel, held) in channels.iter_mut().zip(held) {
                            if is_source {
                                channel[index] = std::mem::take(held);
                            } else {
                                *held = channel[index];
                            }
                        }
                    }
                    count.next.set(begin + frames as u64);
                });
            })
            .register()?;

        let mut info = AudioInfoRaw::new();
        info.set_format(AudioFormat::F32P);
        info.set_rate(RATE);
        info.set_channels(CHANNELS as u32);
        let mut position = [0; spa_sys::SPA_AUDIO_MAX_CHANNELS as usize];
        for (position, channel) in position.iter_mut().zip(0..CHANNELS as u32) {
            *position = spa_sys::SPA_AUDIO_CHANNEL_AUX0 + channel;
        }
        info.set_position(position);
        let object = Value::Object(Object {
            type_: SpaTypes::ObjectParamFormat.as_raw(),
            id: ParamType::EnumFormat.as_raw(),
            properties: info.into(),
        });
        let (format, _) = PodSerializer::serialize(io::Cursor::new(Vec::new()), &object)?;
        let format = format.into_inner();
        let format = Pod::from_bytes(&format).ok_or("the format isn't a valid pod")?;
        let direction = if is_source {
            Direction::Output
        } else {
            Direction::Input
        };
        stream.connect(
            direction,
            None,
            StreamFlags::MAP_BUFFERS | StreamFlags::RT_PROCESS,
            &mut [format],
        )?;
        held.push((listener, stream));
    }
    main_loop.run();
    Ok(())
}
