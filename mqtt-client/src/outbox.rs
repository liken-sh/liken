//! What waits for the broker, and the rules for what happens to it when a
//! session starts and ends. The outbox opens no socket and reads no clock.
//! [`crate::Client`] puts messages in, and [`crate::Connection`] takes out
//! one request at a time and reports what the broker answered.

use std::collections::{BTreeMap, VecDeque};

use tokio::sync::{OwnedSemaphorePermit, oneshot};
use tokio::time::Instant;

use crate::refused::Refused;
use crate::topic;

/// How many records the client sends before the first of them has its
/// PUBACK. It is under half of the packet identifiers that the connection
/// gives `rumqttc` ([`crate::connection`]), so no identifier is used again
/// while its first record waits.
pub(crate) const WINDOW: usize = 32;

/// How many events and other requests wait while the broker reads nothing.
/// A session that is that far behind is about to end.
const MOST_WAITING: usize = 1024;

/// One request for the connection to send.
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Request {
    Subscribe(Vec<String>),
    Unsubscribe(String),
    Publish {
        topic: String,
        payload: Vec<u8>,
        retained: bool,
        /// Sent at QoS 1, so the broker answers with a PUBACK.
        acknowledged: bool,
    },
}

#[derive(Debug, Default)]
pub(crate) struct Outbox {
    online: bool,
    /// Set by a close: the time at which the connection ends even when
    /// records wait.
    pub closing: Option<Instant>,
    /// The connection is gone, and no later one comes.
    ended: bool,
    /// The records that had no PUBACK when the connection ended.
    lost: usize,
    filters: Vec<String>,
    /// The last value of each topic, which each session gets again.
    states: BTreeMap<String, Vec<u8>>,
    /// Oldest first. The ones that this session has are at the front.
    records: VecDeque<Record>,
    reads: Vec<Read>,
    /// What this session sends beside the records, in the order of the calls.
    waiting: VecDeque<(u64, Waiting)>,
    /// The SUBSCRIBEs and UNSUBSCRIBEs of this session with no answer yet.
    asked: VecDeque<Asked>,
    calls: u64,
}

#[derive(Debug, PartialEq, Eq)]
enum Waiting {
    Subscribe(Vec<String>),
    Event { topic: String, payload: Vec<u8> },
    State(String),
    StartRead(u64),
    EndRead(u64),
}

#[derive(Debug)]
struct Record {
    call: u64,
    topic: String,
    payload: Vec<u8>,
    retained: bool,
    progress: Progress,
    /// Dropping the record drops the sender, and the receipt then fails.
    receipt: oneshot::Sender<()>,
    /// The room in the list, which the next record gets when this one goes.
    _room: OwnedSemaphorePermit,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Progress {
    Waiting,
    /// The connection has it, and the packet identifier is not known yet.
    Taken,
    Sent(u16),
}

/// What a read returns.
type Found = Result<Option<Vec<u8>>, Refused>;

/// One read of a retained message: a SUBSCRIBE, then an UNSUBSCRIBE of the
/// same topic. The broker answers the packets of a connection in their
/// order, so the UNSUBACK comes after every message that the SUBSCRIBE
/// caused.
#[derive(Debug)]
struct Read {
    call: u64,
    topic: String,
    found: Option<Vec<u8>>,
    denied: bool,
    reply: oneshot::Sender<Found>,
}

#[derive(Debug)]
struct Asked {
    packet: Option<u16>,
    what: Question,
}

#[derive(Debug)]
enum Question {
    Filters(Vec<String>),
    StartOfRead(u64),
    EndOfRead(u64),
}

impl Outbox {
    pub fn new(filters: Vec<String>) -> Self {
        Self {
            filters,
            ..Self::default()
        }
    }

    pub fn online(&self) -> bool {
        self.online
    }

    fn open(&self) -> Result<(), Refused> {
        match self.closing.is_some() || self.ended {
            true => Err(Refused::Closed),
            false => Ok(()),
        }
    }

    fn call(&mut self) -> u64 {
        self.calls += 1;
        self.calls
    }

    fn wait(&mut self, what: Waiting) {
        let call = self.call();
        self.waiting.push_back((call, what));
    }

    pub fn event(&mut self, topic: &str, payload: Vec<u8>) -> Result<(), Refused> {
        topic::check(topic, payload.len())?;
        self.open()?;
        if !self.online {
            return Err(Refused::Offline);
        }
        if self.waiting.len() >= MOST_WAITING {
            return Err(Refused::Full);
        }
        self.wait(Waiting::Event {
            topic: topic.to_string(),
            payload,
        });
        Ok(())
    }

    pub fn state(&mut self, topic: &str, payload: Vec<u8>) -> Result<(), Refused> {
        topic::check(topic, payload.len())?;
        self.open()?;
        self.states.insert(topic.to_string(), payload);
        self.send_state(topic);
        Ok(())
    }

