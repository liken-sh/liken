//! Frames of an output, from weston through `weston_capture_v1`.
//!
//! Each capture opens its own connection to the capture socket, so the server has none while
//! nobody captures. weston offers version 2 of the protocol, and this client asks for version 1,
//! where a source has one format and not a list.

#[cfg(test)]
pub mod fake;
mod pixels;
mod protocol;

use crate::failure::words;
use crate::request::ScreenSize;
use pixels::Pixels;
use protocol::weston_capture_source_v1::{self, WestonCaptureSourceV1};
use protocol::weston_capture_v1::{Source, WestonCaptureV1};
use rustix::event::{PollFd, PollFlags, Timespec, poll};
use std::io;
use std::os::unix::net::UnixStream;
use std::path::{Path, PathBuf};
use std::time::Duration;
use wayland_client::backend::WaylandError;
use wayland_client::protocol::wl_buffer::WlBuffer;
use wayland_client::protocol::wl_callback::{self, WlCallback};
use wayland_client::protocol::wl_output::{self, WlOutput};
use wayland_client::protocol::wl_registry::{self, WlRegistry};
use wayland_client::protocol::wl_shm::{self, WlShm};
use wayland_client::protocol::wl_shm_pool::WlShmPool;
use wayland_client::{Connection, Dispatch, DispatchError, EventQueue, Proxy, QueueHandle, WEnum};

/// How long the compositor can take for each step: its outputs, the description of a frame, and a
/// frame.
const STEP: Duration = Duration::from_secs(5);

/// How many times one frame is asked for. An output whose size changes each time would otherwise
/// go on without an end.
const ATTEMPTS: u32 = 4;

/// Each format below has four bytes for a pixel. The rows have no gap between them, because
/// weston's way to read the picture back from the GPU takes no other buffer.
pub const PIXEL: usize = 4;

/// Why there is no frame.
#[derive(Debug, PartialEq, Eq)]
pub enum Fault {
    /// The compositor refuses this client, and says why. It refuses the next time too.
    Refused(String),
    /// Anything else, which a later request can find gone.
    Lost(String),
}

impl From<String> for Fault {
    fn from(why: String) -> Self {
        Fault::Lost(why)
    }
}

/// What the compositor says about an output and its frames.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Screen {
    /// The size of a frame, and the refresh rate.
    pub size: ScreenSize,
    /// How many pixels of a frame are one logical pixel.
    pub scale: i32,
    /// The DRM fourcc of the frames.
    pub fourcc: u32,
    /// What ffmpeg calls it.
    pub pixels: &'static str,
}

impl Screen {
    /// The bytes of one row.
    pub fn stride(&self) -> usize {
        self.size.width as usize * PIXEL
    }

    /// The four characters of the fourcc.
    pub fn fourcc_name(&self) -> String {
        name_of(self.fourcc)
    }
}

fn name_of(fourcc: u32) -> String {
    fourcc
        .to_le_bytes()
        .iter()
        .map(|byte| char::from(*byte))
        .collect()
}

/// What to do when the output has another size or format than before.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Change {
    /// Take the frame as it is now, for a still.
    Follow,
    /// End, for a clip. ffmpeg reads the size and the format once, when it starts.
    End,
}

/// One connection to the compositor, for the frames of one output.
pub struct Session {
    queue: EventQueue<State>,
    state: State,
    socket: PathBuf,
    shm: WlShm,
    source: WestonCaptureSourceV1,
    change: Change,
    scale: i32,
    refresh: u32,
    buffer: Buffer,
}

/// The memory of a frame, and what the compositor calls it.
struct Buffer {
    screen: Screen,
    pixels: Pixels,
    wayland: WlBuffer,
}

impl Drop for Buffer {
    fn drop(&mut self) {
        self.wayland.destroy();
    }
}

/// What the compositor said so far.
#[derive(Default)]
struct State {
    shm: Option<WlShm>,
    capture: Option<WestonCaptureV1>,
    outputs: Vec<Output>,
    answered: bool,
    fourcc: Option<u32>,
    size: Option<(i32, i32)>,
    reply: Option<Reply>,
}

struct Output {
    wayland: WlOutput,
    name: String,
    scale: i32,
    refresh: u32,
}

enum Reply {
    Complete,
    Retry,
    Failed(String),
}

