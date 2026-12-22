//! Turns the stars of a question into the detections that the solver takes.

use std::collections::HashMap;

use celestial_solver::detect::DetectedStar;

use crate::stars::Star;

/// Two detections closer than this, in pixels, can both be the one star of
/// the catalog that a solution places between them. It is the distance
/// within which `celestial-solver` pairs a detection with a star.
pub const CLOSEST: f64 = 3.0;

/// The detections of a list of stars, brightest first. Of the detections
/// that are close together, it has the brightest.
///
/// A star that is out of focus or saturated can be in the list several
/// times. Its detections agree with each other wherever the solver looks,
/// so they are no evidence for a position.
pub fn of(stars: &[Star]) -> Vec<DetectedStar> {
    let mut brightest_first = stars.to_vec();
    brightest_first.sort_by(|a, b| b.flux.total_cmp(&a.flux));
    let mut kept: HashMap<(i64, i64), Vec<Star>> = HashMap::new();
    let mut detections = Vec::new();
    for star in brightest_first {
        let cell = |v: f64| libm::floor(v / CLOSEST) as i64;
        let (column, row) = (cell(star.x), cell(star.y));
        let mut around =
            (row - 1..=row + 1).flat_map(|r| (column - 1..=column + 1).map(move |c| (c, r)));
        let close = |other: &Star| libm::hypot(other.x - star.x, other.y - star.y) < CLOSEST;
        if around.any(|at| kept.get(&at).is_some_and(|stars| stars.iter().any(close))) {
            continue;
        }
        kept.entry((column, row)).or_default().push(star);
        detections.push(DetectedStar {
            x: star.x,
            y: star.y,
            flux: star.flux,
            // The solver weighs a star's position by this. The error of the
            // positions is mostly from the seeing and the optics, and is about
            // the same for each star.
            snr: 50.0,
            saturated: false,
            saturated_count: 0,
            background: 0.0,
        });
    }
    detections
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn of_the_stars_that_are_close_together_the_brightest_stays() {
        let star = |x, y, flux| Star { x, y, flux };
        let stars = [
            star(10.0, 10.0, 1.0),
            // In the cells around the first one.
            star(8.0, 9.0, 3.0),
            star(10.0, 10.0, 2.0),
            star(10.0, 13.5, 1.5),
            star(500.0, 10.0, 0.5),
        ];
        let kept: Vec<_> = of(&stars).iter().map(|s| (s.x, s.y, s.flux)).collect();
        assert_eq!(
            kept,
            [(8.0, 9.0, 3.0), (10.0, 13.5, 1.5), (500.0, 10.0, 0.5)]
        );
    }
}
