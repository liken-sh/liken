// The wall: a grid of art slots, each with the card's lines under it, and
// a stroke of the accent outside the one that holds focus. Only the slots
// inside the viewport become geometry, so a wall of five thousand titles
// builds a couple of dozen slots a frame.
//
// The slot ratio, the column count, and the scroll offset are parameters,
// because a wall of posters is 2:3 at six across and a wall of episode
// stills is 16:9 at four across, and the two walls are one primitive. The
// offset lets a page draw one grid for each season of a series inside one
// scrolled region.
//
// Every slot draws at one size, focused or not, so the store decodes each
// slot once and a press redraws from the cache.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::Rectangle;

use super::{Card, area, asked, card, pictured, progress, scroll, text};
use crate::art::Art;
use crate::audience::faces::Faces;
use crate::look::{self, Ink, Pen};

/// The column count of a wall of posters, fixed so focus movement is a function of
/// the index alone and never of the window size.
pub const COLUMNS: usize = 6;

/// The height of a poster slot as a share of its width: the 2:3 portrait
/// that a movie's and a series' primary art is.
pub const POSTER: f32 = 1.5;

/// The height of a still slot as a share of its width: the 16:9 that an
/// episode's own art is.
pub const STILL: f32 = 9.0 / 16.0;

/// The shape of a wall's slots: the height of one as a share of its width,
/// and how many stand across. They go together, because a still at the
/// width of a poster is too small to read from a sofa.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Shape {
    pub ratio: f32,
    pub columns: usize,
}

/// The shape of a wall of posters.
pub const POSTERS: Shape = Shape {
    ratio: POSTER,
    columns: COLUMNS,
};

/// The shape of a wall of episode stills, which a series' page draws too,
/// and of the frames of video on a search wall.
pub const STILLS: Shape = Shape {
    ratio: STILL,
    columns: 4,
};

/// The poster's share of its cell; the rest is the gutter, which holds the
/// mark of a focused slot.
pub const POSTER_SHARE: f32 = 0.84;

// The space between a slot and the line under it, and the space under
// that line before the next row. Both are wider than the mark reaches, so
// no mark ever touches a caption or the row above. They are no wider than
// that needs, because a 1080 screen shows two rows of posters, and the last
// line under the second one has to stand clear of the screen's edge.
const GAP: f32 = 11.0;
const FOOT: f32 = 12.0;

/// The wall's cell measures, derived from the viewport width, the slot
/// ratio, and the column count.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Cells {
    /// One cell's width, a column of the viewport.
    pub width: f32,
    /// One cell's height: the slot, the gap, the caption, and the foot.
    pub height: f32,
    /// The poster slot's width inside the cell.
    pub poster_width: f32,
    /// The poster slot's height: the width at the ratio the caller asked
    /// for.
    pub poster_height: f32,
}

/// The cell measures for a viewport of this width, at this slot ratio,
/// with this many slots across and one caption line under each.
pub fn cells(width: f32, ratio: f32, columns: usize) -> Cells {
    lined(width, ratio, columns, 1)
}

/// The cell measures for a viewport of this width, at this slot ratio,
/// with this many slots across and this many lines under each. Every
/// wall that draws cards asks for two.
pub fn lined(width: f32, ratio: f32, columns: usize, lines: usize) -> Cells {
    let width = width / columns as f32;
    let poster_width = width * POSTER_SHARE;
    let poster_height = poster_width * ratio;
    Cells {
        width,
        height: poster_height + below(lines),
        poster_width,
        poster_height,
    }
}

/// The height a cell keeps under its slot: the gap, this many lines, and
/// the foot.
pub fn below(lines: usize) -> f32 {
    GAP + card::height(lines) + FOOT
}

/// The band a card's lines are cut to at the read: the width of the band
/// [`caption`] draws them in, one cell of a wall of this many columns
/// across this region. The read runs before any frame exists, so the
/// caller passes the region its draw lays the wall out in on
/// [`super::screen::FRAME`]. A band any wider than that cell draws the
/// line centred past both of the cell's edges, and the clip cuts off its
/// first and last letters.
pub fn band(region: Rectangle, columns: usize) -> f32 {
    caption_width(&cells(region.width, POSTER, columns))
}

/// The width of the caption band of one of these cells.
pub fn caption_width(cells: &Cells) -> f32 {
    cells.width - super::strip::CLEAR
}

