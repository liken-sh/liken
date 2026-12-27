// A wall of posters and frames: a search wall that found titles and lines
// of dialogue. Each run is a grid of its own, six posters or four frames
// across, under a divider with its heading, as a series' page stacks its
// seasons. A row never holds both kinds, so every row has one height and
// one caption line, and the eye reads each kind on its own.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::Rectangle;

use super::Wall;
use super::dialogue::Section;
use crate::art::Art;
use crate::audience::faces::Faces;
use crate::look::Ink;
use crate::screens::Item;
use crate::views::wall::{self, Cells};
use crate::views::{area, card, divider, screen, scroll};

impl Section {
    fn rows(&self) -> usize {
        scroll::rows(self.items.len(), self.shape.columns)
    }

    // The height over the run's first row: the divider, and the space that
    // keeps a focused slot's mark off it.
    fn head(&self) -> f32 {
        match self.heading.is_empty() {
            true => 0.0,
            false => divider::HEIGHT + wall::HEAD,
        }
    }
}

/// One run as it is laid out: how far down the wall it starts, and the
/// region and the cells its grid draws in.
pub(super) struct Laid<'a> {
    pub section: &'a Section,
    pub top: f32,
    region: Rectangle,
    cells: Cells,
}

/// The runs laid out one under another. `content` is the part of the screen
/// the rows span, and each grid is widened by its own gutter, so the first
/// frame and the first poster stand on one edge.
pub(super) fn laid(sections: &[Section], content: Rectangle) -> Vec<Laid<'_>> {
    let mut top = 0.0;
    sections
        .iter()
        .map(|section| {
            let region = wall::columned(content, section.shape.columns);
            let cells = wall::lined(
                region.width,
                section.shape.ratio,
                section.shape.columns,
                card::LINES,
            );
            let laid = Laid {
                section,
                top,
                region,
                cells,
            };
            top += section.head() + section.rows() as f32 * cells.height;
            laid
        })
        .collect()
}

impl Laid<'_> {
    /// The grid of this run on a wall that has scrolled this far.
    pub fn grid<'a>(&self, items: &'a [Item], focus: usize, scrolled: f32) -> wall::Grid<'a, Item> {
        let run = self.section.items.clone();
        wall::Grid {
            faces: None,
            focus: run.contains(&focus).then(|| focus - run.start),
            items: &items[run],
            library: "",
            ratio: self.section.shape.ratio,
            columns: self.section.shape.columns,
            lines: card::LINES,
            region: self.region,
            offset: scrolled - self.top - self.section.head(),
        }
    }

    /// The box the run's divider draws in, or nothing for a run with no
    /// heading.
    pub fn divider(&self, content: Rectangle, scrolled: f32) -> Option<Rectangle> {
        (!self.section.heading.is_empty()).then(|| {
            area(
                content.x,
                content.y + self.top - scrolled,
                content.width,
                divider::HEIGHT,
            )
        })
    }

    fn end(&self) -> f32 {
        self.top + self.section.head() + self.section.rows() as f32 * self.cells.height
    }
}

