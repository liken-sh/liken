//! A compositor for tests, on a socket of its own. It has one output and the capture interface,
//! and answers each capture as its script says.

use rustix::event::{PollFd, PollFlags, poll};
use serde::Deserialize;
use std::fs::File;
use std::net::Shutdown;
use std::os::unix::fs::FileExt;
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use tempfile::TempDir;
use wayland_server::backend::{ClientData, ClientId, DisconnectReason};
use wayland_server::protocol::wl_buffer::{self, WlBuffer};
use wayland_server::protocol::wl_output::{self, WlOutput};
use wayland_server::protocol::wl_shm::{self, WlShm};
use wayland_server::protocol::wl_shm_pool::{self, WlShmPool};
use wayland_server::{
    Client, DataInit, Dispatch, Display, DisplayHandle, GlobalDispatch, New, Resource, WEnum,
};

mod protocol {
    #![allow(missing_docs, unused_imports, clippy::all)]
    use wayland_server;
    use wayland_server::protocol::*;

    pub mod __interfaces {
        use wayland_server::protocol::__interfaces::*;
        wayland_scanner::generate_interfaces!("src/compositor/weston-output-capture.xml");
    }
    use self::__interfaces::*;

    wayland_scanner::generate_server_code!("src/compositor/weston-output-capture.xml");
}
use protocol::weston_capture_source_v1::{self as source, WestonCaptureSourceV1};
use protocol::weston_capture_v1::{self as capture, WestonCaptureV1};

/// The output, as the files of ../../testdata/capture/answers have it.
#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Script {
    connector: String,
    scale: i32,
    width: i32,
    height: i32,
    refresh_millihertz: i32,
    fourcc: String,
    /// After the last one, each answer is a complete frame.
    #[serde(default)]
    replies: Vec<Reply>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
struct Reply {
    event: String,
    message: String,
    /// The new size of a retry, or 0 for the old one.
    width: i32,
    height: i32,
    /// The first byte of the frame. Each byte after it is one more.
    seed: u8,
}

/// A compositor that runs until the test ends.
pub struct Fake {
    folder: TempDir,
}

impl Fake {
    /// Starts it. Without a script, nothing is on the socket.
    pub fn start(script: Option<Script>) -> Self {
        let fake = Fake {
            folder: tempfile::tempdir().expect("making a directory"),
        };
        if let Some(script) = script {
            let listener = UnixListener::bind(fake.socket()).expect("listening");
            thread::spawn(move || run(&listener, script));
        }
        fake
    }

    /// Where it listens.
    pub fn socket(&self) -> PathBuf {
        self.folder.path().join("wayland-capture")
    }

    /// A directory that goes away with it.
    pub fn folder(&self) -> &Path {
        self.folder.path()
    }
}

struct State(Script);

/// The connection of a client, to close it.
struct Peer(UnixStream);

impl ClientData for Peer {
    fn initialized(&self, _: ClientId) {}
    fn disconnected(&self, _: ClientId, _: DisconnectReason) {}
}

fn run(listener: &UnixListener, script: Script) {
    let mut display = Display::<State>::new().expect("a display");
    let mut handle = display.handle();
    handle.create_global::<State, WlShm, ()>(1, ());
    handle.create_global::<State, WestonCaptureV1, ()>(2, ());
    handle.create_global::<State, WlOutput, ()>(4, ());
    let mut state = State(script);
    loop {
        let clients = display.as_fd_owned();
        let mut ready = [
            PollFd::new(listener, PollFlags::IN),
            PollFd::new(&clients, PollFlags::IN),
        ];
        poll(&mut ready, None).expect("waiting");
        if ready[0].revents().contains(PollFlags::IN) {
            let (stream, _) = listener.accept().expect("accepting");
            let peer = Peer(stream.try_clone().expect("the connection"));
            handle
                .insert_client(stream, Arc::new(peer))
                .expect("the client");
        }
        display.dispatch_clients(&mut state).expect("the requests");
        display.flush_clients().expect("the events");
    }
}

trait Descriptor {
    fn as_fd_owned(&mut self) -> std::os::fd::OwnedFd;
}

impl Descriptor for Display<State> {
    fn as_fd_owned(&mut self) -> std::os::fd::OwnedFd {
        use std::os::fd::AsFd;
        self.backend()
            .poll_fd()
            .as_fd()
            .try_clone_to_owned()
            .expect("the descriptor")
    }
}

impl GlobalDispatch<WlShm, ()> for State {
    fn bind(
        _: &mut Self,
        _: &DisplayHandle,
        _: &Client,
        new: New<WlShm>,
        (): &(),
        init: &mut DataInit<'_, Self>,
    ) {
        init.init(new, ());
    }
}

impl GlobalDispatch<WestonCaptureV1, ()> for State {
    fn bind(
        _: &mut Self,
        _: &DisplayHandle,
        _: &Client,
        new: New<WestonCaptureV1>,
        (): &(),
        init: &mut DataInit<'_, Self>,
    ) {
        init.init(new, ());
    }
}

