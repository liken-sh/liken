//! Reads a question from JSON. Every error is one line that names the
//! field and its value, such as `positions[3].decDegrees: 95 is not from
//! -90 to 90`, because the caller can put it in a condition as it is.

use std::ops::RangeInclusive;

use celestial_coords::frames::icrs::ICRSPosition;
use celestial_core::location::Location;
use serde_json::{Map, Value};

use crate::bodies::{self, Body};
use crate::horizon::{self, Horizon, Point};
use crate::instant::{self, Instant};
use crate::rise;
use crate::sky::Failure;

/// How many characters of a value a refusal repeats.
const LONGEST_VALUE: usize = 100;

/// The fields of one JSON object that nothing has read yet.
pub struct Fields {
    /// Where the object is in the question, such as `site.`, or empty.
    path: String,
    fields: Map<String, Value>,
}

/// Refuses a value of a field.
fn refused(field: &str, value: &Value, requirement: impl std::fmt::Display) -> Failure {
    // A list or an object is long and has names of its own.
    let value = match value {
        Value::Array(_) => "a list".to_string(),
        Value::Object(_) => "an object".to_string(),
        value => short(&value.to_string()),
    };
    Failure::Refused(format!("{}: {value} {requirement}", short(field)))
}

/// The start of a text that a caller sent. A refusal ends up in a log or in
/// a condition, where a value of a megabyte has no place.
pub fn short(text: &str) -> String {
    match text.char_indices().nth(LONGEST_VALUE) {
        Some((end, _)) => format!("{}…", &text[..end]),
        None => text.to_string(),
    }
}

impl Fields {
    pub fn read(question: &[u8]) -> Result<Self, Failure> {
        let value = serde_json::from_slice(question).map_err(|error| {
            // JSON has no NaN and no infinity, so a number that isn't one
            // ends up here, and the text before it has the field's name.
            let mut lines = question.split(|byte| *byte == b'\n');
            let line = lines.nth(error.line().saturating_sub(1));
            let line = String::from_utf8_lossy(line.unwrap_or_default()).into_owned();
            let near: String = line
                .chars()
                .skip(error.column().saturating_sub(40))
                .take(60)
                .filter(|c| !c.is_control())
                .collect();
            Failure::Refused(format!("the question is not JSON: {error}, near {near:?}"))
        })?;
        Self::of("", "the question", value)
    }

    fn of(path: &str, name: &str, value: Value) -> Result<Self, Failure> {
        match value {
            Value::Object(fields) => Ok(Self {
                path: path.to_string(),
                fields,
            }),
            other => Err(refused(name, &other, "is not an object")),
        }
    }

    /// Takes a field and its full name. A field that is absent is null.
    fn take(&mut self, field: &str) -> (String, Value) {
        let value = self.fields.remove(field).unwrap_or(Value::Null);
        (format!("{}{field}", self.path), value)
    }

    fn number(&mut self, field: &str, range: RangeInclusive<f64>) -> Result<f64, Failure> {
        let (name, value) = self.take(field);
        match value.as_f64() {
            Some(number) if range.contains(&number) => Ok(number),
            Some(_) => {
                let (from, to) = range.into_inner();
                Err(refused(
                    &name,
                    &value,
                    format!("is not from {from} to {to}"),
                ))
            }
            None => Err(refused(&name, &value, "is not a number")),
        }
    }

    fn list(&mut self, field: &str, most: usize) -> Result<Vec<Fields>, Failure> {
        let (name, value) = self.take(field);
        let items = match value {
            Value::Null => return Ok(Vec::new()),
            Value::Array(items) => items,
            other => return Err(refused(&name, &other, "is not a list")),
        };
        if items.len() > most {
            let length = items.len();
            let error = format!("{name}: a list of {length} is longer than {most}");
            return Err(Failure::Refused(error));
        }
        let item = |(i, item)| Self::of(&format!("{name}[{i}]."), &format!("{name}[{i}]"), item);
        items.into_iter().enumerate().map(item).collect()
    }

    pub fn time(&mut self) -> Result<Instant, Failure> {
        let (name, value) = self.take("time");
        let Some(text) = value.as_str() else {
            return Err(refused(&name, &value, "is not an RFC 3339 time"));
        };
        instant::parse(text).map_err(|requirement| refused(&name, &value, requirement))
    }

    pub fn site(&mut self) -> Result<Location, Failure> {
        let (name, value) = self.take("site");
        let mut site = Self::of("site.", &name, value)?;
        let latitude = site.number("latitudeDegrees", -90.0..=90.0)?;
        let longitude = site.number("longitudeDegrees", -180.0..=180.0)?;
        // The height is for the parallax and for the speed of the site, and
        // sea level is close enough for a site that doesn't give one.
        let height = match site.fields.contains_key("heightMeters") {
            true => site.number("heightMeters", -1000.0..=10_000.0)?,
            false => 0.0,
        };
        site.end()?;
        Ok(Location::from_degrees(latitude, longitude, height)?)
    }

    pub fn position(&mut self) -> Result<ICRSPosition, Failure> {
        let ra = self.number("raDegrees", 0.0..=360.0)?;
        let dec = self.number("decDegrees", -90.0..=90.0)?;
        Ok(ICRSPosition::from_degrees(ra, dec)?)
    }

    pub fn positions(&mut self) -> Result<Vec<ICRSPosition>, Failure> {
        let mut positions = Vec::new();
        for mut item in self.list("positions", rise::MOST_POSITIONS)? {
            positions.push(item.position()?);
            item.end()?;
        }
        if positions.is_empty() {
            let error = "positions: an empty list has nothing to rise or set";
            return Err(Failure::Refused(error.into()));
        }
        Ok(positions)
    }

    pub fn horizon(&mut self) -> Result<Horizon, Failure> {
        let mut points = Vec::new();
        for mut item in self.list("horizon", horizon::MOST_POINTS)? {
            points.push(Point {
                azimuth: item.number("azimuthDegrees", 0.0..=360.0)?,
                altitude: item.number("altitudeDegrees", -90.0..=90.0)?,
            });
            item.end()?;
        }
        Ok(Horizon::new(points))
    }

    /// The length of a span in seconds, at least one.
    pub fn span(&mut self) -> Result<i64, Failure> {
        let shortest = 1.0 / 3600.0;
        let (name, value) = self.take("spanHours");
        match value.as_f64() {
            Some(hours) if (shortest..=rise::LONGEST_SPAN_HOURS).contains(&hours) => {
                Ok(libm::round(hours * 3600.0) as i64)
            }
            _ => {
                let longest = rise::LONGEST_SPAN_HOURS;
                let requirement = format!("is not a span of a second up to {longest} hours");
                Err(refused(&name, &value, requirement))
            }
        }
    }

    pub fn body(&mut self) -> Result<Body, Failure> {
        let (name, value) = self.take("body");
        value.as_str().and_then(Body::named).ok_or_else(|| {
            let known = bodies::NAMES.map(|(name, _)| name).join(", ");
            refused(&name, &value, format!("is not one of {known}"))
        })
    }

    /// Refuses a field that no question has. A newer client can send one,
    /// and an answer that ignored it would look right and be wrong.
    pub fn end(self) -> Result<(), Failure> {
        match self.fields.into_iter().next() {
            None => Ok(()),
            Some((field, value)) => {
                let name = format!("{}{field}", self.path);
                Err(refused(
                    &name,
                    &value,
                    "is in a field that this question doesn't have",
                ))
            }
        }
    }
}
