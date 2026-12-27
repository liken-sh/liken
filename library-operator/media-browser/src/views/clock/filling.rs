// The mark that shows how much of the catalog this screen has: the liken
// mark inside a thin ring that fills clockwise from the top. It is an
// indicator, so it is no target of the strip's focus. It draws in the
// strip, one gap past the strip's last part: to the left of it, or to the
// right of it on a strip at the left.
//
// The renderer draws a path with no antialiasing, and at this size the
// steps of an edge are as wide as the ring's line. So the mark is a small
// picture at the panel's own pixels, and each pixel an edge crosses takes
// the share of it inside. The brand's own hexagons give the shape and the
// pulse.

use std::cell::RefCell;
use std::f32::consts::TAU;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_widget::core::Bytes;
use iced_widget::image::Handle;
use iced_winit::core::{Color, Point, Rectangle, Vector};
use liken_iced::mark::{self, Placed};

use super::strip::{GAP, Side, circles_at, glass_at};
use crate::look::Ink;
use crate::motion::Ring;
use crate::views::plate::{encode, premultiplied};
use crate::views::{area, field, pixels};

// The ring's radius to the middle of its line, and the line's width. The
// ring is larger than a face, so the mark inside it is as large as the
// other parts of the strip.
const RADIUS: f32 = 20.0;
const LINE: f32 = 2.5;

// The width of the mark inside the ring.
const SPAN: f32 = 25.0;

// The fill of the ring, which is the middle green of the mark.
const FILL: Color = Color::from_rgb8(0x93, 0xa8, 0x77);

// The part of the ring that is not filled. The design is white at 16
// percent, and that blend is of sRGB values. The panel's blend is of linear
// light, where this alpha gives the same gray over black.
const TRACK: Color = Color::from_rgba(1.0, 1.0, 1.0, 0.022);

// The room around the ring for its line and the pixel its edge crosses.
const MARGIN: f32 = LINE / 2.0 + 1.0;

/// The box of the ring in a frame this wide, beside a row of this many
/// circles, or beside the text field where the strip draws one.
pub fn at(side: Side, width: f32, field: bool, circles: usize) -> Rectangle {
    let across = RADIUS * 2.0;
    let glass = glass_at(side, width, circles);
    let x = match (side, field, circles) {
        (Side::Left, _, _) => glass.x + glass.width + GAP,
        (Side::Right, true, _) => field::bounds(width).x - GAP - across,
        (Side::Right, false, 0) => glass.x - GAP - across,
        (Side::Right, false, circles) => circles_at(side, width, circles).x - GAP - across,
    };
    area(x, side.middle() - RADIUS, across, across)
}

// The colors of the part of the ring that is not filled and of the part that
// is. A composed page has a track and an accent of its own, because the light
// ones disappear on a pale page.
fn colors(ink: &Ink) -> (Color, Color) {
    match *ink == Ink::black() {
        true => (TRACK, FILL),
        false => (ink.track, ink.accent),
    }
}

/// Draw the ring and the mark in this box.
pub fn draw(frame: &mut canvas::Frame<Renderer>, ink: &Ink, at: Rectangle, ring: Ring) {
    let (track, fill) = colors(ink);
    let density = pixels::density();
    // The picture starts on a whole panel pixel, so each of its pixels
    // covers one of the panel's.
    let snap = |at: f32| ((at - MARGIN) * density).floor() / density;
    let corner = Point::new(snap(at.x), snap(at.y));
    let side = ((RADIUS + MARGIN) * 2.0 * density).ceil() as u32 + 1;
    let shape = Shape {
        side,
        density,
        center: at.center() - corner,
        share: stepped(ring.share, density),
        phase: ring.phase,
        track,
        fill,
    };
    let across = side as f32 / density;
    frame.draw_image(
        area(corner.x, corner.y, across, across),
        canvas::Image::new(picture(shape)).opacity(ring.alpha),
    );
}

// The share in steps of one panel pixel of the ring, so a smaller move draws
// the last picture again. It rounds down, so only a whole copy closes the
// ring.
fn stepped(share: f32, density: f32) -> f32 {
    let steps = (TAU * RADIUS * density).round();
    (share * steps).floor() / steps
}

// What makes two pictures of the mark the same.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Shape {
    // The panel pixels across the picture, and those of one logical pixel.
    side: u32,
    density: f32,
    // The center of the ring from the picture's corner, in logical pixels.
    center: Vector,
    share: f32,
    phase: f64,
    track: Color,
    fill: Color,
}