/// A cell is wider than the art inside it, by the gutter that holds the
/// focus mark. A grid laid out inside a content region would therefore
/// place its art one gutter further in than the heading over it.
/// `columned` returns the grid region that puts the first and the last
/// column's art on the content region's own edges: the content region
/// widened by one gutter at each side.
pub fn columned(region: Rectangle, columns: usize) -> Rectangle {
    let gutter = (1.0 - POSTER_SHARE) / 2.0;
    let width = region.width / (1.0 - 2.0 * gutter / columns as f32);
    let out = (width - region.width) / 2.0;
    area(region.x - out, region.y, width, region.height)
}

/// The poster slot of one index, in viewport space after the scroll.
pub fn slot(cells: &Cells, index: usize, offset: f32, columns: usize) -> Rectangle {
    let column = (index % columns) as f32;
    let row = (index / columns) as f32;
    Rectangle {
        x: column * cells.width + (cells.width - cells.poster_width) / 2.0,
        y: row * cells.height - offset,
        width: cells.poster_width,
        height: cells.poster_height,
    }
}

/// The band one slot's caption draws in: one line, under the slot and
/// inside its own cell, with the space of a strip's captions between it and
/// its neighbour's.
pub fn caption(cells: &Cells, slot: Rectangle) -> Rectangle {
    area(
        slot.center_x() - caption_width(cells) / 2.0,
        slot.y + slot.height + GAP,
        caption_width(cells),
        text::height(1, look::CAPTION),
    )
}

/// The band one slot's second line draws in, under its caption.
pub fn under(cells: &Cells, slot: Rectangle) -> Rectangle {
    card::under(caption(cells, slot))
}

/// The words and the pen one slot's caption draws in: the slot's own
/// line, muted, and the facts of the slot that holds focus, bright. The
/// focused slot draws the whole facts that fit a band this wide, so the
/// caption never cuts inside a fact.
pub fn captioned<'a, T: Card>(ink: &Ink, item: &'a T, focused: bool, width: f32) -> (&'a str, Pen) {
    match focused {
        true => (item.line_fitting(&|line| card::fits(line, width)), ink.text),
        false => (item.caption(), ink.muted),
    }
}

/// The offset that keeps the focused row of a whole wall centered in a
/// viewport this tall.
pub fn scrolled(focus: usize, count: usize, columns: usize, cells: &Cells, height: f32) -> f32 {
    scroll::offset(
        focus / columns,
        scroll::rows(count, columns),
        cells.height,
        height,
    )
}

/// One wall to draw: the items, the focus, the region it draws in, the
/// shape of a slot, and how far its rows have scrolled.
pub struct Grid<'a, T> {
    /// The faces a film's slot draws along the foot of its poster, and
    /// nothing on a wall that draws no film.
    pub faces: Option<&'a Faces>,
    /// The items in draw order.
    pub items: &'a [T],
    /// The focused item's index, or nothing where focus is elsewhere on
    /// the screen.
    pub focus: Option<usize>,
    /// The library the art paths resolve against.
    pub library: &'a str,
    /// The height of a slot as a share of its width.
    pub ratio: f32,
    /// How many slots a row holds.
    pub columns: usize,
    /// How many caption lines stand under each slot, one or two.
    pub lines: usize,
    /// The part of the frame the grid draws in, under the band.
    pub region: Rectangle,
    /// How far the grid's first row has scrolled above the region's top.
    /// It is negative for a grid whose rows start below the top.
    pub offset: f32,
}

/// The space over the first row. It keeps the mark of a focused slot in
/// the first row off the band.
pub const HEAD: f32 = 20.0;