impl Session {
    /// Connects and finds the output with this connector.
    pub fn open(socket: &Path, connector: &str, change: Change) -> Result<Self, Fault> {
        let stream = UnixStream::connect(socket).map_err(|error| {
            format!(
                "connecting to the capture socket: dial unix {}: connect: {}",
                socket.display(),
                words(error)
            )
        })?;
        let connection = Connection::from_socket(stream).map_err(|error| error.to_string())?;
        let mut queue = connection.new_event_queue();
        let handle = queue.handle();
        let display = connection.display();
        let mut state = State::default();

        // The first answer has the interfaces. An output says its name and its mode only to a
        // client that asked for it, so they come with the second.
        display.get_registry(&handle, ());
        display.sync(&handle, ());
        wait(&mut queue, &mut state, socket, |state| state.answered)?;
        let lacks = |name: &str| format!("the compositor on the capture socket offers no {name}");
        let shm = state.shm.clone().ok_or_else(|| lacks("wl_shm"))?;
        let capture = state
            .capture
            .clone()
            .ok_or_else(|| lacks("weston_capture_v1"))?;
        state.answered = false;
        display.sync(&handle, ());
        wait(&mut queue, &mut state, socket, |state| state.answered)?;

        let output = state.outputs.iter().find(|output| output.name == connector);
        let output =
            output.ok_or_else(|| format!("the compositor has no output named {connector}"))?;
        let (scale, refresh) = (output.scale, output.refresh);
        // weston has the framebuffer of each output. It has the writeback connector only on some
        // hardware, and the blending space only with color management. It puts all planes of the
        // output into this one for the time of a capture, so a video is in the frame too.
        let source = capture.create(&output.wayland, Source::Framebuffer, &handle, ());
        wait(&mut queue, &mut state, socket, |state| {
            matches!(state.reply, Some(Reply::Failed(_)))
                || (state.fourcc.is_some() && state.size.is_some())
        })?;
        if let Some(Reply::Failed(why)) = state.reply.take() {
            return Err(Fault::Refused(why));
        }
        let buffer = state.buffer(&shm, &handle, scale, refresh)?;
        Ok(Session {
            queue,
            state,
            socket: socket.to_path_buf(),
            shm,
            source,
            change,
            scale,
            refresh,
            buffer,
        })
    }

    /// The output as of the last frame.
    pub fn screen(&self) -> &Screen {
        &self.buffer.screen
    }

    /// The bytes of the last frame.
    pub fn pixels(&self) -> &[u8] {
        &self.buffer.pixels
    }

    /// Takes a frame.
    pub fn frame(&mut self) -> Result<(), Fault> {
        for _ in 0..ATTEMPTS {
            // The compositor ends the connection on a second request before the first one's answer.
            self.source.capture(&self.buffer.wayland);
            wait(&mut self.queue, &mut self.state, &self.socket, |state| {
                state.reply.is_some()
            })?;
            match self.state.reply.take() {
                Some(Reply::Complete) => return Ok(()),
                Some(Reply::Failed(why)) => return Err(Fault::Refused(why)),
                Some(Reply::Retry) | None => self.retry()?,
            }
        }
        let why =
            format!("the compositor replied with retry to {ATTEMPTS} capture requests in a row");
        Err(Fault::Lost(why))
    }

    /// Makes a new buffer, because the compositor can't use the one it got. Its events before the
    /// retry have the size and the format that it needs.
    fn retry(&mut self) -> Result<(), Fault> {
        let handle = self.queue.handle();
        let was = &self.buffer.screen;
        let (width, height) = self.state.size.unwrap_or_default();
        let same = (width, height) == (was.size.width as i32, was.size.height as i32)
            && self.state.fourcc == Some(was.fourcc);
        if self.change == Change::End && !same {
            let (old_width, old_height) = (was.size.width, was.size.height);
            return Err(Fault::Lost(format!(
                "the screen changed from {old_width}x{old_height} to {width}x{height}"
            )));
        }
        self.buffer = self
            .state
            .buffer(&self.shm, &handle, self.scale, self.refresh)?;
        Ok(())
    }
}