/// How far the wall scrolls to rest with the focused row in the middle of
/// its region, inside the ends of the wall.
pub(super) fn scrolled(laid: &[Laid<'_>], focus: usize, height: f32) -> f32 {
    let end = laid.last().map_or(0.0, Laid::end);
    let Some(run) = laid.iter().find(|run| run.section.items.contains(&focus)) else {
        return 0.0;
    };
    let row = (focus - run.section.items.start) / run.section.shape.columns;
    let middle = run.top + run.section.head() + (row as f32 + 0.5) * run.cells.height;
    (middle - height / 2.0).clamp(0.0, (end - height).max(0.0))
}

/// The next focus. Left and right walk the whole order, as they do on a wall
/// of one grid. Up and down move by a row, and from the edge of a run they
/// cross to the slot under or over the same place on the screen.
pub(super) fn step(sections: &[Section], focus: usize, key: &str) -> usize {
    let last = sections.last().map_or(0, |section| section.items.end - 1);
    let Some(here) = sections
        .iter()
        .position(|section| section.items.contains(&focus))
    else {
        return focus.min(last);
    };
    let section = &sections[here];
    let columns = section.shape.columns;
    let (row, column) = (
        (focus - section.items.start) / columns,
        (focus - section.items.start) % columns,
    );
    let at = |section: &Section, row: usize, column: usize| {
        (section.items.start + row * section.shape.columns + column).min(section.items.end - 1)
    };
    // The column of another run that stands over the middle of this slot.
    let across = |other: &Section| (2 * column + 1) * other.shape.columns / (2 * columns);
    match key {
        "left" => focus.saturating_sub(1),
        "right" => (focus + 1).min(last),
        "up" if row > 0 => focus - columns,
        "up" => match here.checked_sub(1).map(|over| &sections[over]) {
            Some(over) => at(over, over.rows() - 1, across(over)),
            None => focus,
        },
        "down" if row + 1 < section.rows() => at(section, row + 1, column),
        "down" => match sections.get(here + 1) {
            Some(under) => at(under, 0, across(under)),
            None => focus,
        },
        _ => focus,
    }
}

impl Wall {
    // The part of the screen the rows of a mixed wall span.
    fn content(&self, bounds: Rectangle) -> Rectangle {
        let region = super::region(bounds, self.under_band(), self.slots.shape());
        let content = screen::region(bounds);
        area(content.x, region.y, content.width, region.height)
    }

    /// How far a mixed wall has scrolled when it comes to rest.
    pub(super) fn mixed_rest(&self, bounds: Rectangle) -> f32 {
        let content = self.content(bounds);
        let laid = laid(self.sections(), content);
        scrolled(&laid, self.standing(), content.height)
    }

    /// The focused slot of a mixed wall at rest.
    pub(super) fn mixed_box(&self, bounds: Rectangle) -> Option<Rectangle> {
        let rest = self.mixed_rest(bounds);
        laid(self.sections(), self.content(bounds))
            .iter()
            .find_map(|run| wall::focused(&run.grid(&self.slots.items, self.standing(), rest)))
    }

    pub(super) fn draw_mixed<A: Art>(
        &self,
        frame: &mut canvas::Frame<Renderer>,
        store: &mut A,
        bounds: Rectangle,
        faces: &Faces,
        at: f64,
    ) {
        let content = self.content(bounds);
        let offset = self.scroll.toward(self.mixed_rest(bounds), at);
        let over = content.y + content.height;
        for run in laid(self.sections(), content) {
            wall::draw(
                frame,
                &Ink::black(),
                store,
                &wall::Grid {
                    faces: Some(faces),
                    ..run.grid(&self.slots.items, self.standing(), offset)
                },
            );
            // A heading that has scrolled to the band is left out whole,
            // because its words do not clip to the wall.
            if let Some(divider) = run.divider(content, offset)
                && divider.y >= content.y - wall::HEAD
                && divider.y < over
            {
                divider::draw(frame, &Ink::black(), divider, run.section.heading);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sections() -> Vec<Section> {
        [
            ("", 0..2, wall::POSTERS),
            ("Dialogue", 2..9, wall::STILLS),
            ("Plots", 9..20, wall::POSTERS),
        ]
        .into_iter()
        .map(|(heading, items, shape)| Section {
            heading,
            items,
            shape,
        })
        .collect()
    }

    #[test]
    fn a_press_crosses_from_one_run_to_the_same_place_in_the_next() {
        let cases = [
            // Two posters over four frames.
            (0, "down", 2),
            (1, "down", 3),
            (2, "up", 0),
            (3, "up", 1),
            (5, "up", 1),
            // Inside the frames, and into a shorter last row.
            (3, "down", 7),
            (5, "down", 8),
            // Four frames over six posters.
            (6, "down", 9),
            (8, "down", 12),
            (9, "up", 6),
            (14, "up", 8),
            (15, "up", 9),
            // Left and right walk through every run.
            (1, "right", 2),
            (2, "left", 1),
            (19, "right", 19),
            (0, "left", 0),
            (0, "up", 0),
            (19, "down", 19),
            (4, "enter", 4),
        ];
        for (from, key, to) in cases {
            assert_eq!(step(&sections(), from, key), to, "{from} {key}");
        }
    }

    #[test]
    fn the_focused_row_rests_in_view_with_its_divider() {
        let content = area(80.0, 200.0, 1_760.0, 880.0);
        let sections = sections();
        let laid = laid(&sections, content);
        assert_eq!(scrolled(&laid, 0, content.height), 0.0);
        for (run, first) in laid.iter().zip([0, 2, 9]) {
            let rest = scrolled(&laid, first, content.height);
            let divider = run.divider(content, rest);
            assert!(divider.is_none_or(|divider| divider.y >= content.y));
            let grid = wall::Grid {
                items: &[(); 1][..],
                faces: None,
                focus: Some(0),
                library: "",
                ratio: run.section.shape.ratio,
                columns: run.section.shape.columns,
                lines: card::LINES,
                region: run.region,
                offset: rest - run.top - run.section.head(),
            };
            let slot = wall::focused(&grid).unwrap();
            assert!(slot.y >= content.y);
            assert!(slot.y + slot.height <= content.y + content.height);
        }
    }

    #[test]
    fn the_first_slot_of_every_run_stands_on_one_edge() {
        let sections = sections();
        let content = area(80.0, 200.0, 1_760.0, 880.0);
        for run in laid(&sections, content) {
            let left = run.region.x + wall::slot(&run.cells, 0, 0.0, run.section.shape.columns).x;
            assert!((left - content.x).abs() < 0.5, "{left}");
        }
    }
}
