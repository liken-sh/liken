//! The part of the sky that trees and buildings hide from a site.

/// The most points of a horizon. A `Horizon` of `observatory-operator`
/// has at most 16384 characters, and its shortest line has 4.
pub const MOST_POINTS: usize = 4096;

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Point {
    pub azimuth: f64,
    pub altitude: f64,
}

/// A horizon's points, sorted by azimuth. With no points, it is flat at 0
/// degrees.
pub struct Horizon(Vec<Point>);

impl Horizon {
    /// Sorts the points. Two points at one azimuth are a vertical edge,
    /// such as the side of a wall, and stay in the order that they came in.
    ///
    /// A copy of the last point a turn back and of the first point a turn
    /// ahead close the circle.
    pub fn new(mut points: Vec<Point>) -> Self {
        points.sort_by(|a, b| a.azimuth.total_cmp(&b.azimuth));
        if let (Some(&first), Some(&last)) = (points.first(), points.last()) {
            points.insert(
                0,
                Point {
                    azimuth: last.azimuth - 360.0,
                    ..last
                },
            );
            points.push(Point {
                azimuth: first.azimuth + 360.0,
                ..first
            });
        }
        Self(points)
    }

    /// The horizon's altitude at an azimuth from 0 to 360, in degrees. It
    /// is linear between two points, and the higher of the two where they
    /// have the same azimuth. `observatory-operator` reads a `Horizon` the
    /// same way in `observatory/horizon.go`.
    pub fn altitude(&self, azimuth: f64) -> f64 {
        let points = &self.0;
        if points.is_empty() {
            return 0.0;
        }
        // Every segment that touches the azimuth: from the one that ends at
        // the first point at or after it, to the one that starts at the last
        // point at or before it.
        let from = points.partition_point(|p| p.azimuth < azimuth).max(1);
        let to = points.partition_point(|p| p.azimuth <= azimuth);
        points[from - 1..(to + 1).min(points.len())]
            .windows(2)
            .map(|ends| between(ends[0], ends[1], azimuth))
            .fold(f64::NEG_INFINITY, f64::max)
    }
}

fn between(from: Point, to: Point, azimuth: f64) -> f64 {
    if to.azimuth == from.azimuth {
        return from.altitude.max(to.altitude);
    }
    let along = (azimuth - from.azimuth) / (to.azimuth - from.azimuth);
    from.altitude + (to.altitude - from.altitude) * along
}

#[cfg(test)]
mod tests {
    use super::*;

    fn horizon(points: &[(f64, f64)]) -> Horizon {
        let point = |&(azimuth, altitude)| Point { azimuth, altitude };
        Horizon::new(points.iter().map(point).collect())
    }

    // The cases of TestAProfileReturnsTheAltitudeInEachDirection in
    // observatory-operator/observatory/horizon_test.go. The two readers of
    // a Horizon have to agree, so a new case there needs one here.
    #[test]
    fn the_altitude_follows_the_points() {
        let square = [(0.0, 10.0), (90.0, 20.0), (180.0, 30.0), (270.0, 20.0)];
        let wall = [(0.0, 5.0), (90.0, 40.0), (90.0, 10.0), (180.0, 10.0)];
        let whole = [(0.0, 10.0), (180.0, 20.0), (360.0, 30.0)];
        type Points<'a> = &'a [(f64, f64)];
        let cases: [(&str, Points, f64, f64); 13] = [
            ("on a point", &square, 90.0, 20.0),
            ("between two points", &square, 45.0, 15.0),
            ("between the last point and 360", &square, 315.0, 15.0),
            ("through 360", &[(10.0, 10.0), (350.0, 30.0)], 0.0, 20.0),
            ("at a wall", &wall, 90.0, 40.0),
            ("before a wall", &wall, 45.0, 22.5),
            ("after a wall", &wall, 135.0, 10.0),
            ("a point at 0 and at 360", &whole, 0.0, 30.0),
            ("at 360", &whole, 360.0, 30.0),
            ("just before 360", &whole, 270.0, 25.0),
            ("out of order", &[(180.0, 30.0), (90.0, 10.0)], 135.0, 20.0),
            ("one point", &[(50.0, 12.0)], 300.0, 12.0),
            ("no points", &[], 120.0, 0.0),
        ];
        for (name, points, azimuth, want) in cases {
            let got = horizon(points).altitude(azimuth);
            assert!((got - want).abs() < 1e-9, "{name}: got {got}, want {want}");
        }
    }
}
