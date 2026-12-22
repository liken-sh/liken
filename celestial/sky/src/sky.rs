//! The questions and their answers.

use std::fmt;

use celestial_coords::errors::CoordError;
use celestial_core::errors::AstroError;
use celestial_time::TimeError;
use serde::Serialize;
use serde_json::Value;

use crate::bodies::{self, Body};
use crate::instant::{Instant, format};
use crate::night::{self, Under};
use crate::observer::{Observer, Place, rounded};
use crate::orientation::Orientation;
use crate::question::Fields;
use crate::rise;
use crate::track::Track;

/// Why a question has no answer.
#[derive(Debug, PartialEq)]
pub enum Failure {
    /// The question is wrong. The text names the field and its value.
    Refused(String),
    /// No question has this name.
    Unknown,
    /// The calculation failed, which is a fault in this program.
    Internal(String),
}

impl fmt::Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        match self {
            Self::Refused(why) | Self::Internal(why) => f.write_str(why),
            Self::Unknown => {
                let names = QUESTIONS.map(|name| format!("/{name}")).join(", ");
                write!(f, "there is no such question, only {names}")
            }
        }
    }
}

/// An error of the crates is a fault in this program, because the reader of
/// a question refuses every value that the crates refuse.
macro_rules! internal {
    ($($error:ty),*) => {$(
        impl From<$error> for Failure {
            fn from(error: $error) -> Self {
                Self::Internal(error.to_string())
            }
        }
    )*};
}
internal!(CoordError, AstroError, TimeError, serde_json::Error);

/// Every question.
pub const QUESTIONS: [&str; 4] = ["position", "rise", "night", "body"];

/// Every answer has these two.
#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Basis {
    /// Always false. No question has the pressure and the temperature that
    /// the refraction depends on.
    refraction_included: bool,
    earth_orientation_expired: bool,
}

#[derive(Serialize)]
struct Position {
    #[serde(flatten)]
    place: Place,
    #[serde(flatten)]
    basis: Basis,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct BodyPlace {
    #[serde(flatten)]
    place: Place,
    distance_au: f64,
}

#[derive(Serialize)]
struct BodyPosition {
    #[serde(flatten)]
    body: BodyPlace,
    #[serde(flatten)]
    basis: Basis,
}

#[derive(Serialize)]
struct Rise {
    targets: Vec<Target>,
    #[serde(flatten)]
    basis: Basis,
}

#[derive(Serialize)]
struct Target {
    above: bool,
    rises: Option<String>,
    sets: Option<String>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Night {
    noon_before: String,
    midnight: String,
    noon_after: String,
    start: String,
    end: String,
    sun: Sun,
    moon: Moon,
    #[serde(flatten)]
    basis: Basis,
}

#[derive(Serialize)]
struct Sun {
    #[serde(flatten)]
    now: BodyPlace,
    lowest: Lowest,
    horizon: Limit,
    civil: Limit,
    nautical: Limit,
    astronomical: Limit,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Lowest {
    time: String,
    altitude_degrees: f64,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Limit {
    below_at_midnight: bool,
    sets: Option<String>,
    rises: Option<String>,
}

impl From<Under> for Limit {
    fn from(under: Under) -> Self {
        Self {
            below_at_midnight: under.at_midnight,
            sets: under.sets.map(format),
            rises: under.rises.map(format),
        }
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Moon {
    #[serde(flatten)]
    now: BodyPlace,
    illuminated_fraction: f64,
    waxing: bool,
    above_at_start: bool,
    rises: Option<String>,
    sets: Option<String>,
}

pub struct Sky {
    earth: Orientation,
}

impl Sky {
    pub fn new(earth: Orientation) -> Self {
        Self { earth }
    }

    /// Answers the question of that name.
    pub fn ask(&self, name: &str, question: &[u8]) -> Result<Value, Failure> {
        let answer = match name {
            "position" => Self::position,
            "rise" => Self::rise,
            "night" => Self::night,
            "body" => Self::body,
            _ => return Err(Failure::Unknown),
        };
        answer(self, Fields::read(question)?)
    }

    /// The basis of an answer whose latest moment is `last`.
    fn basis(&self, last: Instant) -> Basis {
        Basis {
            refraction_included: false,
            earth_orientation_expired: self.earth.expired(last),
        }
    }

    fn position(&self, mut question: Fields) -> Result<Value, Failure> {
        let (time, site) = (question.time()?, question.site()?);
        let position = question.position()?;
        question.end()?;
        let observer = Observer::new(&site, time, &self.earth)?;
        Ok(serde_json::to_value(Position {
            place: observer.place(&observer.apparent(&position)?)?,
            basis: self.basis(time),
        })?)
    }

    fn body(&self, mut question: Fields) -> Result<Value, Failure> {
        let (time, site) = (question.time()?, question.site()?);
        let body = question.body()?;
        question.end()?;
        Ok(serde_json::to_value(BodyPosition {
            body: place(body, &Observer::new(&site, time, &self.earth)?)?,
            basis: self.basis(time),
        })?)
    }

    fn rise(&self, mut question: Fields) -> Result<Value, Failure> {
        let (time, site) = (question.time()?, question.site()?);
        let (span, horizon) = (question.span()?, question.horizon()?);
        let positions = question.positions()?;
        question.end()?;
        let (from, to) = (time.seconds, time.seconds + span);
        let passages = rise::passages(&positions, &site, &horizon, (from, to), &self.earth)?;
        let target = |passage: crate::crossing::Passage| Target {
            above: passage.above,
            rises: passage.rises.map(format),
            sets: passage.sets.map(format),
        };
        Ok(serde_json::to_value(Rise {
            targets: passages.into_iter().map(target).collect(),
            basis: self.basis(Instant::from_seconds(to)),
        })?)
    }

    fn night(&self, mut question: Fields) -> Result<Value, Failure> {
        let (time, site) = (question.time()?, question.site()?);
        question.end()?;
        let sun = Track::new(Body::Sun, &site, &self.earth);
        let night = night::night(time.seconds, &sun, &site)?;
        let moon = night::moon(&night, &site, &self.earth)?;
        let observer = Observer::new(&site, time, &self.earth)?;
        let phase = bodies::phase(&observer)?;
        let [horizon, civil, nautical, astronomical] = night.sun.map(Limit::from);
        Ok(serde_json::to_value(Night {
            noon_before: format(night.noon_before),
            midnight: format(night.midnight),
            noon_after: format(night.noon_after),
            start: format(night.start),
            end: format(night.end),
            sun: Sun {
                now: place(Body::Sun, &observer)?,
                lowest: Lowest {
                    time: format(night.lowest),
                    altitude_degrees: rounded(night.lowest_altitude),
                },
                horizon,
                civil,
                nautical,
                astronomical,
            },
            moon: Moon {
                now: place(Body::Moon, &observer)?,
                illuminated_fraction: rounded(phase.illuminated),
                waxing: phase.waxing,
                above_at_start: moon.above,
                rises: moon.rises.map(format),
                sets: moon.sets.map(format),
            },
            basis: self.basis(Instant::from_seconds(night.noon_after)),
        })?)
    }
}

fn place(body: Body, observer: &Observer) -> Result<BodyPlace, Failure> {
    let sighting = bodies::see(body, observer)?;
    Ok(BodyPlace {
        place: observer.place(&sighting.toward)?,
        // Ten decimals of an au are 15 meters.
        distance_au: libm::round(sighting.distance_au * 1e10) / 1e10,
    })
}
