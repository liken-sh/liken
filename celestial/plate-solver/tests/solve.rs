//! Solves lists of stars against a synthetic catalog.

mod field;

use std::sync::LazyLock;

use field::{CAMERA, Camera, SkyStar, random};
use plate_solver::catalog::{self, Catalog};
use plate_solver::failure::Failure;
use plate_solver::solution::{Parity, Solution};
use plate_solver::solve::{Answer, Question, Unsolved, answer};
use plate_solver::stars::Star;

struct Sky {
    stars: Vec<SkyStar>,
    catalog: Catalog,
    _directory: tempfile::TempDir,
}

static SKY: LazyLock<Sky> = LazyLock::new(|| {
    let directory = tempfile::tempdir().unwrap();
    let path = directory.path().join("catalog.bin");
    let stars = field::sky(1);
    field::write_catalog(&path, &stars);
    Sky {
        stars,
        catalog: catalog::open(&path).unwrap(),
        _directory: directory,
    }
});

fn separation_arcseconds(a: (f64, f64), b: (f64, f64)) -> f64 {
    let east = (a.0 - b.0) * libm::cos(b.1.to_radians());
    libm::hypot(east, a.1 - b.1) * 3600.0
}

fn solution(question: &Question) -> Result<Solution, String> {
    match answer(&SKY.catalog, question).unwrap() {
        Answer::Solved(solution) => Ok(solution),
        Answer::Unsolved(Unsolved {
            reason,
            limit_reached,
        }) => {
            assert!(!limit_reached, "only the server has a limit");
            Err(reason)
        }
    }
}

/// Asserts that a question has the solution of the camera.
fn assert_solved(camera: Camera, question: &Question) {
    let solution = solution(question).unwrap_or_else(|why| panic!("{camera:?}: {why}"));
    let found = (solution.ra_degrees, solution.dec_degrees);
    let off = separation_arcseconds(found, camera.center);
    assert!(
        off < 0.5,
        "{camera:?}: the center is off by {off} arcseconds"
    );
    let scale = solution.scale / camera.scale;
    assert!((scale - 1.0).abs() < 1e-3, "{camera:?}: {solution:?}");
    let turned = (solution.rotation_degrees - camera.rotation + 180.0).rem_euclid(360.0) - 180.0;
    assert!(turned.abs() < 0.05, "{camera:?}: {solution:?}");
    let parity = if camera.mirrored {
        Parity::Negative
    } else {
        Parity::Positive
    };
    assert_eq!(solution.parity, parity, "{camera:?}");
}

#[test]
fn a_frame_solves_at_any_angle_and_either_way_around() {
    for (rotation, mirrored) in [(0.0, false), (30.0, true), (135.0, false), (270.0, true)] {
        let camera = Camera {
            rotation,
            mirrored,
            ..CAMERA
        };
        assert_solved(camera, &camera.question(camera.stars(&SKY.stars)));
    }
}

#[test]
fn a_solve_finds_a_frame_far_from_the_hint() {
    let camera = Camera {
        center: (121.2, 40.9),
        ..CAMERA
    };
    let mut question = camera.question(camera.stars(&SKY.stars));
    (question.ra_degrees, question.dec_degrees) = field::MIDDLE;
    question.radius_degrees = 1.5;
    assert_solved(camera, &question);
}

#[test]
fn a_solve_ignores_the_order_of_the_stars_and_some_false_ones() {
    let mut stars = CAMERA.stars(&SKY.stars);
    stars.truncate(120);
    // As bright as the brighter half of the real ones.
    let bright = stars[60].flux;
    let mut next = random(3);
    stars.extend((0..40).map(|_| Star {
        x: next() * 1599.0,
        y: next() * 1199.0,
        flux: bright * (1.0 + next()),
    }));
    stars.reverse();
    assert_solved(CAMERA, &CAMERA.question(stars));
}

