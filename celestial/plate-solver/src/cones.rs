//! Covers the area around a hint with small circles, nearest first.

use celestial_catalog::query::quad::tan_deproject_star;

/// Returns the centers, in degrees, of circles of `reach` degrees that
/// cover every position within `radius` degrees of the hint. The first is
/// the hint, and each next one is as far from it or farther.
///
/// The centers are the corners of a grid of triangles with sides of √3
/// times the reach, which is the grid that covers a plane with the fewest
/// circles. The grid is on the tangent plane at the hint. Two positions
/// are never farther apart on the sky than on that plane, so circles that
/// cover the plane also cover the sky.
pub fn around((ra, dec): (f64, f64), radius: f64, reach: f64) -> Vec<(f64, f64)> {
    let plane = libm::tan(radius.to_radians());
    let side = reach.to_radians() * libm::sqrt(3.0);
    let row = side * libm::sqrt(3.0) / 2.0;
    let rows = libm::ceil((plane + reach.to_radians()) / row) as i64;
    let columns = libm::ceil((plane + reach.to_radians()) / side) as i64 + 1;
    let mut centers = Vec::new();
    for j in -rows..=rows {
        let shift = if j.rem_euclid(2) == 1 {
            side / 2.0
        } else {
            0.0
        };
        for i in -columns..=columns {
            let (x, y) = (i as f64 * side + shift, j as f64 * row);
            let distance = libm::hypot(x, y);
            // A circle farther out covers nothing within the radius.
            if distance < plane + reach.to_radians() || (i, j) == (0, 0) {
                centers.push((distance, x, y));
            }
        }
    }
    centers.sort_by(|a, b| a.0.total_cmp(&b.0));
    let position = |(_, x, y): (f64, f64, f64)| tan_deproject_star(x, y, ra, dec);
    centers.into_iter().map(position).collect()
}
