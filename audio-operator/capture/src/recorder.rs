//! What the server needs of PipeWire.

use crate::failure::{Failure, Reason};
use crate::graph::{Direction, Found};
use crate::samples::Writer;

/// Records from the graph of a node. The server has [`PipeWire`](crate::pipewire::PipeWire), and
/// its tests have a stand-in.
pub trait Recorder: Send + Sync + 'static {
    /// Finds a node, and records it when `job` takes what it found. It returns at the end of the
    /// recording, so it runs in a thread of its own.
    fn run(&self, job: Job) -> Result<(), Fault>;
}

/// One recording.
pub struct Job {
    /// The `node.name` to find.
    pub node: String,
    /// Which of the nodes with this name.
    pub direction: Direction,
    /// Gets what was found, and says whether to record it.
    pub takes: Box<dyn FnOnce(Found) -> Option<Recording> + Send>,
}

/// What a job that goes on needs.
pub struct Recording {
    /// The `node.name` of the stream.
    pub stream: String,
    /// Runs when the stream has its link to the node, before the first sample.
    pub linked: Box<dyn FnOnce() + Send>,
    /// Gets the samples: 16 bits, little endian, one of each channel after the other.
    pub samples: Writer,
}

/// Why a recording ended too early, for a person.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Fault {
    /// PipeWire didn't answer, or went away.
    Unavailable(String),
    /// The graph has no such node.
    NoSuchNode(String),
    /// The stream got no link to the node.
    WrongTarget(String),
}

impl From<Fault> for Failure {
    fn from(fault: Fault) -> Self {
        match fault {
            Fault::Unavailable(why) => Failure::new(Reason::PipeWireUnavailable, why),
            Fault::NoSuchNode(why) => Failure::new(Reason::NoSuchNode, why),
            Fault::WrongTarget(why) => Failure::new(Reason::WrongTarget, why),
        }
    }
}

impl Fault {
    /// What happened.
    pub fn message(&self) -> &str {
        let (Fault::Unavailable(why) | Fault::NoSuchNode(why) | Fault::WrongTarget(why)) = self;
        why
    }
}