/// A question about a frame of 4000 x 3000 pixels that has stars only in
/// the corner at its first pixel, `part` of each side. Each position is off
/// by up to `error` pixels.
fn corner(part: f64, most: usize, error: f64, seed: u64) -> (Camera, Question) {
    let mut next = random(seed);
    let camera = Camera {
        width: 4000,
        height: 3000,
        center: (119.5 + next(), 39.5 + next()),
        rotation: next() * 360.0,
        ..CAMERA
    };
    let mut stars = camera.stars(&SKY.stars);
    stars.retain(|star| star.x < part * 4000.0 && star.y < part * 3000.0);
    stars.truncate(most);
    for star in &mut stars {
        star.x = (star.x + 2.0 * error * (next() - 0.5)).max(0.0);
        star.y = (star.y + 2.0 * error * (next() - 0.5)).max(0.0);
    }
    (camera, camera.question(stars))
}

/// Clouds, a tree, or the edge of a dome can hide most of a frame. The
/// center is then far from every star, and a fit that follows the errors of
/// the stars puts it anywhere. With these lists, a polynomial for the
/// distortion of the optics is off by up to 224 arcseconds.
#[test]
fn stars_in_a_small_corner_do_not_solve() {
    for (part, most, seed) in [
        (0.4, 40, 514),
        (0.4, 40, 1004),
        (0.33, 60, 45),
        (0.33, 60, 1312),
        (0.33, 40, 2544),
        (0.33, 25, 2299),
        (0.33, 25, 325),
    ] {
        let reason = unsolved(&corner(part, most, 0.8, seed).1);
        assert!(reason.contains("center"), "{reason}");
    }
}

#[test]
fn good_stars_in_half_of_each_side_solve() {
    for seed in 0..5 {
        let (camera, question) = corner(0.5, 60, 0.3, seed);
        assert_solved(camera, &question);
    }
}

#[test]
fn stars_too_far_to_one_side_do_not_solve() {
    let mut question = CAMERA.question(CAMERA.stars(&SKY.stars));
    // The frame goes on for four times its width, with no more stars.
    question.width *= 4;
    question.radius_degrees = 2.0;
    let reason = unsolved(&question);
    assert!(
        reason.ends_with("look for clouds, a tree, or a dome in front of the rest"),
        "{reason}"
    );
}

/// How the optics move a star, as parts of the usual model of Brown and
/// Conrady. A length is in pixels, for a star half a diagonal of the frame
/// away from the axis.
#[derive(Debug, Clone, Copy)]
struct Lens {
    /// How far a star moves outwards from the axis. It grows with the cube
    /// of the distance.
    radial: f64,
    /// Where the axis is, as a part of half a diagonal from the center of
    /// the frame.
    axis: (f64, f64),
    /// How far an element that is out of line moves a star.
    tangential: (f64, f64),
}

const RADIAL: Lens = Lens {
    radial: 0.0,
    axis: (0.0, 0.0),
    tangential: (0.0, 0.0),
};

impl Lens {
    /// How far the lens moves a star, where the center of the frame is at
    /// (0, 0) and half a diagonal is 1.
    fn moves(&self, x: f64, y: f64) -> (f64, f64) {
        let (x, y) = (x - self.axis.0, y - self.axis.1);
        let (along_y, along_x) = self.tangential;
        let square = x * x + y * y;
        (
            self.radial * square * x + 2.0 * along_y * x * y + along_x * (square + 2.0 * x * x),
            self.radial * square * y + along_y * (square + 2.0 * y * y) + 2.0 * along_x * x * y,
        )
    }
}

