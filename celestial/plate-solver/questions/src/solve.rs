//! `POST /solve`: where a list of stars points.

use serde::{Deserialize, Serialize, Serializer};

use crate::stars::Star;

#[derive(Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Question {
    /// The size of the frame that the stars are from, in pixels.
    pub width: usize,
    pub height: usize,
    /// The stars, in any order.
    pub stars: Vec<Star>,
    /// The expected center of the frame, ICRS.
    pub ra_degrees: f64,
    pub dec_degrees: f64,
    /// How far from there the center can be.
    pub radius_degrees: f64,
    /// The range of the plate scale, in arcseconds per pixel.
    pub scale_low: f64,
    pub scale_high: f64,
    /// When the frame was exposed, RFC 3339. The solver moves each star of
    /// the catalog to where it was then.
    pub time: String,
}

/// The JSON has a field `solved`, and beside it the fields of the variant.
#[derive(Debug, Clone, PartialEq)]
pub enum Answer {
    Solved(Solution),
    Unsolved(Unsolved),
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Unsolved {
    /// Why the stars have no solution.
    pub reason: String,
    /// Whether the time ran out before the search ended, so the frame can
    /// still be somewhere in the radius.
    pub limit_reached: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Solution {
    /// The center of the frame, ICRS.
    pub ra_degrees: f64,
    pub dec_degrees: f64,
    /// The plate scale, in arcseconds per pixel.
    pub scale: f64,
    /// The direction of the frame's y axis on the sky, from 0 up to 360: 0
    /// is north, and 90 is east. It is astrometry.net's orientation.
    pub rotation_degrees: f64,
    pub parity: Parity,
    /// How many stars of the list the solution places on a star of the
    /// catalog.
    pub matched: usize,
    /// The natural logarithm of how much better a real match explains the
    /// stars than chance does. The least that `celestial-solver` accepts is
    /// 20.7, or a billion to one.
    pub log_odds: f64,
}

/// Which way around the frame shows the sky, by the names of
/// astrometry.net. The x axis is along a row of the file, and the y axis
/// goes from the first row to the last.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Parity {
    /// With the y axis up, the frame shows the sky as the eye does: east is
    /// 90 degrees to the left of north.
    Positive,
    /// With the y axis up, the frame is a mirror image of the sky.
    Negative,
}

impl Serialize for Answer {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        #[derive(Serialize)]
        struct Fields<'a, T> {
            solved: bool,
            #[serde(flatten)]
            fields: &'a T,
        }
        match self {
            Self::Solved(fields) => Fields {
                solved: true,
                fields,
            }
            .serialize(serializer),
            Self::Unsolved(fields) => Fields {
                solved: false,
                fields,
            }
            .serialize(serializer),
        }
    }
}

#[cfg(feature = "client")]
impl Answer {
    /// Reads the JSON of an answer. The field `solved` says which fields
    /// have to be there, and any others count for nothing. So an unsolved
    /// answer never has a position.
    pub fn read(text: &[u8]) -> Result<Self, serde_json::Error> {
        #[derive(Deserialize)]
        struct Outcome {
            solved: bool,
        }
        let Outcome { solved } = serde_json::from_slice(text)?;
        if solved {
            serde_json::from_slice(text).map(Self::Solved)
        } else {
            serde_json::from_slice(text).map(Self::Unsolved)
        }
    }
}
