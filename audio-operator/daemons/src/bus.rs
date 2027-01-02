//! One connection to the Bluetooth media bus, which never waits.
//!
//! The caller polls `socket`, and `receive` handles what arrived. So a bus that accepts the
//! connection and then says nothing can't keep the first process of a container from its child.

use std::io::{self, ErrorKind, Read, Write};
use std::num::NonZeroU32;
use std::os::fd::{AsFd, BorrowedFd};
use std::os::unix::net::UnixStream;
use std::path::Path;

use zbus::Message;
use zbus::connection::handshake::{AuthMechanism, Command};
use zbus::message::{Builder, PrimaryHeader, Type};

use crate::bluez::{self, News, OBJECT_MANAGER, Profiles, SERVICE};

const BUS: &str = "org.freedesktop.DBus";
const BUS_PATH: &str = "/org/freedesktop/DBus";

/// The bytes that say where a message ends. No message is shorter.
const SHORTEST_MESSAGE: usize = 16;

/// What the bus said.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Event {
    /// The connection has its name and all of its match rules.
    Ready,
    News(News),
    /// The answer to `read_profiles`.
    Profiles(Profiles),
}

enum State {
    /// The bus hasn't accepted this user yet. These calls wait for it.
    Greeting(Vec<Message>),
    /// This many calls have no answer yet.
    Subscribing(usize),
    Ready,
}

pub struct Bus {
    socket: UnixStream,
    received: Vec<u8>,
    state: State,
    /// The call of GetManagedObjects that has no answer yet.
    read: Option<NonZeroU32>,
}

impl Bus {
    /// Connects to the bus at `address`, and asks for the signals of each match rule.
    ///
    /// bluetooth-operator gives a claim the address in the form `unix:path=`.
    pub fn open(address: &str, rules: &[String]) -> zbus::Result<Bus> {
        let Some(path) = address.strip_prefix("unix:path=") else {
            return Err(zbus::Error::Address(
                "DBUS_SYSTEM_BUS_ADDRESS must name the media bus with unix:path=".into(),
            ));
        };
        let mut calls = vec![call(BUS, BUS_PATH, BUS, "Hello").build(&())?];
        for rule in rules {
            calls.push(call(BUS, BUS_PATH, BUS, "AddMatch").build(rule)?);
        }
        let mut socket = crate::socket::open(Path::new(path))?;
        // The bus compares this user with the one that the kernel reports for the socket.
        let user = rustix::process::geteuid().as_raw().to_string().into_bytes();
        let greeting = Command::Auth(Some(AuthMechanism::External), Some(user));
        socket.write_all(format!("\0{greeting}\r\n").as_bytes())?;
        Ok(Bus {
            socket,
            received: Vec::new(),
            state: State::Greeting(calls),
            read: None,
        })
    }

    pub fn socket(&self) -> BorrowedFd<'_> {
        self.socket.as_fd()
    }

    /// Asks bluetoothd for the profiles of its adapters. The answer arrives as an event.
    pub fn read_profiles(&mut self) -> zbus::Result<()> {
        let objects = call(SERVICE, "/", OBJECT_MANAGER, "GetManagedObjects").build(&())?;
        self.read = Some(objects.primary_header().serial_num());
        self.send(&objects)
    }

    /// Reads everything that has arrived. A closed connection is an error, and then the events
    /// before it don't count either.
    pub fn receive(&mut self) -> zbus::Result<Vec<Event>> {
        self.fill()?;
        let mut events = Vec::new();
        if matches!(self.state, State::Greeting(_)) {
            self.greet()?;
        }
        if !matches!(self.state, State::Greeting(_)) {
            while let Some(message) = self.next_message()? {
                events.extend(self.handle(&message)?);
            }
        }
        Ok(events)
    }

    fn fill(&mut self) -> io::Result<()> {
        let mut buffer = [0; 4096];
        loop {
            match self.socket.read(&mut buffer) {
                Ok(0) => {
                    return Err(io::Error::new(
                        ErrorKind::UnexpectedEof,
                        "the bus closed the connection",
                    ));
                }
                Ok(count) => self.received.extend_from_slice(&buffer[..count]),
                Err(error) if error.kind() == ErrorKind::Interrupted => {}
                Err(error) if error.kind() == ErrorKind::WouldBlock => return Ok(()),
                Err(error) => return Err(error),
            }
        }
    }

    /// Reads the one line with which the bus accepts or refuses this user, and then sends the
    /// calls that waited for it.
    fn greet(&mut self) -> zbus::Result<()> {
        let Some(end) = self.received.iter().position(|byte| *byte == b'\n') else {
            return Ok(());
        };
        let line: Vec<u8> = self.received.drain(..=end).collect();
        let answer = String::from_utf8_lossy(&line);
        if !matches!(answer.parse()?, Command::Ok(_)) {
            return Err(zbus::Error::Handshake(format!(
                "the bus answered {}",
                answer.trim_end()
            )));
        }
        self.socket
            .write_all(format!("{}\r\n", Command::Begin).as_bytes())?;
        if let State::Greeting(calls) = std::mem::replace(&mut self.state, State::Ready) {
            self.state = State::Subscribing(calls.len());
            for call in &calls {
                self.send(call)?;
            }
        }
        Ok(())
    }

    fn next_message(&mut self) -> zbus::Result<Option<Message>> {
        if self.received.len() < SHORTEST_MESSAGE {
            return Ok(None);
        }
        let (_, length) = PrimaryHeader::parse_with_len(&self.received)?;
        if self.received.len() < length {
            return Ok(None);
        }
        let bytes = self.received.drain(..length).collect();
        Message::from_parts(bytes, &mut Vec::new()).map(Some)
    }

    fn handle(&mut self, message: &Message) -> zbus::Result<Option<Event>> {
        match message.message_type() {
            Type::Signal => return Ok(bluez::said(message).map(Event::News)),
            Type::MethodCall => return Ok(None),
            Type::MethodReturn => {}
            Type::Error => {
                let header = message.header();
                let name = header.error_name().map_or("an error", |name| name.as_str());
                return Err(zbus::Error::Failure(format!("the bus answered {name}")));
            }
        }
        match self.state {
            State::Subscribing(1) => {
                self.state = State::Ready;
                Ok(Some(Event::Ready))
            }
            State::Subscribing(left) => {
                self.state = State::Subscribing(left - 1);
                Ok(None)
            }
            _ if self.read.is_some() && message.header().reply_serial() == self.read => {
                self.read = None;
                bluez::profiles(&message.body()).map(|profiles| Some(Event::Profiles(profiles)))
            }
            _ => Ok(None),
        }
    }

    fn send(&mut self, message: &Message) -> zbus::Result<()> {
        self.socket.write_all(message.data())?;
        Ok(())
    }
}

fn call<'m>(service: &'m str, path: &'m str, interface: &'m str, member: &'m str) -> Builder<'m> {
    Message::method_call(path, member)
        .destination(service)
        .interface(interface)
}