/// A question about the brightest stars, `most` of them, of a frame of
/// 4000 x 3000 pixels behind a lens, in `part` of each side. The camera
/// points at what the lens shows in the center of the frame.
fn distorted(lens: Lens, part: f64, most: usize, seed: u64) -> (Camera, Question) {
    let mut next = random(seed);
    let camera = Camera {
        width: 4000,
        height: 3000,
        scale: 3.0,
        center: (119.5 + next(), 39.5 + next()),
        rotation: next() * 360.0,
        ..CAMERA
    };
    let mut stars = camera.stars(&SKY.stars);
    let center = lens.moves(0.0, 0.0);
    for star in &mut stars {
        let moved = lens.moves((star.x - 1999.5) / 2499.0, (star.y - 1499.5) / 2499.0);
        star.x += moved.0 - center.0;
        star.y += moved.1 - center.1;
    }
    stars.retain(|star| {
        (0.0..part * 4000.0).contains(&star.x) && (0.0..part * 3000.0).contains(&star.y)
    });
    stars.truncate(most);
    (camera, camera.question(stars))
}

/// The stars of only one part of such a frame fit a solution without
/// distortion. When that part is not in the middle, the center that they
/// give is off, by up to 36 pixels in these lists.
#[test]
fn distorted_stars_place_the_center_or_do_not_solve() {
    let mut solved = 0;
    for (part, bend, seed) in [
        (1.0, 50.0, 0),
        (1.0, 50.0, 16),
        (1.0, -50.0, 14),
        (1.0, 100.0, 20),
        (1.0, 100.0, 21),
        (0.6, 50.0, 7),
        (0.6, 50.0, 27),
    ] {
        let lens = Lens {
            radial: bend,
            ..RADIAL
        };
        let (camera, question) = distorted(lens, part, 500, seed);
        match solution(&question) {
            Ok(solution) => {
                let found = (solution.ra_degrees, solution.dec_degrees);
                let off = separation_arcseconds(found, camera.center) / camera.scale;
                assert!(off < 5.0, "off by {off} pixels: {solution:?}");
                solved += 1;
            }
            Err(why) => assert!(why.contains("the distortion of the optics"), "{why}"),
        }
    }
    assert!(solved > 0, "no list solved, so this proves nothing");
}

/// A few stars can match by their distorted places, around the center of the
/// frame or beside it. The center that they give is off by 5.6 to 29 pixels
/// in these lists, and only the errors of the stars show it.
#[test]
fn a_poor_match_of_few_stars_does_not_solve() {
    let off_axis = Lens {
        radial: 147.7,
        axis: (-0.49, -0.35),
        ..RADIAL
    };
    let out_of_line = Lens {
        tangential: (-29.7, -2.6),
        ..RADIAL
    };
    for (lens, part, seed) in [
        (off_axis, 1.0, 118),
        (off_axis, 0.9, 187),
        (out_of_line, 1.0, 131),
        (out_of_line, 1.0, 173),
    ] {
        let reason = unsolved(&distorted(lens, part, 87, seed).1);
        assert!(reason.contains("the distortion of the optics"), "{reason}");
    }
}

/// Asserts that a question has no solution, and returns the reason.
fn unsolved(question: &Question) -> String {
    solution(question).expect_err("a wrong answer")
}

#[test]
fn random_stars_do_not_solve() {
    for seed in 10..20 {
        let mut next = random(seed);
        let star = |_| Star {
            x: next() * 1599.0,
            y: next() * 1199.0,
            flux: 100.0 + 1e4 * next(),
        };
        let stars = (0..200).map(star).collect();
        let reason = unsolved(&CAMERA.question(stars));
        assert_eq!(
            reason,
            "no stars of the catalog within 0.5 degrees match the 200 stars"
        );
    }
}

/// How far apart the detections of one star are, in pixels, and the seeds of
/// lists that solved while each detection near a star of the catalog
/// counted as evidence.
const COPIES: [(f64, [u64; 3]); 3] = [
    (1.5, [15, 230, 320]),
    (3.0, [5, 32, 261]),
    (6.0, [169, 244, 338]),
];

