// A broker for one client, so a headless run folds the moments a cluster
// would deliver.
//
// The browser reads its level off an MQTT topic through `media-screen`,
// and nothing else in the tree stands in for that. The client's own path
// is the thing under test, so the test opens a socket and answers the
// packets rather than reaching inside the crate: connect, subscribe, and
// the publishes that carry the level.

use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use rustix::event::{PollFd, PollFlags, poll};

use super::CAP;

/// A broker on loopback, and the address the client connects to, as the
/// `mqtt://` URL of a plaintext broker.
pub struct Broker {
    pub address: String,
    worker: Option<JoinHandle<()>>,
}

impl Drop for Broker {
    fn drop(&mut self) {
        if let Some(worker) = self.worker.take() {
            let _ = worker.join();
        }
    }
}

/// Publish one message when the browser subscribes.
pub fn publishing(topic: &str, payload: &str) -> Broker {
    publishing_in_turn(topic, &[(0, payload)])
}

/// Publish these messages after the browser subscribes. Each one comes with
/// the seconds to wait before it.
pub fn publishing_in_turn(topic: &str, payloads: &[(u64, &str)]) -> Broker {
    let listener = TcpListener::bind("127.0.0.1:0").expect("a port on loopback");
    listener.set_nonblocking(true).unwrap();
    let address = format!(
        "mqtt://{}",
        listener.local_addr().expect("the port the kernel gave")
    );
    let messages: Vec<_> = payloads
        .iter()
        .map(|(wait, payload)| (Duration::from_secs(*wait), publish(topic, payload)))
        .collect();
    let worker = thread::spawn(move || {
        let mut ready = [PollFd::new(&listener, PollFlags::IN)];
        if poll(&mut ready, Some(&CAP.try_into().unwrap())).unwrap() == 0 {
            return;
        }
        let (mut stream, _) = listener.accept().unwrap();
        stream.set_nonblocking(false).unwrap();
        stream.set_read_timeout(Some(CAP)).unwrap();
        stream.set_write_timeout(Some(CAP)).unwrap();
        while let Some((kind, body)) = packet(&mut stream) {
            let reply = match kind {
                CONNECT => vec![0x20, 0x02, 0x00, 0x00],
                SUBSCRIBE => {
                    let mut reply = suback(&body);
                    for (wait, message) in &messages {
                        if !wait.is_zero() {
                            if stream.write_all(&std::mem::take(&mut reply)).is_err() {
                                return;
                            }
                            thread::sleep(*wait);
                        }
                        reply.extend(message);
                    }
                    reply
                }
                PINGREQ => vec![0xD0, 0x00],
                DISCONNECT => return,
                _ => continue,
            };
            if stream.write_all(&reply).is_err() {
                return;
            }
        }
    });

    Broker {
        address,
        worker: Some(worker),
    }
}

// The MQTT packet types this broker answers.
const CONNECT: u8 = 1;
const SUBSCRIBE: u8 = 8;
const PINGREQ: u8 = 12;
const DISCONNECT: u8 = 14;

// One packet off the socket: its type, and its body. A packet's length is a
// run of bytes that each carry seven bits of it.
fn packet(stream: &mut TcpStream) -> Option<(u8, Vec<u8>)> {
    let mut header = [0u8; 1];
    stream.read_exact(&mut header).ok()?;

    let mut length = 0usize;
    let mut shift = 0;
    loop {
        let mut byte = [0u8; 1];
        stream.read_exact(&mut byte).ok()?;
        length += usize::from(byte[0] & 0x7F) << shift;
        if byte[0] & 0x80 == 0 {
            break;
        }
        shift += 7;
    }

    let mut body = vec![0u8; length];
    stream.read_exact(&mut body).ok()?;
    Some((header[0] >> 4, body))
}

// The answer to a subscribe: the packet identifier the client sent, and one
// granted quality of service for each filter it asked for.
fn suback(body: &[u8]) -> Vec<u8> {
    let mut granted = Vec::new();
    let mut at = 2;
    while at + 2 <= body.len() {
        let length = usize::from(u16::from_be_bytes([body[at], body[at + 1]]));
        at += 2 + length + 1;
        granted.push(0x00);
    }

    let mut packet = vec![0x90, (2 + granted.len()) as u8, body[0], body[1]];
    packet.extend(granted);
    packet
}

// One message on a topic, at the least quality of service and not retained.
// The client reads a message the broker did not retain as a press, which is
// what brings the row up.
fn publish(topic: &str, payload: &str) -> Vec<u8> {
    let mut body = (topic.len() as u16).to_be_bytes().to_vec();
    body.extend(topic.as_bytes());
    body.extend(payload.as_bytes());

    let mut packet = vec![0x30];
    let mut length = body.len();
    loop {
        let mut byte = (length % 128) as u8;
        length /= 128;
        if length > 0 {
            byte |= 0x80;
        }
        packet.push(byte);
        if length == 0 {
            break;
        }
    }
    packet.extend(body);
    packet
}
