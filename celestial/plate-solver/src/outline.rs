//! The outline of a star, for one that is out of focus. Its light is then a
//! disk or a ring, and the center can be as dark as the sky.

use crate::pixels::Pixels;
use crate::width::REACH;

const EDGE: i64 = REACH as i64;

/// A position relative to where the search started, and its brightness over
/// the background.
#[derive(Clone, Copy)]
struct Spot {
    x: i64,
    y: i64,
    light: f64,
}

/// The diameter of the outline around the pixels of a star that are brighter
/// than half of its brightest one, or nothing when the star doesn't fit in
/// the reach.
///
/// The outline is convex, so the dark center of a ring is inside, and so is
/// a gap in the ring. The diameter is that of a circle with the same area.
/// `noise` is the standard deviation of the pixels of the sky.
pub fn diameter(pixels: &Pixels, start: (f64, f64), background: f64, noise: f64) -> Option<f64> {
    let origin = (libm::round(start.0) as i64, libm::round(start.1) as i64);
    // The mean of nine pixels, because half of the brightest single pixel is
    // about as bright as the noise of a faint ring.
    let light = |x: i64, y: i64| {
        let around = (-1..=1).flat_map(|dy| (-1..=1).map(move |dx| (dx, dy)));
        let (count, sum) = around
            .filter_map(|(dx, dy)| pixels.at(origin.0 + x + dx, origin.1 + y + dy))
            .fold((0, 0.0), |(count, sum), value| (count + 1, sum + value));
        (count > 0).then(|| sum / f64::from(count) - background)
    };
    let mut top = brightest(&light, noise)?;
    // The start can be on a dark part of a ring, whose brightest part has the
    // level that counts. Each round finds a brighter part.
    loop {
        let region = connected(&light, top)?;
        let peak = region
            .iter()
            .fold(top, |a, b| if b.light > a.light { *b } else { a });
        if peak.light <= top.light {
            return Some(libm::sqrt(area(&region) * 4.0 / std::f64::consts::PI));
        }
        top = peak;
    }
}

/// The brightest spot next to the start, or, when it is dark there, on the
/// nearest circle around it that has light.
fn brightest(light: &impl Fn(i64, i64) -> Option<f64>, noise: f64) -> Option<Spot> {
    // The noise of the mean of nine pixels is a third of that of one, so
    // this is five times its noise.
    let faintest = 5.0 / 3.0 * noise;
    (1..=EDGE / 2).find_map(|radius| {
        let side = -radius..=radius;
        side.clone()
            .flat_map(|y| side.clone().map(move |x| (x, y)))
            .filter(|(x, y)| radius == 1 || x.abs().max(y.abs()) == radius)
            .filter_map(|(x, y)| light(x, y).map(|light| Spot { x, y, light }))
            .max_by(|a, b| a.light.total_cmp(&b.light))
            .filter(|spot| spot.light > faintest)
    })
}

/// The spots brighter than half of `top` that are connected to it, or
/// nothing when they reach the edge.
fn connected(light: &impl Fn(i64, i64) -> Option<f64>, top: Spot) -> Option<Vec<Spot>> {
    let side = 2 * EDGE + 1;
    let mut seen = vec![false; (side * side) as usize];
    let mut next = vec![(top.x, top.y)];
    let mut region = Vec::new();
    while let Some((x, y)) = next.pop() {
        if x.abs() > EDGE || y.abs() > EDGE {
            return None;
        }
        let index = ((y + EDGE) * side + x + EDGE) as usize;
        if std::mem::replace(&mut seen[index], true) {
            continue;
        }
        if let Some(light) = light(x, y).filter(|light| *light > top.light / 2.0) {
            region.push(Spot { x, y, light });
            next.extend([(x + 1, y), (x - 1, y), (x, y + 1), (x, y - 1)]);
        }
    }
    Some(region)
}

/// The area of the convex hull of these pixels.
fn area(region: &[Spot]) -> f64 {
    // The corners of each pixel, in half pixels.
    let mut corners: Vec<(i64, i64)> = region
        .iter()
        .flat_map(|p| [(-1, -1), (-1, 1), (1, -1), (1, 1)].map(|(x, y)| (2 * p.x + x, 2 * p.y + y)))
        .collect();
    corners.sort_unstable();
    corners.dedup();
    let mut hull = one_side(corners.iter());
    hull.extend(one_side(corners.iter().rev()));
    let next = hull.iter().cycle().skip(1);
    let twice: i64 = hull
        .iter()
        .zip(next)
        .map(|(a, b)| a.0 * b.1 - b.0 * a.1)
        .sum();
    // Half pixels make each length twice as long, and the area four times.
    twice as f64 / 8.0
}

/// One side of the convex hull of sorted points, from the first point to the
/// last (Andrew's monotone chain). The last point starts the other side, so
/// it is left out.
fn one_side<'a>(points: impl Iterator<Item = &'a (i64, i64)>) -> Vec<(i64, i64)> {
    let mut side: Vec<(i64, i64)> = Vec::new();
    for &point in points {
        while let [.., a, b] = side[..]
            && turn(a, b, point) <= 0
        {
            side.pop();
        }
        side.push(point);
    }
    side.pop();
    side
}

/// Above 0 when the way from a over b to c turns left.
fn turn(a: (i64, i64), b: (i64, i64), c: (i64, i64)) -> i64 {
    (b.0 - a.0) * (c.1 - a.1) - (b.1 - a.1) * (c.0 - a.0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_area_is_that_of_the_convex_hull() {
        let spots = |at: &[(i64, i64)]| -> Vec<Spot> {
            at.iter().map(|&(x, y)| Spot { x, y, light: 1.0 }).collect()
        };
        assert_eq!(area(&spots(&[(3, 4)])), 1.0);
        // Three corners of a square of 4 x 4 pixels, and one inside of it.
        // The hull cuts off the fourth corner, a triangle of 3 x 3 pixels.
        assert_eq!(area(&spots(&[(0, 0), (3, 0), (0, 3), (1, 1)])), 11.5);
    }
}