/// Draw one wall. The store is asked for the slots this frame draws and
/// for one row past them, so a scroll's next art decodes before it
/// appears. The slots draw in the order `asked` gives, so the focused
/// poster decodes first and the row past them last.
pub fn draw<T: Card, A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    store: &mut A,
    grid: &Grid<'_, T>,
) {
    let cells = lined(grid.region.width, grid.ratio, grid.columns, grid.lines);
    let range = scroll::visible(
        grid.offset,
        grid.region.height,
        cells.height,
        grid.items.len(),
        grid.columns,
    );

    // One row past the viewport is asked for and not drawn, so a
    // scroll's next art decodes before it appears.
    let ahead = range.end..(range.end + grid.columns).min(grid.items.len());
    for index in asked(range.clone(), ahead, grid.focus) {
        let item = &grid.items[index];
        if !range.contains(&index) {
            let ahead = slot(&cells, index, grid.offset, grid.columns);
            if let Some(moment) = item.moment() {
                let _ = store.moment(
                    library_of(item, grid.library),
                    moment,
                    ahead.width as u32,
                    ahead.height as u32,
                );
            } else if !item.art().is_empty() {
                let _ = store.covered(
                    library_of(item, grid.library),
                    item.art(),
                    ahead.width as u32,
                    ahead.height as u32,
                );
            }
            continue;
        }
        let slot = placed(slot(&cells, index, grid.offset, grid.columns), grid.region);
        pictured(
            frame,
            ink,
            store,
            library_of(item, grid.library),
            item,
            slot,
        );
        progress::draw(frame, ink, item, slot);
        if let Some(faces) = grid.faces {
            progress::faces(frame, item, slot, faces);
        }
        let focused = Some(index) == grid.focus;
        // A card's lines clip to their own bands, and a band's clip does
        // not inherit the wall's, so a line whose band has left the region
        // draws nothing at all, instead of over what stands above the
        // wall.
        let band = caption(&cells, slot);
        if band.y < grid.region.y {
            continue;
        }
        match grid.lines {
            1 => {
                let (content, color) = captioned(ink, item, focused, band.width);
                written(frame, band, content, color);
            }
            _ => card::draw(frame, ink, item, band, grid.faces),
        }
    }
}

/// The slot the focus outline goes around at this grid's scroll, or
/// nothing where focus is elsewhere on the screen. The wall draws no mark
/// of its own.
pub fn focused<T>(grid: &Grid<'_, T>) -> Option<Rectangle> {
    let index = grid.focus.filter(|index| *index < grid.items.len())?;
    let cells = lined(grid.region.width, grid.ratio, grid.columns, grid.lines);
    Some(placed(
        slot(&cells, index, grid.offset, grid.columns),
        grid.region,
    ))
}

// One line centered in its band and clipped to it, so a long title never
// runs off the screen or over the row below.
// The strip draws its captions through this too, so the two read as
// one.
pub(crate) fn written(
    frame: &mut canvas::Frame<Renderer>,
    band: Rectangle,
    content: &str,
    pen: Pen,
) {
    text::centered(frame, content, band, look::CAPTION, pen);
}

// One slot in frame space: its place in the grid, moved to the region's
// corner. The grid's own space starts at zero, and the region says where
// on the frame that space starts.
fn placed(slot: Rectangle, region: Rectangle) -> Rectangle {
    Rectangle {
        x: slot.x + region.x,
        y: slot.y + region.y,
        ..slot
    }
}