thread_local! {
    // The last picture. A frame that another motion asked for draws it
    // again, and the renderer uploads it once.
    static LAST: RefCell<Option<(Shape, Handle)>> = const { RefCell::new(None) };
}

fn picture(shape: Shape) -> Handle {
    LAST.with(|last| {
        let mut last = last.borrow_mut();
        if let Some((_, handle)) = last.as_ref().filter(|(drawn, _)| *drawn == shape) {
            return handle.clone();
        }
        let pixels = Bytes::from_owner(shape.rgba());
        let handle = Handle::from_rgba(shape.side, shape.side, pixels);
        *last = Some((shape, handle.clone()));
        handle
    })
}

// One hexagon of the mark, and the pixels it can reach: a pixel whose center
// is outside this box takes nothing from it.
struct Drawn {
    placed: Placed,
    color: [f32; 4],
    corner: Point,
    end: Point,
}

impl Drawn {
    fn new(placed: Placed) -> Self {
        let reach = placed.stroke_width / 2.0 + 0.5;
        let [first, rest @ ..] = &placed.points;
        let (corner, end) = rest.iter().fold((*first, *first), |(corner, end), point| {
            (
                Point::new(corner.x.min(point.x), corner.y.min(point.y)),
                Point::new(end.x.max(point.x), end.y.max(point.y)),
            )
        });
        let reach = Vector::new(reach, reach);
        Self {
            color: premultiplied(placed.fill),
            corner: corner - reach,
            end: end + reach,
            placed,
        }
    }

    fn reaches(&self, pixel: Point) -> bool {
        (self.corner.x..=self.end.x).contains(&pixel.x)
            && (self.corner.y..=self.end.y).contains(&pixel.y)
    }
}

impl Shape {
    // The mark's hexagons on the picture. The brand's own swing at full
    // energy is the 10 percent of the design.
    fn hexagons(&self, center: Point) -> impl Iterator<Item = Placed> {
        let (span, phase) = (SPAN * self.density, self.phase);
        mark::hexagons()
            .iter()
            .map(move |hexagon| hexagon.place(center, span, 1.0, phase))
    }

    // The pixels of the picture, row by row. A pixel measures its distance
    // only from the shapes that can reach it, because the frame thread draws
    // this, and most pixels are near one shape or none.
    fn rgba(&self) -> Vec<u8> {
        let center = Point::ORIGIN + self.center * self.density;
        let hexagons: Vec<Drawn> = self.hexagons(center).map(Drawn::new).collect();
        let (track, fill) = (premultiplied(self.track), premultiplied(self.fill));
        let (radius, half) = (RADIUS * self.density, LINE / 2.0 * self.density);
        let mut pixels = Vec::with_capacity((self.side * self.side * 4) as usize);
        for row in 0..self.side {
            for column in 0..self.side {
                let pixel = Point::new(column as f32 + 0.5, row as f32 + 0.5);
                let from = pixel - center;
                let mut color = [0.0; 4];
                if (from.x.hypot(from.y) - radius).abs() < half + 0.5 {
                    color = over(color, track, covered(self.off_arc(from, 1.0) - half));
                    color = over(color, fill, covered(self.off_arc(from, self.share) - half));
                }
                for hexagon in hexagons.iter().filter(|hexagon| hexagon.reaches(pixel)) {
                    let placed = &hexagon.placed;
                    let edge = off_polygon(&placed.points, pixel) - placed.stroke_width / 2.0;
                    color = over(color, hexagon.color, covered(edge));
                }
                pixels.extend(match color[3] > 0.0 {
                    true => encode(color),
                    false => [0; 4],
                });
            }
        }
        pixels
    }

    // How far a place is from the middle of the ring's line, where the line
    // runs clockwise from the top over this share of the ring. The nearest
    // part of a place past the end is one of the two ends, which gives the
    // line its round caps.
    fn off_arc(&self, from: Vector, share: f32) -> f32 {
        let radius = RADIUS * self.density;
        let turn = (from.x.atan2(-from.y) / TAU).rem_euclid(1.0);
        if share <= 0.0 {
            return f32::INFINITY;
        }
        if share >= 1.0 || turn <= share {
            return (from.x.hypot(from.y) - radius).abs();
        }
        let end = |share: f32| {
            let (sin, cos) = (share * TAU).sin_cos();
            (from.x - radius * sin).hypot(from.y + radius * cos)
        };
        end(0.0).min(end(share))
    }
}

// The share of a pixel inside an edge this many pixels away, where a
// distance under zero is inside.
fn covered(edge: f32) -> f32 {
    (0.5 - edge).clamp(0.0, 1.0)
}

