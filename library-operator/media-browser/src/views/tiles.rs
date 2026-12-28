// The tiles of the people a picker offers: one circle per person, in rows
// that each stand in the middle of the frame. A household fits one row. More
// people than a row holds take as many rows as they need, about as long as
// each other, and a picker shows at most three of them, the ones around the
// focus. The placement and the moves are pure functions of the count and of
// the width of the frame, so they are tested with numbers and no window.

use std::ops::Range;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Point, Rectangle};

use super::{REACH, area, screen, text};
use crate::audience::faces::Face;
use crate::look::{self, Ink};

/// The side of the square one tile's circle draws in.
pub const CIRCLE: f32 = 160.0;

/// The side of the face inside one tile: the circle less the chosen ring
/// that strokes its rim. The ring is a stroke, and the renderer draws
/// every stroke of a canvas under every image of it, so a face as wide as
/// the tile would cover the ring.
pub const FACE: f32 = CIRCLE - 2.0 * look::MARK;

/// The least space between two circles, which is the room that the focus mark
/// takes on both sides of one.
pub const GAP: f32 = 2.0 * REACH;

// The distance from one tile to the next in a row that has the room for it.
// It gives a name of two words the room to draw whole. The tiles of a long
// row, or of a row on a narrow frame, stand closer to fit it.
const PITCH: f32 = 240.0;

// The least space between the names of two tiles side by side.
const CLEAR: f32 = 14.0;

/// The space between a circle and the name under it.
pub const NAME_GAP: f32 = 16.0;

/// The most tiles in one row. A narrow frame holds fewer.
pub const COLUMNS: usize = 8;

/// The most rows a picker shows at once.
pub const ROWS: usize = 3;

// The space between the words under one row and the circles of the next.
const ROW_GAP: f32 = 24.0;

// The size of the letter inside a circle.
const LETTER: f32 = 64.0;

/// Where a picker draws its tiles: how many there are, the top of the first
/// row, the height of the words under a circle, the tile that keeps its row in
/// view, and the width of the frame.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Tiles {
    pub count: usize,
    pub words: f32,
    pub focus: usize,
    pub width: f32,
}

impl Tiles {
    fn pitch(&self) -> f32 {
        CIRCLE + NAME_GAP + self.words + ROW_GAP
    }

    // The room a row has across the frame, between the side margins.
    fn room(&self) -> f32 {
        self.width - 2.0 * screen::MARGIN_X
    }

    // The most tiles in one row of this frame: as many as fit at the least
    // distance.
    fn columns(&self) -> usize {
        ((self.room() / (CIRCLE + GAP)) as usize).clamp(1, COLUMNS)
    }

    /// The distance from one tile of a row to the next.
    pub fn apart(&self) -> f32 {
        PITCH.min(self.room() / self.long() as f32)
    }

    /// The band the name under one tile draws in: the distance to the next
    /// tile, less the space that keeps two long names apart.
    pub fn name(&self, tile: Rectangle) -> Rectangle {
        let width = self.apart() - CLEAR;
        area(
            tile.center_x() - width / 2.0,
            tile.y + tile.height + NAME_GAP,
            width,
            text::height(1, look::CAPTION),
        )
    }

    /// The height of the rows a picker shows, the words of the last one
    /// included. A picker of nobody keeps the height of one row.
    pub fn height(&self) -> f32 {
        let shown = self.rows().clamp(1, ROWS);
        shown as f32 * self.pitch() - ROW_GAP
    }

    /// The tiles of the rows in view: the first rows, until focus is under
    /// them.
    pub fn shown(&self) -> Range<usize> {
        let first = self.first();
        let start = self.row(first).start;
        let end = self.row(first + ROWS - 1).end;
        start..end
    }

    fn first(&self) -> usize {
        self.row_of(self.focus).saturating_sub(ROWS - 1)
    }

    /// The square one tile's circle draws in, for rows that start at `top`.
    /// A tile of a row out of view answers a place over or under the rows
    /// in view, and [`Self::shown`] leaves it out.
    pub fn tile(&self, bounds: Rectangle, top: f32, index: usize) -> Rectangle {
        let at = self.row_of(index);
        let across = self.across(index);
        area(
            bounds.center_x() + across * self.apart() - CIRCLE / 2.0,
            top + (at as f32 - self.first() as f32) * self.pitch(),
            CIRCLE,
            CIRCLE,
        )
    }

    // How many rows the tiles take, and the tiles of one of them. The rows are
    // filled evenly, so nine people stand as five and four and never as eight
    // and one.
    fn rows(&self) -> usize {
        self.count.div_ceil(self.columns())
    }