impl GlobalDispatch<WlOutput, ()> for State {
    fn bind(
        state: &mut Self,
        _: &DisplayHandle,
        _: &Client,
        new: New<WlOutput>,
        (): &(),
        init: &mut DataInit<'_, Self>,
    ) {
        let output = init.init(new, ());
        let script = &state.0;
        let (width, height, refresh) = (script.width, script.height, script.refresh_millihertz);
        output.scale(script.scale);
        // The preferred mode isn't the one that the output has.
        output.mode(wl_output::Mode::Preferred, 640, 480, 30_000);
        output.mode(wl_output::Mode::Current, width, height, refresh);
        output.name(script.connector.clone());
        output.done();
    }
}

impl Dispatch<WlOutput, ()> for State {
    fn request(
        _: &mut Self,
        _: &Client,
        _: &WlOutput,
        _: wl_output::Request,
        (): &(),
        _: &DisplayHandle,
        _: &mut DataInit<'_, Self>,
    ) {
    }
}

impl Dispatch<WlShm, ()> for State {
    fn request(
        _: &mut Self,
        _: &Client,
        _: &WlShm,
        request: wl_shm::Request,
        (): &(),
        _: &DisplayHandle,
        init: &mut DataInit<'_, Self>,
    ) {
        if let wl_shm::Request::CreatePool { id, fd, size } = request {
            let file = File::from(fd);
            assert_eq!(file.metadata().expect("the file").len(), size as u64);
            init.init(id, Arc::new(file));
        }
    }
}

/// A buffer and its file.
struct Memory {
    file: Arc<File>,
    size: usize,
}

impl Dispatch<WlShmPool, Arc<File>> for State {
    fn request(
        state: &mut Self,
        _: &Client,
        _: &WlShmPool,
        request: wl_shm_pool::Request,
        file: &Arc<File>,
        _: &DisplayHandle,
        init: &mut DataInit<'_, Self>,
    ) {
        if let wl_shm_pool::Request::CreateBuffer {
            id,
            offset,
            width,
            height,
            stride,
            format,
        } = request
        {
            // A real compositor refuses another buffer.
            assert_eq!((offset, stride), (0, width * 4));
            let format = match format {
                WEnum::Value(wl_shm::Format::Argb8888) => "AR24".to_string(),
                WEnum::Value(wl_shm::Format::Xrgb8888) => "XR24".to_string(),
                other => String::from_utf8_lossy(&u32::from(other).to_le_bytes()).into_owned(),
            };
            assert_eq!(format, state.0.fourcc);
            let size = (stride * height) as usize;
            init.init(
                id,
                Memory {
                    file: file.clone(),
                    size,
                },
            );
        }
    }
}

impl Dispatch<WlBuffer, Memory> for State {
    fn request(
        _: &mut Self,
        _: &Client,
        _: &WlBuffer,
        _: wl_buffer::Request,
        _: &Memory,
        _: &DisplayHandle,
        _: &mut DataInit<'_, Self>,
    ) {
    }
}

impl Dispatch<WestonCaptureV1, ()> for State {
    fn request(
        state: &mut Self,
        _: &Client,
        _: &WestonCaptureV1,
        request: capture::Request,
        (): &(),
        _: &DisplayHandle,
        init: &mut DataInit<'_, Self>,
    ) {
        if let capture::Request::Create {
            source,
            capture_source_new_id,
            ..
        } = request
        {
            assert_eq!(source, WEnum::Value(capture::Source::Framebuffer));
            let source = init.init(capture_source_new_id, AtomicUsize::new(0));
            let fourcc = state
                .0
                .fourcc
                .as_bytes()
                .try_into()
                .expect("four characters");
            source.format(u32::from_le_bytes(fourcc));
            source.size(state.0.width, state.0.height);
        }
    }
}

impl Dispatch<WestonCaptureSourceV1, AtomicUsize> for State {
    fn request(
        state: &mut Self,
        client: &Client,
        source: &WestonCaptureSourceV1,
        request: source::Request,
        captures: &AtomicUsize,
        _: &DisplayHandle,
        _: &mut DataInit<'_, Self>,
    ) {
        let source::Request::Capture { buffer } = request else {
            return;
        };
        let memory: &Memory = buffer.data().expect("a buffer of this display");
        let complete = Reply {
            event: "complete".to_string(),
            ..Reply::default()
        };
        let reply = state
            .0
            .replies
            .get(captures.fetch_add(1, Ordering::Relaxed));
        let reply = reply.unwrap_or(&complete);
        match reply.event.as_str() {
            "complete" => {
                let bytes = (0..memory.size).map(|index| reply.seed.wrapping_add(index as u8));
                memory
                    .file
                    .write_all_at(&bytes.collect::<Vec<u8>>(), 0)
                    .expect("the frame");
                source.complete();
            }
            "retry" => {
                if reply.width > 0 {
                    source.size(reply.width, reply.height);
                }
                source.retry();
            }
            "failed" => source.failed(Some(reply.message.clone())),
            "close" => {
                let peer = client.get_data::<Peer>().expect("the connection");
                peer.0.shutdown(Shutdown::Both).expect("closing");
            }
            other => panic!("the script has a reply {other}"),
        }
    }
}