/// Several detections of one star are all near one star of the catalog when
/// the first is by chance. A detector splits a star that is out of focus,
/// and a mount that jumps gives each star several images.
#[test]
fn random_stars_that_are_there_several_times_do_not_solve() {
    for (spread, seeds) in COPIES {
        for seed in seeds {
            let mut next = random(seed);
            let mut stars = Vec::new();
            for _ in 0..60 {
                let (x, y) = (10.0 + next() * 1580.0, 10.0 + next() * 1180.0);
                let flux = libm::pow(next().max(1e-6), -1.5);
                stars.extend((0..5).map(|_| Star {
                    x: x + (next() - 0.5) * 2.0 * spread,
                    y: y + (next() - 0.5) * 2.0 * spread,
                    flux,
                }));
            }
            unsolved(&CAMERA.question(stars));
        }
    }
}

#[test]
fn stars_of_another_part_of_the_sky_do_not_solve() {
    for seed in 2..8 {
        let other = field::sky(seed);
        unsolved(&CAMERA.question(CAMERA.stars(&other)));
    }
}

#[test]
fn a_real_match_outside_the_question_does_not_solve() {
    let stars = || CAMERA.stars(&SKY.stars);
    let mut scale = CAMERA.question(stars());
    (scale.scale_low, scale.scale_high) = (1.6, 1.9);
    let mut far = CAMERA.question(stars());
    (far.dec_degrees, far.radius_degrees) = (41.4, 0.3);
    unsolved(&scale);
    unsolved(&far);
}

#[test]
fn too_few_stars_do_not_solve() {
    let mut stars = CAMERA.stars(&SKY.stars);
    stars.truncate(14);
    // Two detections of one star are one star.
    stars.push(stars[0]);
    assert_eq!(
        unsolved(&CAMERA.question(stars)),
        "14 stars are too few to match, which takes 15"
    );
}

#[test]
fn a_wrong_question_is_refused_with_its_field() {
    let star = |x, y, flux| Star { x, y, flux };
    type Change = Box<dyn Fn(&mut Question)>;
    let cases: Vec<(Change, &str)> = vec![
        (
            Box::new(|q| q.ra_degrees = 361.0),
            "raDegrees: 361 is not from 0 to 360",
        ),
        (
            Box::new(|q| q.dec_degrees = f64::NAN),
            "decDegrees: NaN is not from -90 to 90",
        ),
        (
            Box::new(|q| q.radius_degrees = 21.0),
            "radiusDegrees: 21 is not from 0 to 20",
        ),
        (
            Box::new(|q| {
                (q.scale_low, q.scale_high) = (0.01, 0.01);
                q.radius_degrees = 20.0;
            }),
            "radiusDegrees: 20 is over 1.198, the widest search for a frame this small",
        ),
        (
            Box::new(|q| (q.scale_low, q.scale_high) = (60.0, 70.0)),
            "scaleHigh: at 70 arcseconds per pixel, the frame is 38.9 degrees from corner to corner, over 30",
        ),
        (
            Box::new(|q| q.scale_low = 0.0),
            "scaleLow: 0 is not from 0.01 to 1000",
        ),
        (
            Box::new(|q| (q.scale_low, q.scale_high) = (2.0, 1.0)),
            "scaleHigh: 1 is not from 2 to 8",
        ),
        (
            Box::new(|q| q.width = 0),
            "width: 0 is not from 16 to 100000",
        ),
        (
            Box::new(|q| q.time = "yesterday".into()),
            "time: \"yesterday\" is not an RFC 3339 time",
        ),
        (
            Box::new(|q| q.time = "1950-01-01T00:00:00Z".into()),
            "time: \"1950-01-01T00:00:00Z\" is not from 1960 to 2099",
        ),
        (
            Box::new(move |q| q.stars = vec![star(1.0, 1.0, 1.0); 10_001]),
            "stars: a list of 10001 is longer than 10000",
        ),
        (
            Box::new(move |q| q.stars = vec![star(1.0, 2000.0, 1.0)]),
            "stars[0]: (1, 2000) with a flux of 1 is not a star of a frame of 1600 x 1200 pixels",
        ),
    ];
    for (change, want) in cases {
        let mut question = CAMERA.question(Vec::new());
        change(&mut question);
        assert_eq!(
            answer(&SKY.catalog, &question),
            Err(Failure::Refused(want.into()))
        );
    }
}