// The library one slot's art resolves against: the slot's own where it
// names one, and the grid's otherwise.
fn library_of<'a, T: Card>(item: &'a T, grid: &'a str) -> &'a str {
    match item.library().is_empty() {
        true => grid,
        false => item.library(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::look::Typeface;
    use crate::views::{REACH, marked, underlined};

    // The two walls this screen draws: posters six across, and episode
    // stills four across.
    const WALLS: [(f32, usize); 2] = [(POSTER, COLUMNS), (STILL, 4)];

    // One item of a wall, with a caption of its own and a longer line
    // under focus.
    const NAME: &str = "Specimen 0001";
    const LINE: &str = "Specimen 0001 · 1987 · 1h 37m · PG-13";

    struct Slot;

    impl Card for Slot {
        fn name(&self) -> &str {
            NAME
        }

        fn line_fitting(&self, fits: &dyn Fn(&str) -> bool) -> &str {
            match fits(LINE) {
                true => LINE,
                false => NAME,
            }
        }
    }

    struct Elsewhere(&'static str);

    impl Card for Elsewhere {
        fn name(&self) -> &str {
            "A Title"
        }

        fn library(&self) -> &str {
            self.0
        }
    }

    // The gutter inside a cell means a region flush with the margin puts
    // the art further in than the margin, so the region starts outside it.
    #[test]
    fn the_first_and_last_column_s_art_lands_on_the_content_region_s_edges() {
        for (ratio, columns) in WALLS {
            let content = crate::views::screen::region(area(0.0, 0.0, 1920.0, 1080.0));
            let grid = columned(content, columns);
            let cells = cells(grid.width, ratio, columns);
            let first = slot(&cells, 0, 0.0, columns);
            let last = slot(&cells, columns - 1, 0.0, columns);

            assert!((grid.x + first.x - content.x).abs() < 0.01, "{first:?}");
            assert!(
                (grid.x + last.x + last.width - (content.x + content.width)).abs() < 0.01,
                "{last:?}"
            );
        }
    }

    // A person's wall holds titles from more than one library, and a slot
    // that names its own library resolves its poster there.
    #[test]
    fn a_slot_that_names_a_library_resolves_its_art_there() {
        assert_eq!(
            library_of(&Elsewhere("default/series"), "default/movies"),
            "default/series"
        );
        assert_eq!(
            library_of(&Elsewhere(""), "default/movies"),
            "default/movies"
        );
    }

    #[test]
    fn cells_keep_the_two_three_poster_ratio() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        assert_eq!(cells.width, 320.0);
        assert_eq!(cells.poster_height, cells.poster_width * 1.5);
        assert!(cells.height > cells.poster_height);
    }

    #[test]
    fn a_second_line_makes_the_cell_taller_by_the_smaller_size_it_draws_at() {
        let one = cells(1920.0, POSTER, COLUMNS);
        let two = lined(1920.0, POSTER, COLUMNS, 2);
        assert!((two.height - one.height - text::height(1, look::FACE)).abs() < 1e-3);
        assert!(two.height - one.height < text::height(1, look::CAPTION));
        assert_eq!(two.poster_height, one.poster_height);
    }

    #[test]
    fn a_cards_band_is_the_caption_band_of_the_wall_it_is_cut_for() {
        let region = area(80.0, 200.0, 1700.0, 800.0);
        let cells = cells(region.width, POSTER, COLUMNS);
        let first = slot(&cells, 0, 0.0, COLUMNS);

        assert_eq!(band(region, COLUMNS), caption(&cells, first).width);
        assert!(band(region, 4) > band(region, COLUMNS));
    }

    #[test]
    fn the_second_line_stands_right_under_the_caption() {
        let cells = lined(1920.0, POSTER, COLUMNS, 2);
        let slot = slot(&cells, 0, 0.0, COLUMNS);
        let caption = caption(&cells, slot);
        let under = under(&cells, slot);
        assert_eq!(under.y, caption.y + caption.height);
        assert!((under.center_x() - caption.center_x()).abs() < 0.01);
        assert!(under.width < cells.width);
    }

    #[test]
    fn a_wider_ratio_gives_a_shorter_slot() {
        let stills = cells(1920.0, STILL, COLUMNS);
        assert_eq!(stills.width, 320.0);
        assert_eq!(stills.poster_height, stills.poster_width * 9.0 / 16.0);
        assert!(stills.height < cells(1920.0, POSTER, COLUMNS).height);
    }

    #[test]
    fn fewer_columns_give_a_wider_cell() {
        let four = cells(1920.0, STILL, 4);
        assert_eq!(four.width, 480.0);
        assert!(four.poster_width > cells(1920.0, STILL, COLUMNS).poster_width);
    }

    #[test]
    fn slots_land_in_their_column_and_row() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        let first = slot(&cells, 0, 0.0, COLUMNS);
        assert_eq!(first.y, 0.0);
        let below = slot(&cells, COLUMNS, 0.0, COLUMNS);
        assert_eq!(below.x, first.x);
        assert_eq!(below.y, cells.height);
        let beside = slot(&cells, 1, 0.0, COLUMNS);
        assert_eq!(beside.x, first.x + cells.width);
    }

    #[test]
    fn the_scroll_lifts_every_slot() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        assert_eq!(slot(&cells, 0, 200.0, COLUMNS).y, -200.0);
    }

    #[test]
    fn a_grid_whose_rows_start_below_the_region_takes_a_negative_offset() {
        let cells = cells(1920.0, STILL, 4);
        assert_eq!(slot(&cells, 0, -300.0, 4).y, 300.0);
    }

    #[test]
    fn the_region_moves_every_slot_to_its_own_corner() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        let region = area(60.0, 78.0, 1800.0, 1000.0);
        let first = slot(&cells, 0, 0.0, COLUMNS);
        let placed = placed(first, region);

        assert_eq!(placed.y, 78.0);
        assert_eq!(placed.x, 60.0 + first.x);
    }

    #[test]
    fn every_slot_carries_one_caption_under_it() {
        for (ratio, columns) in WALLS {
            let cells = cells(1920.0, ratio, columns);
            let slot = slot(&cells, 0, 0.0, columns);
            let band = caption(&cells, slot);
            assert_eq!(band.height, text::height(1, look::CAPTION));
            assert!(band.width < cells.width);
            assert!(band.y > slot.y + slot.height);
        }
    }

    #[test]
    fn a_caption_stays_clear_of_the_mark_and_of_the_row_below() {
        for (ratio, columns) in WALLS {
            let cells = cells(1920.0, ratio, columns);
            let slot = slot(&cells, 0, 0.0, columns);
            let band = caption(&cells, slot);
            let below = super::slot(&cells, columns, 0.0, columns);
            assert!(band.y > marked(slot).y + marked(slot).height);
            assert!(band.y + band.height < marked(below).y);
        }
    }

    // A wall at rest on a 1080 screen shows two rows of posters. The last
    // line under the second one ends where it did when the page was drawn,
    // about nine pixels over the edge.
    #[test]
    fn the_lines_of_the_second_row_stand_off_the_foot_of_the_screen() {
        let content = crate::views::screen::region(area(0.0, 0.0, 1920.0, 1080.0));
        let grid = columned(content, COLUMNS);
        let cells = lined(grid.width, POSTER, COLUMNS, 2);
        let last = under(&cells, slot(&cells, COLUMNS, 0.0, COLUMNS));
        let foot = crate::views::band::HEIGHT + HEAD + last.y + last.height;
        assert!(foot <= 1080.0 - 8.5, "the last line ends at {foot}");
    }

    #[test]
    fn a_caption_stays_clear_of_its_neighbours() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        let first = caption(&cells, slot(&cells, 0, 0.0, COLUMNS));
        let next = caption(&cells, slot(&cells, 1, 0.0, COLUMNS));
        let between = next.x - (first.x + first.width);
        assert!((between - super::super::strip::CLEAR).abs() < 0.01);
    }

    // The width of the whole line.
    fn drawn() -> f32 {
        text::measured(LINE, Typeface::regular(look::CAPTION))
    }

    #[test]
    fn the_focused_caption_is_bright_and_carries_the_facts() {
        let (content, color) = captioned(&Ink::black(), &Slot, true, drawn());
        assert_eq!(content, LINE);
        assert_eq!(color, Ink::black().text);
    }

    #[test]
    fn a_focused_caption_wider_than_its_band_gives_facts_up() {
        let (content, _) = captioned(&Ink::black(), &Slot, true, drawn() - 1.0);
        assert_eq!(content, NAME);
    }

    #[test]
    fn every_other_caption_is_muted_and_carries_the_name() {
        let (content, color) = captioned(&Ink::black(), &Slot, false, 0.0);
        assert_eq!(content, NAME);
        assert_eq!(color, Ink::black().muted);
    }

    #[test]
    fn the_head_holds_the_mark_of_the_first_row_off_the_band() {
        const { assert!(HEAD > REACH) };
        const { assert!(GAP > REACH) };
        const { assert!(FOOT > REACH) };
    }

    #[test]
    fn a_whole_wall_scrolls_its_focused_row_to_the_middle() {
        let cells = cells(1920.0, POSTER, COLUMNS);
        assert_eq!(scrolled(0, 60, COLUMNS, &cells, 1080.0), 0.0);
        assert!(scrolled(59, 60, COLUMNS, &cells, 1080.0) > 0.0);
    }

    #[test]
    fn the_underline_is_the_bottom_edge_of_the_mark_and_no_more() {
        let slot = area(100.0, 100.0, 200.0, 300.0);
        let around = marked(slot);
        let bar = underlined(slot);
        assert_eq!(bar.height, look::MARK);
        assert_eq!(bar.y + bar.height / 2.0, around.y + around.height);
        assert!(bar.x < around.x && bar.x + bar.width > around.x + around.width);
        assert!(around.x < slot.x && around.y + around.height > slot.y + slot.height);
    }
}
