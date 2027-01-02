//! The request of audio-api, which has read the one of its own caller. The server refuses a field
//! that it doesn't know, and checks each limit again.

use crate::failure::{Failure, Reason};
use crate::graph::Direction;
use serde::Deserialize;
use std::time::Duration;

/// The longest wait for the begin, in which the client gets no sound.
const BEGIN_MAX: f64 = 60.0;

/// What opusenc takes, in kbit/s for each channel.
const BITRATES: std::ops::RangeInclusive<u32> = 6..=256;

/// What the sound is encoded as.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Format {
    /// FLAC, from flac.
    Flac,
    /// Opus in an Ogg container, from opusenc.
    Opus,
    /// The samples as they are, behind a header.
    Wav,
}

impl Format {
    /// The name in a request and in the label of a metric.
    pub fn name(self) -> &'static str {
        match self {
            Format::Flac => "flac",
            Format::Opus => "opus",
            Format::Wav => "wav",
        }
    }

    /// The media type of the response.
    pub fn media_type(self) -> &'static str {
        match self {
            Format::Flac => "audio/flac",
            Format::Opus => "audio/ogg; codecs=opus",
            Format::Wav => "audio/wav",
        }
    }
}

/// The body of a `POST /capture`.
#[derive(Clone, Debug, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Request {
    /// The `node.name` of the endpoint in PipeWire.
    pub node: String,
    /// Which of the nodes with this name.
    pub direction: Direction,
    /// What to encode it as.
    pub format: Format,
    begin_seconds: f64,
    end_seconds: Option<f64>,
    /// In kbit/s for each channel, for Opus. opusenc has a default of its own.
    pub bitrate: Option<u32>,
}

fn invalid(why: String) -> Result<Request, Failure> {
    Err(Failure::new(Reason::Invalid, why))
}

impl Request {
    /// Reads a request and checks it.
    pub fn read(body: &[u8]) -> Result<Self, Failure> {
        let request: Request = match serde_json::from_slice(body) {
            Ok(request) => request,
            Err(error) => return invalid(format!("the request isn't one of this server: {error}")),
        };
        if request.node.is_empty() {
            return invalid("the node is empty".to_string());
        }
        let begin = request.begin_seconds;
        if !(0.0..=BEGIN_MAX).contains(&begin) {
            return invalid(format!(
                "beginSeconds={begin} is not between 0 and {BEGIN_MAX}"
            ));
        }
        if let Some(end) = request.end_seconds.filter(|end| *end <= begin) {
            return invalid(format!(
                "endSeconds={end} is not after beginSeconds={begin}"
            ));
        }
        match request.bitrate {
            Some(rate) if request.format != Format::Opus => {
                let format = request.format.name();
                return invalid(format!("bitrate={rate} doesn't apply to {format}"));
            }
            Some(rate) if !BITRATES.contains(&rate) => {
                return invalid(format!(
                    "bitrate={rate} is not between {} and {} kbit/s",
                    BITRATES.start(),
                    BITRATES.end()
                ));
            }
            _ => {}
        }
        Ok(request)
    }

    /// How long after the request the sound begins.
    pub fn begins(&self) -> Duration {
        Duration::from_secs_f64(self.begin_seconds)
    }

    /// How long the sound is, or nothing when the tap runs until its client closes the
    /// connection. An end that no clock reaches counts as no end.
    pub fn length(&self) -> Option<Duration> {
        let end = Duration::try_from_secs_f64(self.end_seconds?).ok()?;
        Some(end.saturating_sub(self.begins()))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    /// A file of ../testdata/capture/refused.
    #[derive(Deserialize)]
    struct Refused {
        request: serde_json::Value,
        message: String,
    }

    /// A file of ../testdata/capture/requests.
    #[derive(Deserialize)]
    struct Sent {
        request: serde_json::Value,
    }

    fn files<T: serde::de::DeserializeOwned>(folder: &str) -> Vec<(String, T)> {
        let folder = format!(
            "{}/../testdata/capture/{folder}",
            env!("CARGO_MANIFEST_DIR")
        );
        let files = fs::read_dir(folder).expect("the folder");
        let read: Vec<_> = files
            .map(|file| {
                let path = file.expect("a file").path();
                let text = fs::read(&path).expect("reading");
                let case = serde_json::from_slice(&text).expect("a case");
                (path.display().to_string(), case)
            })
            .collect();
        assert!(!read.is_empty());
        read
    }

    #[test]
    fn each_request_that_is_wrong_is_refused() {
        for (name, case) in files::<Refused>("refused") {
            let failure = Request::read(case.request.to_string().as_bytes()).expect_err(&name);
            assert_eq!(failure.reason, Reason::Invalid);
            let (got, want) = (failure.message, case.message);
            assert!(got.contains(&want), "{name}: {got}, want {want}");
        }
    }

    #[test]
    fn each_request_of_the_api_is_one_of_this_server() {
        for (name, case) in files::<Sent>("requests") {
            let read = Request::read(case.request.to_string().as_bytes());
            let request = read.unwrap_or_else(|failure| panic!("{name}: {failure:?}"));
            let begin = case.request["beginSeconds"].as_f64().expect("a begin");
            assert_eq!(request.begins().as_secs_f64(), begin, "{name}");
            let length = case.request["endSeconds"].as_f64().map(|end| end - begin);
            assert_eq!(
                request.length().map(|length| length.as_secs_f64()),
                length,
                "{name}"
            );
        }
    }

    #[test]
    fn an_end_that_no_clock_reaches_is_no_end() {
        let body = br#"{"node":"desk","direction":"sink","format":"wav","beginSeconds":0,"endSeconds":1e300}"#;
        assert_eq!(Request::read(body).expect("a request").length(), None);
    }
}
