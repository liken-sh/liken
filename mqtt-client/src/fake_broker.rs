//! A broker for tests, in the test's own process. The test decides when the
//! broker answers a connection, when it acknowledges a record, and when it
//! goes away. Every call blocks, for at most five seconds, so run the
//! connection of the client on a thread ([`crate::Connection::run_blocking`])
//! and not on the runtime of the test.

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::mpsc;
use std::time::Duration;

use bytes::BytesMut;
use rumqttc::mqttbytes::{Error, QoS, v4};

const LIMIT: Duration = Duration::from_secs(5);

/// Accepts connections on a port of 127.0.0.1. A client that dials while the
/// test has no [`Session`] with it waits for its CONNACK, so it is offline.
#[derive(Debug)]
pub struct FakeBroker {
    at: SocketAddr,
    connections: mpsc::Receiver<TcpStream>,
}

impl Default for FakeBroker {
    fn default() -> Self {
        Self::new()
    }
}

impl FakeBroker {
    pub fn new() -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").expect("binding the broker to a port");
        let at = listener.local_addr().expect("reading the broker's port");
        let (sender, connections) = mpsc::channel();
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let stream = stream.expect("accepting a client");
                if sender.send(stream).is_err() {
                    return;
                }
            }
        });
        Self { at, connections }
    }

    /// The URL for [`crate::Options::new`].
    pub fn address(&self) -> String {
        format!("mqtt://{}", self.at)
    }

    /// The next connection, before anything was read from it.
    pub fn connection(&self) -> TcpStream {
        let stream = self
            .connections
            .recv_timeout(LIMIT)
            .expect("no client connected");
        stream
            .set_read_timeout(Some(LIMIT))
            .expect("setting the limit of a read");
        stream
            .set_write_timeout(Some(LIMIT))
            .expect("setting the limit of a write");
        stream
    }

    /// Waits for a client, reads its CONNECT, and answers it.
    pub fn accept(&self) -> Session {
        Session::over(self.connection())
    }
}

/// A connection that is open. Dropping it is an outage of the broker.
pub struct Session {
    stream: Box<dyn Stream>,
    unread: BytesMut,
    connect: v4::Connect,
    refused: Vec<String>,
}

trait Stream: Read + Write + Send {}
impl<T: Read + Write + Send> Stream for T {}

/// What the client sent. The broker answers a SUBSCRIBE, an UNSUBSCRIBE, and
/// a PINGREQ by itself.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Sent {
    Subscribe(Vec<String>),
    Unsubscribe(Vec<String>),
    Publish(Publish),
    Disconnect,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Publish {
    pub topic: String,
    pub payload: Vec<u8>,
    pub retained: bool,
    /// The packet identifier of a record, for [`Session::acknowledge`]. An
    /// event and a state have none.
    pub packet: Option<u16>,
}

impl Session {
    /// Answers the CONNECT on a stream that the test made, such as one with
    /// TLS.
    pub fn over(stream: impl Read + Write + Send + 'static) -> Self {
        let mut session = Self {
            stream: Box::new(stream),
            unread: BytesMut::new(),
            connect: v4::Connect::new(""),
            refused: Vec::new(),
        };
        match session.read() {
            Some(v4::Packet::Connect(connect)) => session.connect = connect,
            other => panic!("the client sent {other:?}, want a CONNECT"),
        }
        session.write(v4::Packet::ConnAck(v4::ConnAck::new(
            v4::ConnectReturnCode::Success,
            false,
        )));
        session
    }

    pub fn client_id(&self) -> &str {
        &self.connect.client_id
    }

    /// The topic and the payload of the client's Last Will.
    pub fn will(&self) -> Option<(String, Vec<u8>)> {
        self.connect
            .last_will
            .as_ref()
            .map(|will| (will.topic.clone(), will.message.to_vec()))
    }

