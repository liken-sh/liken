//! A synthetic patch of sky, for tests that need no real catalog: a
//! catalog file, a camera that points somewhere in it, and the FITS file of
//! what the camera sees. The solver's own catalogs have Gaia's data, whose
//! license, CC BY-NC 3.0 IGO, doesn't let this repository have a part of
//! one under MIT.

// Each file of tests compiles this module, and none uses all of it.
#![allow(dead_code)]

pub mod frame;

use std::path::Path;

use celestial_catalog::query::healpix::ang2pix_nest;
use celestial_catalog::query::quad::{tan_deproject_star, tan_project_star};
use celestial_catalog::query::test_support::{catalog_bytes, make_star};
use plate_solver::solve::Question;
use plate_solver::stars::Star;

/// The middle of the patch, and how far it reaches, in degrees.
pub const MIDDLE: (f64, f64) = (120.0, 40.0);
const REACH: f64 = 2.5;

pub const EPOCH: f64 = 2017.5;
pub const FAINTEST: f32 = 16.0;

/// How finely a catalog divides the sky. The real ones use 9 and more, and
/// a small file needs fewer cells.
const ORDER: u32 = 4;

/// Numbers from 0 up to 1 that are the same on each run.
pub fn random(seed: u64) -> impl FnMut() -> f64 {
    let mut state = seed;
    move || {
        // SplitMix64.
        state = state.wrapping_add(0x9e37_79b9_7f4a_7c15);
        let mut z = state;
        z = (z ^ (z >> 30)).wrapping_mul(0xbf58_476d_1ce4_e5b9);
        z = (z ^ (z >> 27)).wrapping_mul(0x94d0_49bb_1331_11eb);
        ((z ^ (z >> 31)) >> 11) as f64 / (1_u64 << 53) as f64
    }
}

pub struct SkyStar {
    pub ra: f64,
    pub dec: f64,
    pub magnitude: f64,
}

/// Stars spread evenly over the patch, most of them faint.
pub fn sky(seed: u64) -> Vec<SkyStar> {
    let mut next = random(seed);
    let reach = REACH.to_radians();
    let mut place = move || {
        let (x, y) = ((next() * 2.0 - 1.0) * reach, (next() * 2.0 - 1.0) * reach);
        let (ra, dec) = tan_deproject_star(x, y, MIDDLE.0, MIDDLE.1);
        // The number of real stars grows about threefold with a magnitude.
        let magnitude = 16.0 + 2.0 * libm::log10(next().max(1e-4));
        SkyStar { ra, dec, magnitude }
    };
    (0..12_000).map(|_| place()).collect()
}

/// Writes the stars as a catalog file.
pub fn write_catalog(path: &Path, stars: &[SkyStar]) {
    let mut brightest_first: Vec<(usize, &SkyStar)> = stars.iter().enumerate().collect();
    brightest_first.sort_by(|a, b| a.1.magnitude.total_cmp(&b.1.magnitude));
    let cells: Vec<_> = brightest_first
        .into_iter()
        .map(|(i, star)| {
            let magnitude = star.magnitude as f32;
            let record = make_star(i as i64 + 1, star.ra, star.dec, magnitude, 0);
            (
                ang2pix_nest(ORDER, star.ra, star.dec).unwrap(),
                vec![record],
            )
        })
        .collect();
    std::fs::write(path, catalog_bytes(ORDER, EPOCH, FAINTEST, &cells)).unwrap();
}

/// A camera that points at the sky.
#[derive(Debug, Clone, Copy)]
pub struct Camera {
    pub width: usize,
    pub height: usize,
    /// Where the center of the frame points, in degrees.
    pub center: (f64, f64),
    /// Arcseconds per pixel.
    pub scale: f64,
    /// The position angle of the frame's y axis, in degrees: 0 is north and
    /// 90 is east.
    pub rotation: f64,
    /// Whether the x axis is 90 degrees east of the y axis, and not west.
    pub mirrored: bool,
}

pub const CAMERA: Camera = Camera {
    width: 1600,
    height: 1200,
    center: (120.3, 40.2),
    scale: 1.5,
    rotation: 30.0,
    mirrored: false,
};

impl Camera {
    /// Where a position on the sky is in the frame, in pixels.
    fn pixel(&self, ra: f64, dec: f64) -> Option<(f64, f64)> {
        let (east, north) = tan_project_star(ra, dec, self.center.0, self.center.1)?;
        let pixels = 206_264.806_247 / self.scale;
        let (sin, cos) = libm::sincos(self.rotation.to_radians());
        let along_y = (east * sin + north * cos) * pixels;
        let west = (north * sin - east * cos) * pixels;
        let along_x = if self.mirrored { -west } else { west };
        let x = (self.width as f64 - 1.0) / 2.0 + along_x;
        let y = (self.height as f64 - 1.0) / 2.0 + along_y;
        let inside = |v: f64, side: usize| (0.0..=side as f64 - 1.0).contains(&v);
        (inside(x, self.width) && inside(y, self.height)).then_some((x, y))
    }

    /// The stars in the frame, brightest first, each with a position that is
    /// off by up to a quarter of a pixel.
    pub fn stars(&self, sky: &[SkyStar]) -> Vec<Star> {
        let mut next = random(1);
        let mut stars: Vec<Star> = sky
            .iter()
            .filter_map(|star| {
                let (x, y) = self.pixel(star.ra, star.dec)?;
                Some(Star {
                    x: x + (next() - 0.5) / 2.0,
                    y: y + (next() - 0.5) / 2.0,
                    flux: libm::pow(10.0, 0.4 * (22.0 - star.magnitude)),
                })
            })
            .collect();
        stars.sort_by(|a, b| b.flux.total_cmp(&a.flux));
        stars
    }

    /// A question about a list of stars, with a hint 0.2 degrees from where
    /// the camera points.
    pub fn question(&self, stars: Vec<Star>) -> Question {
        Question {
            width: self.width,
            height: self.height,
            stars,
            ra_degrees: self.center.0,
            dec_degrees: self.center.1 - 0.2,
            radius_degrees: 0.5,
            scale_low: self.scale * 0.9,
            scale_high: self.scale * 1.1,
            time: "2018-07-02T12:00:00Z".into(),
        }
    }
}