    fn long(&self) -> usize {
        self.count.div_ceil(self.rows().max(1)).max(1)
    }

    fn row(&self, index: usize) -> Range<usize> {
        let long = self.long();
        (index * long).min(self.count)..((index + 1) * long).min(self.count)
    }

    fn row_of(&self, tile: usize) -> usize {
        tile / self.long()
    }

    // How far a tile's centre is from the middle of the frame, in tiles.
    fn across(&self, tile: usize) -> f32 {
        let row = self.row(self.row_of(tile));
        (tile - row.start.min(tile)) as f32 - (row.len().max(1) - 1) as f32 / 2.0
    }

    /// Where an arrow goes from the tile in focus: along its row, or to the
    /// tile of the next row that is nearest over or under it. Nothing where
    /// down leaves the last row, because the link is under it.
    pub fn moved(&self, key: &str) -> Option<usize> {
        let tile = self.focus;
        let at = self.row_of(tile);
        let here = self.row(at);
        match key {
            "left" => Some(tile.saturating_sub(1).max(here.start)),
            "right" => Some((tile + 1).min(here.end.saturating_sub(1))),
            "up" if at > 0 => Some(self.nearest(self.row(at - 1))),
            "down" => {
                let under = self.row(at + 1);
                (!under.is_empty()).then(|| self.nearest(under))
            }
            _ => Some(tile),
        }
    }

    fn nearest(&self, row: Range<usize>) -> usize {
        let from = self.across(self.focus);
        row.min_by(|one, other| {
            let away = |tile: &usize| (self.across(*tile) - from).abs();
            away(one).total_cmp(&away(other))
        })
        .unwrap_or(self.focus)
    }
}

/// The square a face draws in: [`FACE`] across, centred in the tile.
pub fn picture(tile: Rectangle) -> Rectangle {
    let inset = (tile.width - FACE) / 2.0;
    area(tile.x + inset, tile.y + inset, FACE, FACE)
}