    /// Queues the state of a topic, unless it already waits: the value is
    /// read when it goes out.
    fn send_state(&mut self, topic: &str) {
        let waits = self
            .waiting
            .iter()
            .any(|(_, what)| matches!(what, Waiting::State(other) if other == topic));
        if self.online && !waits {
            self.wait(Waiting::State(topic.to_string()));
        }
    }

    /// A state that waits finds no value when its turn comes, and is skipped.
    pub fn forget(&mut self, topic: &str) {
        self.states.remove(topic);
    }

    pub fn record(
        &mut self,
        topic: &str,
        payload: Vec<u8>,
        retained: bool,
        room: OwnedSemaphorePermit,
    ) -> Result<oneshot::Receiver<()>, Refused> {
        topic::check(topic, payload.len())?;
        self.open()?;
        // An older state would take the record's place on the broker at the
        // next connect.
        self.forget(topic);
        let (receipt, delivered) = oneshot::channel();
        let call = self.call();
        self.records.push_back(Record {
            call,
            topic: topic.to_string(),
            payload,
            retained,
            progress: Progress::Waiting,
            receipt,
            _room: room,
        });
        Ok(delivered)
    }

    pub fn subscribe(&mut self, filter: &str) -> Result<(), Refused> {
        topic::check_filter(filter)?;
        self.open()?;
        if self.filters.iter().any(|known| known == filter) {
            return Ok(());
        }
        self.filters.push(filter.to_string());
        if self.online {
            self.wait(Waiting::Subscribe(vec![filter.to_string()]));
        }
        Ok(())
    }

    pub fn read(&mut self, topic: &str) -> Result<oneshot::Receiver<Found>, Refused> {
        topic::check(topic, 0)?;
        self.open()?;
        // The UNSUBSCRIBE of the read would end the client's own
        // subscription to the topic.
        if self.filters.iter().any(|filter| filter == topic) {
            return Err(Refused::Subscribed(topic.to_string()));
        }
        let (reply, answer) = oneshot::channel();
        let call = self.call();
        self.reads.push(Read {
            call,
            topic: topic.to_string(),
            found: None,
            denied: false,
            reply,
        });
        if self.online {
            self.queue_read(call);
        }
        Ok(answer)
    }

    fn queue_read(&mut self, call: u64) {
        self.waiting.push_back((call, Waiting::StartRead(call)));
        self.waiting.push_back((call, Waiting::EndRead(call)));
    }

    /// A session has no state from before it, because the client asks the
    /// broker for a clean one. The subscriptions go out first, then each
    /// state, then the records.
    pub fn session_started(&mut self) {
        self.online = true;
        if !self.filters.is_empty() {
            self.waiting
                .push_back((0, Waiting::Subscribe(self.filters.clone())));
        }
        for topic in self.states.keys() {
            self.waiting.push_back((0, Waiting::State(topic.clone())));
        }
        self.reads.retain(|read| !read.reply.is_closed());
        for call in self.reads.iter().map(|read| read.call).collect::<Vec<_>>() {
            self.queue_read(call);
        }
    }

    /// Drops what belonged to the session. Its events are never sent again.
    pub fn session_ended(&mut self) {
        self.online = false;
        self.waiting.clear();
        self.asked.clear();
        for record in &mut self.records {
            record.progress = Progress::Waiting;
        }
        for read in &mut self.reads {
            read.found = None;
            read.denied = false;
        }
    }

    /// No later session comes. Dropping the records and the reads tells
    /// everyone who waits for one.
    pub fn end(&mut self) {
        self.session_ended();
        self.ended = true;
        self.lost = self.records.len();
        self.records.clear();
        self.reads.clear();
    }

    /// How many records the broker did not acknowledge.
    pub fn undelivered(&self) -> usize {
        self.lost + self.records.len()
    }

    /// Nothing is left that this session, or a later one, has to send.
    pub fn is_empty(&self) -> bool {
        self.records.is_empty() && self.waiting.is_empty()
    }

    /// The next request of this session, in the order of the calls. While
    /// the broker owes the PUBACK of [`WINDOW`] records, the others go ahead
    /// of the next record.
    pub fn next(&mut self) -> Option<Request> {
        if !self.online {
            return None;
        }
        loop {
            let taken = self
                .records
                .iter()
                .take_while(|record| record.progress != Progress::Waiting)
                .count();
            let record = match taken < WINDOW {
                true => self.records.get_mut(taken),
                false => None,
            };
            let first = self.waiting.front().map(|(call, _)| *call);
            if let Some(record) = record
                && first.is_none_or(|first| record.call < first)
            {
                record.progress = Progress::Taken;
                return Some(Request::Publish {
                    topic: record.topic.clone(),
                    payload: record.payload.clone(),
                    retained: record.retained,
                    acknowledged: true,
                });
            }
            let (_, what) = self.waiting.pop_front()?;
            if let Some(request) = self.request(what) {
                return Some(request);
            }
        }
    }

