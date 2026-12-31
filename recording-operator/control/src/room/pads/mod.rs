//! The pads of a MIDI keyboard that do what keys of the page do. The listener reads them with
//! the notes, and a hit goes into the queue of the keys. So every rule for a key holds for a
//! pad.
//!
//! A pad can start and end a session. So a hit counts once and at once, or never: a line of
//! the listener can come late, twice, or after another connection.

mod lost;
mod past;
mod reader;
#[cfg(test)]
mod tests;
mod words;

pub use lost::PadsLost;
pub use past::{PastChannel, PastInstrument, PastSecond};
pub use reader::{PadReader, SETTLED};
pub use words::pad_words;

use std::collections::BTreeMap;

use recording::{Recorder, Studio};

use crate::keys::NAMES;
use crate::recorder::{OnScreen, mapped};
use crate::studio::{HeardPort, current_instruments, heard_ports};

/// Which notes are pads, and which key each of them is.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct PadWiring {
    /// The name that the listener has for the port.
    pub port: String,
    pub channel: i64,
    /// The instruments that the port plays.
    pub plays: Vec<String>,
    pub codes: BTreeMap<i64, u16>,
}

impl PadWiring {
    /// Finds the pads of a Recorder. There are none while no pad can do anything.
    pub fn of(recorder: Option<&Recorder>, from: Option<&Studio>) -> Option<Self> {
        let pads = recorder?.spec.reads_pads()?;
        let current = current_instruments(from?).ok()?;
        let port = port_of(heard_ports(current), &pads.port)?;
        let codes = mapped(pads)
            .iter()
            .filter_map(|pad| Some((pad.note, code_of(&pad.key)?)))
            .collect();
        Some(Self {
            port: port.request,
            channel: pads.channel,
            plays: port.plays.into_iter().map(|(plays, _)| plays).collect(),
            codes,
        })
    }
}

/// Returns the port with the pads. It has to be the only one with its name, and to have a
/// device.
fn port_of(ports: Vec<HeardPort>, name: &str) -> Option<HeardPort> {
    let has_name = |port: &HeardPort| port.plays.iter().any(|(_, called)| called == name);
    let mut named = ports.into_iter().filter(has_name);
    let only = named.next()?;
    (named.next().is_none() && !only.node.is_empty()).then_some(only)
}

/// Returns the code of a key by its name. The digits have one name together, so none of them
/// has a code.
fn code_of(name: &str) -> Option<u16> {
    let mut names = NAMES.iter().filter(|_| name != "digit");
    names
        .find(|(_, known)| *known == name)
        .map(|(code, _)| *code)
}