// This color over the ground, on this share of the pixel. Both are linear
// light with the alpha multiplied in.
fn over(ground: [f32; 4], color: [f32; 4], share: f32) -> [f32; 4] {
    let through = 1.0 - color[3] * share;
    std::array::from_fn(|channel| color[channel] * share + ground[channel] * through)
}

// How far a place is from the edge of a convex polygon, under zero inside.
fn off_polygon(points: &[Point; 6], at: Point) -> f32 {
    let mut nearest = f32::INFINITY;
    let (mut left, mut right) = (false, false);
    for (index, start) in points.iter().enumerate() {
        let edge = points[(index + 1) % points.len()] - *start;
        let from = at - *start;
        let along = (from.x * edge.x + from.y * edge.y) / (edge.x * edge.x + edge.y * edge.y);
        let away = from - edge * along.clamp(0.0, 1.0);
        nearest = nearest.min(away.x.hypot(away.y));
        let side = edge.x * from.y - edge.y * from.x;
        left |= side < 0.0;
        right |= side > 0.0;
    }
    match left && right {
        true => nearest,
        false => -nearest,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::views::band;

    const WIDTH: f32 = 1920.0;

    #[test]
    fn the_ring_ends_one_gap_before_the_part_of_the_strip_beside_it() {
        let cases = [
            ("two people", false, 2, circles_at(Side::Right, WIDTH, 2).x),
            ("nobody", false, 0, glass_at(Side::Right, WIDTH, 0).x),
            ("a search", true, 0, field::bounds(WIDTH).x),
            ("a search with people", true, 2, field::bounds(WIDTH).x),
        ];
        for (name, field, circles, beside) in cases {
            let ring = at(Side::Right, WIDTH, field, circles);
            assert_eq!(ring.x + ring.width + GAP, beside, "{name}");
        }
    }

    #[test]
    fn the_ring_is_on_the_line_of_the_strip_and_inside_its_band() {
        let ring = at(Side::Right, WIDTH, false, 2);
        assert_eq!(ring.center_y(), glass_at(Side::Right, WIDTH, 0).center_y());
        assert!(ring.y - LINE / 2.0 > 0.0);
        assert!(ring.y + ring.height + LINE / 2.0 < band::HEIGHT);
    }

    // The ring at this share on a panel of this density, and the pixel this
    // far from its center, in logical pixels.
    fn pixel(density: f32, share: f32, from: (f32, f32)) -> [u8; 4] {
        let middle = RADIUS + MARGIN;
        let shape = Shape {
            side: (middle * 2.0 * density).ceil() as u32,
            density,
            center: Vector::new(middle, middle),
            share,
            phase: 0.0,
            track: TRACK,
            fill: FILL,
        };
        let at = |from: f32| ((middle + from) * density) as usize;
        let start = (at(from.1) * shape.side as usize + at(from.0)) * 4;
        shape.rgba()[start..start + 4].try_into().unwrap()
    }

    #[test]
    fn the_ring_fills_clockwise_from_the_top() {
        let (right, foot, left) = ((RADIUS, 0.0), (0.0, RADIUS), (-RADIUS, 0.0));
        let fill = [0x93, 0xa8, 0x77, 0xff];
        let track = [0xf8, 0xf8, 0xf8, 6];
        let cases = [
            (0.0, [track, track, track]),
            (0.3, [fill, track, track]),
            (0.6, [fill, fill, track]),
            (1.0, [fill, fill, fill]),
        ];
        for density in [1.0, 2.0] {
            for (share, pixels) in cases {
                let drawn = [right, foot, left].map(|from| pixel(density, share, from));
                assert_eq!(drawn, pixels, "{share} at {density}");
            }
        }
    }

    // The picture with every pixel measured from every shape.
    fn plain(shape: &Shape) -> Vec<u8> {
        let center = Point::ORIGIN + shape.center * shape.density;
        let half = LINE / 2.0 * shape.density;
        (0..shape.side)
            .flat_map(|row| (0..shape.side).map(move |column| (column, row)))
            .flat_map(|(column, row)| {
                let pixel = Point::new(column as f32 + 0.5, row as f32 + 0.5);
                let line = |share| covered(shape.off_arc(pixel - center, share) - half);
                let ring = over([0.0; 4], premultiplied(TRACK), line(1.0));
                let ring = over(ring, premultiplied(FILL), line(shape.share));
                let color = shape.hexagons(center).fold(ring, |color, placed| {
                    let edge = off_polygon(&placed.points, pixel) - placed.stroke_width / 2.0;
                    over(color, premultiplied(placed.fill), covered(edge))
                });
                encode(color)
            })
            .collect()
    }

    // The mark as the strip draws it on a panel of this density.
    fn drawn(density: f32, share: f32, phase: f64) -> Shape {
        Shape {
            side: ((RADIUS + MARGIN) * 2.0 * density).ceil() as u32 + 1,
            density,
            center: Vector::new(RADIUS + MARGIN + 0.3, RADIUS + MARGIN + 0.2),
            share,
            phase,
            track: TRACK,
            fill: FILL,
        }
    }

    // The densities of a 768, a 1080, and a 2160 line panel.
    const DENSITIES: [f32; 3] = [768.0 / 1080.0, 1.0, 2.0];

    #[test]
    fn a_pixel_skips_only_the_shapes_that_cannot_reach_it() {
        for density in DENSITIES {
            for share in [0.0, 0.01, 0.06, 0.25, 0.47, 0.5, 0.9, 0.99, 1.0] {
                for phase in [0.0, 0.7, 3.1, 41.9] {
                    let shape = drawn(density, share, phase);
                    assert!(
                        shape.rgba() == plain(&shape),
                        "{share} at {density}, phase {phase}"
                    );
                }
            }
        }
    }

    #[test]
    fn a_move_of_less_than_a_panel_pixel_is_the_same_share() {
        // A ring at density 1 is 126 panel pixels around.
        let cases = [
            (0.0, 0.0),
            (0.5, 63.0),
            (0.503, 63.0),
            (0.51, 64.0),
            (0.9999, 125.0),
        ];
        for (share, steps) in cases {
            assert_eq!(stepped(share, 1.0), steps / 126.0, "{share}");
        }
        for density in DENSITIES {
            assert_eq!(stepped(1.0, density), 1.0, "{density}");
        }
    }

    // The cost of one picture, for a person to run by hand:
    // `cargo test --release --lib -- --ignored --nocapture the_cost_of_a_picture`.
    #[test]
    #[ignore = "it measures and asserts nothing"]
    fn the_cost_of_a_picture() {
        let cost = |density, pixels: fn(&Shape) -> Vec<u8>| {
            let started = std::time::Instant::now();
            for step in 0..200 {
                let shape = drawn(density, 0.5, f64::from(step));
                std::hint::black_box(pixels(&shape));
            }
            started.elapsed() / 200
        };
        for density in DENSITIES {
            let (skipping, all) = (cost(density, Shape::rgba), cost(density, plain));
            eprintln!("density {density:.3}: {skipping:?}, and {all:?} with nothing skipped");
        }
    }

    // The gap between the ring and the mark, and the corner of the picture,
    // show what is under them.
    #[test]
    fn the_picture_is_clear_outside_the_ring_and_between_it_and_the_mark() {
        for from in [(-RADIUS, -RADIUS), (17.5, 0.0), (0.0, -17.5)] {
            assert_eq!(pixel(1.0, 0.5, from)[3], 0, "{from:?}");
        }
        assert_eq!(pixel(1.0, 0.5, (0.0, 0.0))[3], 0xff);
    }

    #[test]
    fn a_pixel_the_edge_crosses_takes_the_share_of_it_inside() {
        for (edge, share) in [(-2.0, 1.0), (-0.5, 1.0), (0.0, 0.5), (0.5, 0.0)] {
            assert_eq!(covered(edge), share, "{edge}");
        }
    }

    // A frame that another motion asked for draws the last picture again.
    #[test]
    fn the_same_mark_is_one_picture() {
        let shape = |share| Shape {
            side: 8,
            density: 1.0,
            center: Vector::new(4.0, 4.0),
            share,
            phase: 0.0,
            track: TRACK,
            fill: FILL,
        };
        let first = picture(shape(0.5)).id();
        assert_eq!(picture(shape(0.5)).id(), first);
        assert_ne!(picture(shape(0.6)).id(), first);
    }

    #[test]
    fn the_mark_at_full_swing_stays_inside_the_ring() {
        let center = Point::ORIGIN;
        let reach = (0..60)
            .flat_map(|second| {
                liken_iced::mark::hexagons()
                    .iter()
                    .map(move |hexagon| hexagon.place(center, SPAN, 1.0, f64::from(second)))
            })
            .flat_map(|placed| {
                placed
                    .points
                    .map(|point| point.distance(center) + placed.stroke_width / 2.0)
            })
            .fold(0.0, f32::max);
        assert!(reach < RADIUS - LINE / 2.0, "{reach}");
    }
}