impl State {
    /// Makes a buffer of the size and the format that the compositor asked for.
    fn buffer(
        &self,
        shm: &WlShm,
        handle: &QueueHandle<State>,
        scale: i32,
        refresh: u32,
    ) -> Result<Buffer, Fault> {
        let fourcc = self.fourcc.unwrap_or_default();
        let (format, pixels) = formats(fourcc).ok_or_else(|| {
            let name = name_of(fourcc);
            format!("no ffmpeg pixel format matches the compositor's capture format {name} (0x{fourcc:08x})")
        })?;
        let (width, height) = self.size.unwrap_or_default();
        let bytes = i64::from(width) * i64::from(height) * PIXEL as i64;
        let size = i32::try_from(bytes)
            .ok()
            .filter(|_| width > 0 && height > 0);
        let size = size.ok_or_else(|| {
            format!(
                "the compositor reports a capture size of {width}x{height}, which has no pixels"
            )
        })?;
        let memory = Pixels::new(size as usize)?;
        let pool = shm.create_pool(memory.file(), size, handle, ());
        let stride = width * PIXEL as i32;
        let wayland = pool.create_buffer(0, width, height, stride, format, handle, ());
        pool.destroy();
        let size = ScreenSize {
            width: width as u32,
            height: height as u32,
            refresh,
        };
        Ok(Buffer {
            screen: Screen {
                size,
                scale,
                fourcc,
                pixels,
            },
            pixels: memory,
            wayland,
        })
    }
}

/// The name of a DRM format in Wayland and in ffmpeg. weston's renderer chooses the format by the
/// hardware.
fn formats(fourcc: u32) -> Option<(wl_shm::Format, &'static str)> {
    match &fourcc.to_le_bytes() {
        b"XR24" => Some((wl_shm::Format::Xrgb8888, "bgr0")),
        b"AR24" => Some((wl_shm::Format::Argb8888, "bgra")),
        b"XB24" => Some((wl_shm::Format::Xbgr8888, "rgb0")),
        b"AB24" => Some((wl_shm::Format::Abgr8888, "rgba")),
        _ => None,
    }
}

/// Handles the events of the compositor until `done`, for [`STEP`] at most without a new one.
fn wait(
    queue: &mut EventQueue<State>,
    state: &mut State,
    socket: &Path,
    done: impl Fn(&State) -> bool,
) -> Result<(), String> {
    wait_for(STEP, queue, state, socket, done)
}

fn wait_for(
    step: Duration,
    queue: &mut EventQueue<State>,
    state: &mut State,
    socket: &Path,
    done: impl Fn(&State) -> bool,
) -> Result<(), String> {
    loop {
        queue.dispatch_pending(state).map_err(|error| match error {
            DispatchError::Backend(error) => cause(error),
            bad => bad.to_string(),
        })?;
        if done(state) {
            return Ok(());
        }
        queue.flush().map_err(cause)?;
        let Some(read) = queue.prepare_read() else {
            continue;
        };
        let step = Timespec::try_from(step).map_err(|error| error.to_string())?;
        let connection = read.connection_fd();
        let ready = poll(&mut [PollFd::new(&connection, PollFlags::IN)], Some(&step));
        match ready {
            Ok(0) => return Err(format!("read unix @->{}: i/o timeout", socket.display())),
            Err(rustix::io::Errno::INTR) => continue,
            Err(error) => return Err(words(error.into())),
            Ok(_) => match read.read() {
                Err(WaylandError::Io(error)) if error.kind() == io::ErrorKind::WouldBlock => {}
                result => {
                    result.map_err(cause)?;
                }
            },
        }
    }
}

/// Why the connection ended.
fn cause(error: WaylandError) -> String {
    match error {
        WaylandError::Protocol(error) => format!(
            "the compositor sent a protocol error for object {}, code {}: {}",
            error.object_id, error.code, error.message
        ),
        WaylandError::Io(error) => match error.kind() {
            io::ErrorKind::BrokenPipe
            | io::ErrorKind::ConnectionReset
            | io::ErrorKind::UnexpectedEof => "EOF".to_string(),
            _ => words(error),
        },
    }
}

