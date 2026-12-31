//! What a program may use of a Studio, and why it can't.

mod ports;
mod wiring;

pub use ports::{Device, HeardPort, RequestNames, heard_ports};
pub use wiring::{Fault, WiredChannel, Wiring, select};

use std::fmt;

use recording::{Condition, Conditions, InstrumentStatus, Object, SourceStatus, Studio};

/// The role of a port whose notes play an instrument.
pub const PLAYED_FROM: &str = "PlayedFrom";

/// Why a Studio can't be used now.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Unusable {
    /// The operator says so, or hasn't seen the present spec. The reason is empty then.
    NotReady {
        studio: String,
        reason: String,
        message: String,
    },
    NoEntry {
        studio: String,
        entry: String,
    },
}

impl Unusable {
    /// The reason of the Studio's condition. It's empty while the operator hasn't written one
    /// for the present spec.
    pub fn reason(&self) -> Option<&str> {
        match self {
            Self::NotReady { reason, .. } => Some(reason),
            Self::NoEntry { .. } => None,
        }
    }
}

impl fmt::Display for Unusable {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::NotReady {
                studio,
                reason,
                message,
            } if reason.is_empty() => write!(f, "the Studio {studio:?} isn't ready: {message}"),
            Self::NotReady {
                studio,
                reason,
                message,
            } => write!(f, "the Studio {studio:?} isn't ready: {reason}: {message}"),
            Self::NoEntry { studio, entry } => write!(
                f,
                "the Studio {studio:?} has no entry named {entry:?} in status.sources"
            ),
        }
    }
}

/// Returns the condition of this kind when it's about the present spec.
fn seen<'a>(studio: &'a Studio, kind: &str) -> Result<&'a Condition, Unusable> {
    let refuse = |message| Unusable::NotReady {
        studio: studio.metadata().name.clone(),
        reason: String::new(),
        message,
    };
    let Some(held) = studio.status.conditions.named(kind) else {
        return Err(refuse(format!(
            "studio-operator hasn't written its {kind} condition yet"
        )));
    };
    if held.observed_generation != studio.metadata.generation {
        return Err(refuse(format!(
            "its {kind} condition is for generation {}, and the spec is at generation {}",
            held.observed_generation, studio.metadata.generation
        )));
    }
    Ok(held)
}

/// Returns the status of the entry of `spec.sources` with this name. It can be out of date.
pub fn source_for<'a>(studio: &'a Studio, entry: &str) -> Option<&'a SourceStatus> {
    studio.status.sources.iter().find(|each| each.name == entry)
}

/// Returns the status of the entry of `spec.sources` with this name, when the Studio is ready.
pub fn ready_source<'a>(studio: &'a Studio, entry: &str) -> Result<&'a SourceStatus, Unusable> {
    let ready = seen(studio, "Ready")?;
    if !ready.is_true() {
        return Err(Unusable::NotReady {
            studio: studio.metadata.name.clone(),
            reason: ready.reason.clone(),
            message: ready.message.clone(),
        });
    }
    source_for(studio, entry).ok_or_else(|| Unusable::NoEntry {
        studio: studio.metadata.name.clone(),
        entry: entry.into(),
    })
}

/// Returns the instruments of the status, when they are about the present spec. A missing port
/// leaves the others usable, so it's no reason for an error.
pub fn current_instruments(studio: &Studio) -> Result<&[InstrumentStatus], Unusable> {
    if studio.spec.instruments.is_empty() {
        return Ok(&[]);
    }
    seen(studio, "InstrumentsReady")?;
    Ok(&studio.status.instruments)
}