    /// `None` for something that no longer has to go out.
    fn request(&mut self, what: Waiting) -> Option<Request> {
        match what {
            Waiting::Subscribe(filters) => {
                self.ask(Question::Filters(filters.clone()));
                Some(Request::Subscribe(filters))
            }
            Waiting::Event { topic, payload } => Some(Request::Publish {
                topic,
                payload,
                retained: false,
                acknowledged: false,
            }),
            Waiting::State(topic) => {
                // A record of the topic is older than its state, and after an
                // outage the records go out last. So the state waits for the
                // PUBACK, or the older value would be the one that stays.
                if self.records.iter().any(|record| record.topic == topic) {
                    return None;
                }
                let payload = self.states.get(&topic)?.clone();
                Some(Request::Publish {
                    topic,
                    payload,
                    retained: true,
                    acknowledged: false,
                })
            }
            Waiting::StartRead(call) => {
                let topic = self.topic_of_read(call)?;
                self.ask(Question::StartOfRead(call));
                Some(Request::Subscribe(vec![topic]))
            }
            Waiting::EndRead(call) => {
                let topic = self.topic_of_read(call)?;
                self.ask(Question::EndOfRead(call));
                Some(Request::Unsubscribe(topic))
            }
        }
    }

    fn topic_of_read(&self, call: u64) -> Option<String> {
        self.reads
            .iter()
            .find(|read| read.call == call)
            .map(|read| read.topic.clone())
    }

    fn ask(&mut self, what: Question) {
        self.asked.push_back(Asked { packet: None, what });
    }

    /// `rumqttc` gave the oldest record that it has the identifier `packet`.
    pub fn record_sent(&mut self, packet: u16) {
        if let Some(record) = self
            .records
            .iter_mut()
            .find(|record| record.progress == Progress::Taken)
        {
            record.progress = Progress::Sent(packet);
        }
    }

    /// `rumqttc` gave the oldest SUBSCRIBE or UNSUBSCRIBE that it has the
    /// identifier `packet`.
    pub fn question_sent(&mut self, packet: u16) {
        if let Some(asked) = self.asked.iter_mut().find(|asked| asked.packet.is_none()) {
            asked.packet = Some(packet);
        }
    }

    /// A PUBACK arrived.
    pub fn acknowledged(&mut self, packet: u16) {
        let Some(at) = self
            .records
            .iter()
            .position(|record| record.progress == Progress::Sent(packet))
        else {
            return;
        };
        let record = self
            .records
            .remove(at)
            .expect("the position is in the list");
        // Nobody has to hold the receipt.
        let _ = record.receipt.send(());
        if self.states.contains_key(&record.topic) {
            self.send_state(&record.topic);
        }
    }

    /// A SUBACK or an UNSUBACK arrived, with whether the broker refused each
    /// filter. Returns the filters of the client's own that it refused.
    pub fn answered(&mut self, packet: u16, refused: &[bool]) -> Vec<String> {
        let Some(at) = self
            .asked
            .iter()
            .position(|asked| asked.packet == Some(packet))
        else {
            return Vec::new();
        };
        match self
            .asked
            .remove(at)
            .expect("the position is in the list")
            .what
        {
            Question::Filters(filters) => filters
                .into_iter()
                .zip(refused)
                .filter_map(|(filter, refused)| refused.then_some(filter))
                .collect(),
            Question::StartOfRead(call) => {
                let denied = refused.contains(&true);
                if let Some(read) = self.reads.iter_mut().find(|read| read.call == call) {
                    read.denied = denied;
                }
                Vec::new()
            }
            Question::EndOfRead(call) => {
                if let Some(at) = self.reads.iter().position(|read| read.call == call) {
                    let read = self.reads.remove(at);
                    // The caller can have stopped waiting.
                    let _ = read.reply.send(match read.denied {
                        true => Err(Refused::Denied(read.topic)),
                        // An empty retained message is a cleared topic.
                        false => Ok(read.found.filter(|found| !found.is_empty())),
                    });
                }
                Vec::new()
            }
        }
    }

    /// Whether a message goes to the program. One that arrived only because
    /// of a read goes to the read alone. The last one before the end of the
    /// read counts, because a live message can follow the retained one.
    pub fn delivers(&mut self, topic: &str, payload: &[u8]) -> bool {
        let Some(read) = self.reads.iter_mut().find(|read| read.topic == topic) else {
            return true;
        };
        read.found = Some(payload.to_vec());
        self.filters
            .iter()
            .any(|filter| topic::matches(topic, filter))
    }
}

#[cfg(test)]
mod tests;