impl Dispatch<WlRegistry, ()> for State {
    fn event(
        state: &mut Self,
        registry: &WlRegistry,
        event: wl_registry::Event,
        (): &(),
        _: &Connection,
        handle: &QueueHandle<Self>,
    ) {
        let wl_registry::Event::Global {
            name,
            interface,
            version,
        } = event
        else {
            return;
        };
        if interface == WlShm::interface().name {
            state.shm = Some(registry.bind(name, 1, handle, ()));
        } else if interface == WestonCaptureV1::interface().name {
            state.capture = Some(registry.bind(name, 1, handle, ()));
        } else if interface == WlOutput::interface().name {
            let wayland = registry.bind(name, version.min(4), handle, state.outputs.len());
            state.outputs.push(Output {
                wayland,
                name: String::new(),
                scale: 1,
                refresh: 0,
            });
        }
    }
}

impl Dispatch<WlOutput, usize> for State {
    fn event(
        state: &mut Self,
        _: &WlOutput,
        event: wl_output::Event,
        index: &usize,
        _: &Connection,
        _: &QueueHandle<Self>,
    ) {
        let output = &mut state.outputs[*index];
        match event {
            wl_output::Event::Name { name } => output.name = name,
            wl_output::Event::Scale { factor } => output.scale = factor,
            wl_output::Event::Mode {
                flags: WEnum::Value(flags),
                refresh,
                ..
            } if flags.contains(wl_output::Mode::Current) => {
                output.refresh = hertz(refresh);
            }
            _ => {}
        }
    }
}

/// Rounds millihertz to the whole number that the status of the `Display` has too.
fn hertz(millihertz: i32) -> u32 {
    (u32::try_from(millihertz).unwrap_or(0) + 500) / 1000
}

impl Dispatch<WestonCaptureSourceV1, ()> for State {
    fn event(
        state: &mut Self,
        _: &WestonCaptureSourceV1,
        event: weston_capture_source_v1::Event,
        (): &(),
        _: &Connection,
        _: &QueueHandle<Self>,
    ) {
        use weston_capture_source_v1::Event;
        match event {
            Event::Format { drm_format } => state.fourcc = Some(drm_format),
            Event::Size { width, height } => state.size = Some((width, height)),
            Event::Complete => state.reply = Some(Reply::Complete),
            Event::Retry => state.reply = Some(Reply::Retry),
            Event::Failed { msg } => state.reply = Some(Reply::Failed(msg.unwrap_or_default())),
            Event::FormatsDone => {}
        }
    }
}

impl Dispatch<WlCallback, ()> for State {
    fn event(
        state: &mut Self,
        _: &WlCallback,
        event: wl_callback::Event,
        (): &(),
        _: &Connection,
        _: &QueueHandle<Self>,
    ) {
        if let wl_callback::Event::Done { .. } = event {
            state.answered = true;
        }
    }
}

// The formats of wl_shm are in the format event of the source already, and nothing waits for a
// buffer to come back.
wayland_client::delegate_noop!(State: ignore WlShm);
wayland_client::delegate_noop!(State: ignore WlShmPool);
wayland_client::delegate_noop!(State: ignore WlBuffer);
wayland_client::delegate_noop!(State: ignore WestonCaptureV1);

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_compositor_that_says_nothing_is_lost() {
        let (here, _there) = UnixStream::pair().expect("two sockets");
        let connection = Connection::from_socket(here).expect("a connection");
        let mut queue = connection.new_event_queue();
        let mut state = State::default();
        let step = Duration::from_millis(1);
        let socket = Path::new("/run/wayland-capture");
        let result = wait_for(step, &mut queue, &mut state, socket, |state| state.answered);
        assert_eq!(
            result,
            Err("read unix @->/run/wayland-capture: i/o timeout".to_string())
        );
    }

    #[test]
    fn a_compositor_that_sends_an_error_is_quoted() {
        use std::io::Write;
        let (here, mut there) = UnixStream::pair().expect("two sockets");
        let connection = Connection::from_socket(here).expect("a connection");
        let mut queue = connection.new_event_queue();
        // wl_display.error for object 1, code 3.
        let text = b"no more\0";
        let words = [1, (20 + text.len() as u32) << 16, 1, 3, text.len() as u32];
        let words = words.iter().flat_map(|word| word.to_ne_bytes());
        let message: Vec<u8> = words.chain(text.iter().copied()).collect();
        there.write_all(&message).expect("sending");
        let socket = Path::new("/run/wayland-capture");
        let result = wait(&mut queue, &mut State::default(), socket, |state| {
            state.answered
        });
        let want = "the compositor sent a protocol error for object 1, code 3: no more";
        assert_eq!(result, Err(want.to_string()));
    }
}
