//! The program of an outbox pod. It answers what is in the outbox, asks the
//! plate-solver beside it for the stars of a frame, and deletes a centering
//! frame.

use std::io;
use std::path::PathBuf;
use std::time::Instant;

use hyper::body::Incoming;
use hyper::{Method, StatusCode};
use plate_solver_questions::client::Client;
use plate_solver_questions::stars::{self, Star};
use serde::{Deserialize, Serialize};

use crate::log::{Abandoned, Log, took};
use crate::server::{Answer, Refused, json, no_content, read, unknown};
use crate::{centering, layout, listing};

/// The largest request for an extraction, in bytes. It has the path of a frame.
const LARGEST_REQUEST: usize = 64 << 10;

/// The FRAMEID of a centering frame comes after this.
const CENTERING: &str = "/centering/";

pub struct Outbox {
    /// Where the pod mounts the outbox. plate-solver has the same directory.
    directory: PathBuf,
    plate_solver: Client,
    log: Log,
}

/// Asks for the stars of a frame.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Extraction {
    /// The path of the frame, relative to the outbox.
    frame: String,
}

/// The stars of a frame. The operator sends them to a solver.
#[derive(Debug, Serialize)]
struct Extracted {
    /// The size of the frame, in pixels.
    width: usize,
    height: usize,
    /// How many stars the frame has. `stars` has only the brightest of them.
    found: usize,
    stars: Vec<Star>,
    /// The median full width at half maximum of the stars, in pixels. It is
    /// left out when no star has a width, which says nothing about the focus.
    #[serde(rename = "medianFWHM", skip_serializing_if = "Option::is_none")]
    median_fwhm: Option<f64>,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct Contents {
    free_bytes: i64,
    frames: Vec<String>,
}

impl Outbox {
    pub fn new(directory: PathBuf, plate_solver: Client, log: Log) -> Self {
        Self {
            directory,
            plate_solver,
            log,
        }
    }

    pub async fn answer(
        &self,
        method: &Method,
        path: &str,
        body: Incoming,
    ) -> Result<Answer, Refused> {
        let centering = path.strip_prefix(CENTERING);
        match (path, method, centering) {
            ("/extract", &Method::POST, _) => {
                json(&self.extract(read(body, LARGEST_REQUEST).await?).await?)
            }
            ("/outbox", &Method::GET, _) => json(&self.contents()?),
            (_, &Method::DELETE, Some(frame_id)) => self.delete(frame_id),
            _ => {
                let known = matches!(path, "/extract" | "/outbox") || centering.is_some();
                Err(unknown(method, path, known))
            }
        }
    }

    /// The operator asks for a frame only after the camera's driver said that
    /// it saved it. On a network file system, the file can still look short
    /// from here for a moment. plate-solver then says that the frame isn't
    /// complete, and the operator asks again.
    async fn extract(&self, Extraction { frame }: Extraction) -> Result<Extracted, Refused> {
        let started = Instant::now();
        let stopped = |why: &str| {
            let took = took(started);
            (self.log)(&format!(
                "extracting the stars of {frame} stopped after {took}: {why}"
            ));
        };
        if let Err(why) = layout::target(&frame) {
            let refused = not_accepted(&why);
            stopped(&refused.1);
            return Err(refused);
        }
        let abandoned = Abandoned::new(|| stopped("the operator closed its connection"));
        let question = stars::Question {
            frame: frame.clone(),
        };
        let found = self.plate_solver.stars(&question).await;
        abandoned.done();
        let found = found.inspect_err(|failure| stopped(&failure.to_string()))?;
        let width = match found.median_fwhm {
            // A 0 would read as a perfect focus.
            None => "none with a width".to_string(),
            Some(fwhm) => format!("with a median FWHM of {fwhm:.2} pixels"),
        };
        let (count, took) = (found.found, took(started));
        (self.log)(&format!(
            "found {count} stars in {frame} in {took}, {width}"
        ));
        Ok(Extracted {
            width: found.width,
            height: found.height,
            found: found.found,
            stars: found.stars,
            median_fwhm: found.median_fwhm,
        })
    }

    fn contents(&self) -> Result<Contents, Refused> {
        let free_bytes = listing::free(&self.directory).map_err(|error| {
            // An outbox that isn't there is a fault of the pod, and a 404 is
            // about a frame.
            let directory = self.directory.display();
            let why = format!("reading the free space of the outbox {directory}: {error}");
            Refused(StatusCode::INTERNAL_SERVER_ERROR, why)
        })?;
        let frames = listing::frames(&self.directory).map_err(failed)?;
        Ok(Contents { free_bytes, frames })
    }

    fn delete(&self, frame_id: &str) -> Result<Answer, Refused> {
        if let Some(why) = centering::refusal(frame_id) {
            return Err(not_accepted(&why));
        }
        match centering::delete(&self.directory, frame_id) {
            Ok(true) => Ok(no_content()),
            Ok(false) => {
                let why = format!("no such centering frame: {frame_id}");
                Err(Refused(StatusCode::NOT_FOUND, why))
            }
            Err(error) => Err(failed(error)),
        }
    }
}

fn not_accepted(why: &str) -> Refused {
    let why = format!("the outbox pod does not accept the request: {why}");
    Refused(StatusCode::BAD_REQUEST, why)
}

/// A directory can go away during a walk, because promotion deletes it when
/// it's empty.
fn failed(error: io::Error) -> Refused {
    let status = match error.kind() {
        io::ErrorKind::NotFound => StatusCode::NOT_FOUND,
        _ => StatusCode::INTERNAL_SERVER_ERROR,
    };
    Refused(status, error.to_string())
}
