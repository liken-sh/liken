//! The program of a solver pod. It answers where a list of stars points, and
//! which catalog the plate-solver beside it has open.

use std::time::{Duration, Instant};

use hyper::body::Incoming;
use hyper::{Method, StatusCode};
use plate_solver_questions::client::{Client, Failure};
use plate_solver_questions::solve::{self, Parity};
use plate_solver_questions::stars::Star;
use serde::{Deserialize, Serialize};

use crate::log::{Abandoned, Log, took};
use crate::server::{Answer, Refused, json, read, unknown};

/// The largest request for a solve, in bytes. It is plate-solver's own limit
/// for a question.
const LARGEST_REQUEST: usize = 1 << 20;

/// How long a request for the catalog waits. plate-solver answers it at once,
/// also while it solves a frame. This is shorter than the timeout of the
/// readiness probe, so the kubelet's `Event` has the reason.
const LONGEST_READY: Duration = Duration::from_secs(3);

pub struct Solver {
    plate_solver: Client,
    log: Log,
}

/// The stars of one frame, and where the operator expects the frame to point.
#[derive(Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Request {
    /// The size of the frame, in pixels.
    width: usize,
    height: usize,
    stars: Vec<Star>,
    /// The expected center, J2000.
    center: Position,
    /// How far from the center the frame can point, in degrees.
    radius: f64,
    /// The range of the plate scale, in arcseconds per pixel.
    scale_low: f64,
    scale_high: f64,
    /// When the frame was exposed, RFC 3339.
    time: String,
}

/// A place on the sky, in degrees.
#[derive(Debug, Clone, Copy, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
struct Position {
    ra: f64,
    dec: f64,
}

/// Where a frame points, or why its stars match nothing. A field with the
/// value of its type's default, such as a rotation of 0, is left out, and the
/// operator reads it as that.
#[derive(Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
struct Solution {
    solved: bool,
    /// Why the frame isn't solved.
    #[serde(skip_serializing_if = "is_default")]
    reason: String,
    /// The time ran out before the search covered the radius, so the frame can
    /// still point there.
    #[serde(skip_serializing_if = "is_default")]
    limit_reached: bool,
    /// The center of the frame, J2000. This field and the ones after it are
    /// those of a frame that is solved.
    #[serde(skip_serializing_if = "is_default")]
    center: Option<Position>,
    /// The plate scale, in arcseconds per pixel.
    #[serde(skip_serializing_if = "is_default")]
    scale: f64,
    /// The direction of the frame's y axis on the sky, in degrees: 0 is north,
    /// and 90 is east.
    #[serde(skip_serializing_if = "is_default")]
    rotation: f64,
    #[serde(skip_serializing_if = "is_default")]
    parity: Option<Parity>,
    /// How many of the stars are on a star of the catalog.
    #[serde(skip_serializing_if = "is_default")]
    matched: usize,
}

fn is_default<T: Default + PartialEq>(value: &T) -> bool {
    *value == T::default()
}

/// The star catalog that plate-solver has open.
#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct Catalog {
    /// The release of Gaia, left out when plate-solver doesn't know it.
    #[serde(skip_serializing_if = "is_default")]
    release: String,
    limiting_magnitude: f64,
    stars: u64,
}

impl Solver {
    pub fn new(plate_solver: Client, log: Log) -> Self {
        Self { plate_solver, log }
    }

    pub async fn answer(
        &self,
        method: &Method,
        path: &str,
        body: Incoming,
    ) -> Result<Answer, Refused> {
        match (path, method) {
            // The readiness probe asks for the catalog, so a ready pod has it
            // open. It never changes, because it is an image.
            ("/catalog", &Method::GET) => json(&self.catalog().await?),
            ("/solve", &Method::POST) => {
                json(&self.solve(read(body, LARGEST_REQUEST).await?).await?)
            }
            _ => Err(unknown(method, path, matches!(path, "/catalog" | "/solve"))),
        }
    }

    async fn catalog(&self) -> Result<Catalog, Refused> {
        let ready = tokio::time::timeout(LONGEST_READY, self.plate_solver.ready());
        let ready = ready.await.unwrap_or_else(|_| {
            Err(Failure::NoAnswer {
                question: "ready",
                why: format!("it took longer than {LONGEST_READY:?}"),
            })
        })?;
        let catalog = ready.catalog.ok_or_else(|| {
            let why = "plate-solver runs without a star catalog";
            Refused(StatusCode::INTERNAL_SERVER_ERROR, why.into())
        })?;
        Ok(Catalog {
            release: catalog.release,
            limiting_magnitude: catalog.limiting_magnitude,
            stars: catalog.stars,
        })
    }

    async fn solve(&self, request: Request) -> Result<Solution, Refused> {
        let started = Instant::now();
        let Position { ra, dec } = request.center;
        let (count, radius) = (request.stars.len(), request.radius);
        let say = |outcome: &str| {
            (self.log)(&format!(
                "searched for {count} stars within {radius} degrees of {ra:.4}, {dec:.4} for {}: {outcome}",
                took(started)
            ));
        };
        let abandoned = Abandoned::new(|| say("the operator closed its connection"));
        let answer = self.plate_solver.solve(&question(request)).await;
        abandoned.done();
        say(&match &answer {
            Ok(solve::Answer::Solved(at)) => format!(
                "the frame points at {:.4}, {:.4}, with {} stars of the catalog",
                at.ra_degrees, at.dec_degrees, at.matched
            ),
            Ok(solve::Answer::Unsolved(no)) => format!("no solution: {}", no.reason),
            Err(failure) => failure.to_string(),
        });
        Ok(solution(answer?))
    }
}

fn question(request: Request) -> solve::Question {
    solve::Question {
        width: request.width,
        height: request.height,
        stars: request.stars,
        ra_degrees: request.center.ra,
        dec_degrees: request.center.dec,
        radius_degrees: request.radius,
        scale_low: request.scale_low,
        scale_high: request.scale_high,
        time: request.time,
    }
}

fn solution(answer: solve::Answer) -> Solution {
    match answer {
        solve::Answer::Solved(at) => Solution {
            solved: true,
            center: Some(Position {
                ra: at.ra_degrees,
                dec: at.dec_degrees,
            }),
            scale: at.scale,
            rotation: at.rotation_degrees,
            parity: Some(at.parity),
            matched: at.matched,
            ..Solution::default()
        },
        solve::Answer::Unsolved(no) => Solution {
            reason: no.reason,
            limit_reached: no.limit_reached,
            ..Solution::default()
        },
    }
}