/// Draw one tile: the person's face or their letter, cut at [`FACE`], the
/// ring where they are chosen, and what to call them in the band of its name.
pub fn draw(
    frame: &mut canvas::Frame<Renderer>,
    at: Rectangle,
    face: Face<'_>,
    called: &str,
    name: Rectangle,
    chosen: bool,
) {
    let centre = Point::new(at.center_x(), at.center_y());
    let radius = at.width / 2.0;
    frame.fill(&canvas::Path::circle(centre, radius), look::slot());
    if chosen {
        frame.stroke(
            &canvas::Path::circle(centre, radius - look::MARK / 2.0),
            canvas::Stroke::default()
                .with_color(Ink::black().mark)
                .with_width(look::MARK),
        );
    }
    match face {
        Face::Picture(image) => {
            for (band, handle) in image.bands(picture(at)) {
                frame.draw_image(band, canvas::Image::new(handle));
            }
        }
        Face::Letter(letter) => text::shown(
            frame,
            &letter,
            area(
                at.x,
                at.center_y() - text::height(1, LETTER) / 2.0,
                at.width,
                text::height(1, LETTER),
            ),
            LETTER,
            Ink::black().text,
        ),
    }
    text::centered(frame, called, name, look::CAPTION, Ink::black().text);
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::look::Typeface;

    const FRAME: Rectangle = Rectangle {
        x: 0.0,
        y: 0.0,
        width: 1920.0,
        height: 1080.0,
    };

    fn tiles(count: usize, focus: usize) -> Tiles {
        Tiles {
            count,
            words: 29.0,
            focus,
            width: FRAME.width,
        }
    }

    #[test]
    fn people_stand_in_rows_of_about_one_length() {
        let cases: [(usize, &[usize]); 7] = [
            (1, &[1]),
            (5, &[5]),
            (8, &[8]),
            (9, &[5, 4]),
            (13, &[7, 6]),
            (17, &[6, 6, 5]),
            (24, &[8, 8, 8]),
        ];
        for (count, lengths) in cases {
            let tiles = tiles(count, 0);
            let found: Vec<usize> = (0..tiles.rows()).map(|at| tiles.row(at).len()).collect();
            assert_eq!(found, lengths, "{count}");
        }
    }

    #[test]
    fn every_tile_in_view_is_inside_the_side_margins() {
        for count in 1..=30 {
            let tiles = tiles(count, 0);
            for index in tiles.shown() {
                let at = tiles.tile(FRAME, 200.0, index);
                let name = tiles.name(at);
                assert!(name.x >= 100.0, "{index} of {count}");
                assert!(name.x + name.width <= 1820.0, "{index} of {count}");
                assert!(at.y + at.height <= 200.0 + tiles.height(), "{index}");
            }
        }
    }

    // The frames of a 16:9, a 4:3, a 5:4, and a portrait screen, and the most
    // people in one row of each.
    const FRAMES: [(f32, usize); 4] = [(1920.0, 8), (1440.0, 7), (1350.0, 6), (1080.0, 5)];

    #[test]
    fn the_tiles_fit_a_frame_of_every_shape_with_room_for_the_mark() {
        for (width, columns) in FRAMES {
            let frame = Rectangle { width, ..FRAME };
            for count in 1..=14 {
                let tiles = Tiles {
                    width,
                    ..tiles(count, 0)
                };
                assert_eq!(tiles.shown(), 0..count, "{count} at {width}");
                assert!(tiles.long() <= columns, "{count} at {width}");
                assert!(tiles.apart() >= CIRCLE + GAP, "{count} at {width}");
                for index in 0..count {
                    let at = tiles.tile(frame, 200.0, index);
                    let name = tiles.name(at);
                    for band in [at, name] {
                        assert!(band.x >= screen::MARGIN_X, "{index} of {count} at {width}");
                        assert!(
                            band.x + band.width <= width - screen::MARGIN_X,
                            "{index} of {count} at {width}"
                        );
                    }
                }
            }
        }
    }

    #[test]
    fn a_narrow_frame_keeps_as_many_people_in_a_row_as_fit() {
        for (width, columns) in FRAMES {
            let of = |count| Tiles {
                width,
                ..tiles(count, 0)
            };
            assert_eq!(of(columns).rows(), 1, "{width}");
            assert_eq!(of(columns + 1).rows(), 2, "{width}");
            assert_eq!(of(columns).moved("down"), None, "{width}");
            assert!(of(columns + 1).moved("down").is_some(), "{width}");
        }
    }

    // The names of a household, which stand in one row or in two short ones.
    #[test]
    fn a_name_of_two_words_draws_whole_and_clear_of_the_next() {
        let face = Typeface::regular(look::CAPTION);
        for count in [2, 5, 7, 9] {
            let tiles = tiles(count, 0);
            let band = tiles.name(tiles.tile(FRAME, 200.0, 0));
            for name in ["Hedwig Zimmermann", "Eleni Papadopoulou", "Celeste Moreau"] {
                assert_eq!(text::measured_cut(name, face, band.width), name);
            }
            let next = tiles.name(tiles.tile(FRAME, 200.0, 1));
            assert!(next.x - (band.x + band.width) >= CLEAR - 0.01, "{count}");
        }
    }

    #[test]
    fn each_row_stands_in_the_middle_of_the_frame() {
        let tiles = tiles(9, 0);
        for (first, last) in [(0, 4), (5, 8)] {
            let first = tiles.tile(FRAME, 200.0, first);
            let last = tiles.tile(FRAME, 200.0, last);
            assert_eq!(first.x, FRAME.width - last.x - last.width);
            assert_eq!(first.y, last.y);
        }
    }

    // Nine people stand as five over four, so each of the four is under the
    // gap between two of the five.
    #[test]
    fn an_arrow_goes_along_a_row_or_to_the_nearest_tile_of_the_next() {
        let cases = [
            (0, "left", Some(0)),
            (0, "right", Some(1)),
            (4, "right", Some(4)),
            (5, "left", Some(5)),
            (8, "right", Some(8)),
            (0, "up", Some(0)),
            (0, "down", Some(5)),
            (4, "down", Some(8)),
            (8, "up", Some(3)),
            (6, "down", None),
        ];
        for (tile, key, to) in cases {
            assert_eq!(tiles(9, tile).moved(key), to, "{key} from {tile}");
        }
    }

    #[test]
    fn a_fourth_row_comes_into_view_when_focus_reaches_it() {
        let shown = |focus| tiles(30, focus).shown();
        assert_eq!(shown(0), 0..24);
        assert_eq!(shown(23), 0..24);
        assert_eq!(shown(24), 8..30);
        let last = tiles(30, 24);
        assert_eq!(last.tile(FRAME, 200.0, 8).y, 200.0);
    }

    #[test]
    fn a_picker_of_nobody_keeps_the_height_of_a_row() {
        assert_eq!(tiles(0, 0).height(), tiles(1, 0).height());
        assert!(tiles(0, 0).shown().is_empty());
        assert_eq!(tiles(0, 0).moved("right"), Some(0));
        assert_eq!(tiles(0, 0).moved("down"), None);
    }
}