    /// Refuses each later SUBSCRIBE to this filter.
    pub fn refuse(&mut self, filter: &str) {
        self.refused.push(filter.to_string());
    }

    /// The next thing that the client sent, and `None` when it closed the
    /// connection. It acknowledges no record.
    pub fn sent(&mut self) -> Option<Sent> {
        loop {
            match self.read()? {
                v4::Packet::PingReq => self.write(v4::Packet::PingResp),
                v4::Packet::Disconnect => return Some(Sent::Disconnect),
                v4::Packet::Subscribe(subscribe) => {
                    let filters: Vec<String> = subscribe
                        .filters
                        .into_iter()
                        .map(|filter| filter.path)
                        .collect();
                    let answers = filters
                        .iter()
                        .map(|filter| match self.refused.contains(filter) {
                            true => v4::SubscribeReasonCode::Failure,
                            false => v4::SubscribeReasonCode::Success(QoS::AtMostOnce),
                        })
                        .collect();
                    self.write(v4::Packet::SubAck(v4::SubAck::new(subscribe.pkid, answers)));
                    return Some(Sent::Subscribe(filters));
                }
                v4::Packet::Unsubscribe(unsubscribe) => {
                    self.write(v4::Packet::UnsubAck(v4::UnsubAck::new(unsubscribe.pkid)));
                    return Some(Sent::Unsubscribe(unsubscribe.topics));
                }
                v4::Packet::Publish(publish) => {
                    return Some(Sent::Publish(Publish {
                        topic: publish.topic,
                        payload: publish.payload.to_vec(),
                        retained: publish.retain,
                        packet: (publish.qos != QoS::AtMostOnce).then_some(publish.pkid),
                    }));
                }
                other => panic!("the client sent {other:?}, which a client does not send"),
            }
        }
    }

    /// The next message, which the broker acknowledges when it is a record.
    /// It passes over subscriptions, and is `None` when the client closed
    /// the connection.
    pub fn next_message(&mut self) -> Option<Publish> {
        loop {
            match self.sent()? {
                Sent::Publish(publish) => {
                    if let Some(packet) = publish.packet {
                        self.acknowledge(packet);
                    }
                    return Some(publish);
                }
                Sent::Subscribe(_) | Sent::Unsubscribe(_) => {}
                Sent::Disconnect => return None,
            }
        }
    }

    pub fn acknowledge(&mut self, packet: u16) {
        self.write(v4::Packet::PubAck(v4::PubAck::new(packet)));
    }

    /// Sends the client a message.
    pub fn publish(&mut self, topic: &str, payload: impl Into<Vec<u8>>, retained: bool) {
        let mut publish = v4::Publish::new(topic, QoS::AtMostOnce, payload);
        publish.retain = retained;
        self.write(v4::Packet::Publish(publish));
    }

    /// Sends the client any packet, for a case that the other calls do not
    /// have.
    pub(crate) fn write(&mut self, packet: v4::Packet) {
        let mut bytes = BytesMut::new();
        packet
            .write(&mut bytes, usize::MAX)
            .expect("encoding a packet");
        // The client can be gone, and the next read says so.
        let _ = self.stream.write_all(&bytes);
        let _ = self.stream.flush();
    }

    pub(crate) fn read(&mut self) -> Option<v4::Packet> {
        loop {
            match v4::Packet::read(&mut self.unread, usize::MAX) {
                Ok(packet) => return Some(packet),
                Err(Error::InsufficientBytes(_)) => {}
                Err(error) => panic!("the client sent no MQTT packet: {error}"),
            }
            let mut chunk = [0_u8; 4096];
            match self.stream.read(&mut chunk) {
                Ok(0) => return None,
                Ok(read) => self.unread.extend_from_slice(&chunk[..read]),
                Err(error) if error.kind() == std::io::ErrorKind::WouldBlock => {
                    panic!("the client sent nothing for {LIMIT:?}")
                }
                Err(_) => return None,
            }
        }
    }
}
