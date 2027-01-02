//! The other side of a D-Bus connection: a bus of one's own, or bluetoothd on a real bus.

#![allow(dead_code)] // tests/probe.rs uses a part of this.

use std::collections::HashMap;
use std::io::{Read, Write};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::sync::{Arc, Mutex};
use std::thread;

use zbus::message::{PrimaryHeader, Type};
use zbus::{Message, ObjectPath, Variant};

pub const SOURCE: &str = "0000110a-0000-1000-8000-00805f9b34fb";

type Objects<'m> = HashMap<ObjectPath<'m>, HashMap<&'m str, HashMap<&'m str, Variant<'m>>>>;

/// What bluetoothd knows, and what the bus does.
#[derive(Clone, Default)]
pub struct State {
    pub adapter: bool,
    pub registered: bool,
    /// The bus gives no answer to this method.
    pub hangs: &'static str,
    /// The bus refuses the user.
    pub rejects: bool,
}

/// The objects of bluetoothd with this state.
fn objects(state: &State) -> Objects<'static> {
    if !state.adapter {
        return HashMap::new();
    }
    let advertised = if state.registered {
        vec![SOURCE]
    } else {
        vec![]
    };
    HashMap::from([(
        ObjectPath::try_from("/org/bluez/hci0").unwrap(),
        HashMap::from([
            (
                "org.bluez.Adapter1",
                HashMap::from([("UUIDs", Variant::from(advertised))]),
            ),
            (
                "org.bluez.Media1",
                HashMap::from([("SupportedUUIDs", Variant::from(vec![SOURCE]))]),
            ),
        ]),
    )])
}

pub fn read_message(socket: &mut UnixStream) -> Option<Message> {
    let mut bytes = vec![0; 16];
    socket.read_exact(&mut bytes).ok()?;
    let (_, length) = PrimaryHeader::parse_with_len(&bytes).unwrap();
    bytes.resize(length, 0);
    socket.read_exact(&mut bytes[16..]).ok()?;
    Some(Message::from_parts(bytes, &mut Vec::new()).unwrap())
}

pub fn read_line(socket: &mut UnixStream) -> Option<String> {
    let mut line = Vec::new();
    let mut byte = [0];
    while line.last() != Some(&b'\n') {
        socket.read_exact(&mut byte).ok()?;
        line.push(byte[0]);
    }
    Some(String::from_utf8(line).unwrap())
}

/// A signal that the profiles of the adapter changed.
pub fn changed() -> Message {
    Message::signal(
        "/org/bluez/hci0",
        "org.freedesktop.DBus.Properties",
        "PropertiesChanged",
    )
    .build(&(
        "org.bluez.Adapter1",
        HashMap::<&str, Variant<'_>>::new(),
        vec!["UUIDs"],
    ))
    .unwrap()
}

/// A bus with bluetoothd behind it, for one connection after the other.
pub struct FakeBus {
    pub state: Arc<Mutex<State>>,
    pub connection: Arc<Mutex<Option<UnixStream>>>,
}

impl FakeBus {
    pub fn start(path: &Path, state: State) -> FakeBus {
        let listener = UnixListener::bind(path).unwrap();
        let bus = FakeBus {
            state: Arc::new(Mutex::new(state)),
            connection: Arc::default(),
        };
        let (state, connection) = (bus.state.clone(), bus.connection.clone());
        thread::spawn(move || {
            for socket in listener.incoming() {
                let socket = socket.unwrap();
                *connection.lock().unwrap() = Some(socket.try_clone().unwrap());
                let _ = serve(socket, &state);
            }
        });
        bus
    }

    pub fn change(&self, change: impl FnOnce(&mut State)) {
        change(&mut self.state.lock().unwrap());
    }

    /// Sends a signal to the program.
    pub fn send(&self, message: &Message) {
        self.connection
            .lock()
            .unwrap()
            .as_mut()
            .unwrap()
            .write_all(message.data())
            .unwrap();
    }

    pub fn close(&self) {
        let connection = self.connection.lock().unwrap().take();
        connection
            .unwrap()
            .shutdown(std::net::Shutdown::Both)
            .unwrap();
    }
}

fn serve(mut socket: UnixStream, state: &Mutex<State>) -> Option<()> {
    let greeting = read_line(&mut socket)?;
    assert!(greeting.starts_with("\0AUTH EXTERNAL "), "{greeting:?}");
    if state.lock().unwrap().rejects {
        return socket.write_all(b"REJECTED EXTERNAL\r\n").ok();
    }
    socket
        .write_all(b"OK 12345678901234567890123456789012\r\n")
        .ok()?;
    assert_eq!(read_line(&mut socket)?, "BEGIN\r\n");
    while let Some(call) = read_message(&mut socket) {
        let member = call.header().member().unwrap().as_str().to_owned();
        let state = state.lock().unwrap().clone();
        if member != state.hangs {
            socket
                .write_all(answer(&call, &member, &state).data())
                .ok()?;
        }
    }
    Some(())
}

fn answer(call: &Message, member: &str, state: &State) -> Message {
    let reply = Message::method_return(&call.header());
    match member {
        "Hello" => reply.build(&":1.4"),
        "GetManagedObjects" => reply.build(&objects(state)),
        _ => reply.build(&()),
    }
    .unwrap()
}

/// bluetoothd as a client of a real bus: it owns `org.bluez` and answers calls until the bus ends.
pub fn bluetoothd(path: &Path, state: Arc<Mutex<State>>) -> UnixStream {
    let mut socket = UnixStream::connect(path).unwrap();
    let user = rustix::process::geteuid().as_raw().to_string();
    let hex: String = user.bytes().map(|byte| format!("{byte:02x}")).collect();
    socket
        .write_all(format!("\0AUTH EXTERNAL {hex}\r\n").as_bytes())
        .unwrap();
    assert!(read_line(&mut socket).unwrap().starts_with("OK "));
    socket.write_all(b"BEGIN\r\n").unwrap();
    let call = |member: &'static str| {
        Message::method_call("/org/freedesktop/DBus", member)
            .destination("org.freedesktop.DBus")
            .interface("org.freedesktop.DBus")
    };
    socket
        .write_all(call("Hello").build(&()).unwrap().data())
        .unwrap();
    let request = call("RequestName").build(&("org.bluez", 0_u32)).unwrap();
    socket.write_all(request.data()).unwrap();
    // The name is there when the bus answers the second call.
    let serial = request.primary_header().serial_num();
    while read_message(&mut socket).unwrap().header().reply_serial() != Some(serial) {}
    let mut served = socket.try_clone().unwrap();
    thread::spawn(move || {
        while let Some(message) = read_message(&mut served) {
            if message.message_type() == Type::MethodCall {
                let reply = Message::method_return(&message.header())
                    .build(&objects(&state.lock().unwrap()));
                let _ = served.write_all(reply.unwrap().data());
            }
        }
    });
    socket
}
