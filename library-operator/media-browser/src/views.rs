// The drawing layer: the primitives a screen composes, and the culling
// math they share. The primitives are a wall of art slots, a band across
// the top of a wall, a block of text, a row of buttons, a strip of
// posters and stills at one height with a "see all" slot where a screen
// asks for one, a divider between two runs of a wall, and the scrolled
// stack a page is. A screen chooses which of them it draws and where. No
// primitive reads a kind.
//
// A jump rail of rotated bars at the left of a long wall is one more.
//
// The focus outline, which the browser draws as a layer of its own over
// the screen that holds focus, is one more.
//
// A row a title's page scrolls across, a strip of posters or a stripe of
// headshots, is one more, so the page eases both kinds the same way.
//
// The bar and the status line under a page's playback row, with the marks
// that change the status, are one more.
//
// The small stroke glyphs before the words of a playback button and of a
// mark are one more, so both rows draw from one set.
//
// A fill that has to draw over the images of its layer, such as the plate
// of a pill over a still, is a plate: a picture of one color the renderer
// draws over its bounds.
//
// The text field a person types a search into, and the grid of letters
// a remote with no keyboard picks from, are two more.
//
// A thin line of any primitive goes on whole pixels of the panel through
// the `pixels` module, so it neither disappears nor changes thickness on a
// small TV.
//
// The two lines under a slot are one primitive of their own, the card,
// which the strip and the wall both draw.
//
// A page draws in the layers the `layers` module stacks, because inside
// one layer the renderer draws every mesh, then every image, then every
// text, whatever order the canvas drew them in. That one fact decides
// three rules here: a focus mark strokes outside the slot it marks, art
// the person did not choose dims by the image's own opacity, and a
// backdrop is a layer of its own under everything a screen draws.

pub mod across;
pub mod band;
pub mod banner;
pub mod buttons;
pub mod byline;
pub mod card;
pub mod clip;
pub mod clock;
pub mod curtain;
pub mod divider;
pub mod field;
pub mod footing;
pub mod header;
pub mod icon;
pub mod ink;
pub mod keyboard;
pub mod layers;
pub mod outline;
pub mod people;
pub mod pixels;
pub mod plate;
pub mod progress;
pub mod rail;
pub mod ratings;
pub mod screen;
pub mod scroll;
pub mod stack;
pub mod strip;
pub mod text;
pub mod tiles;
pub mod volume;
pub mod wall;
pub mod watch;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::{Alignment, LineHeight, Shaping};
use iced_winit::core::{Color, Pixels, Point, Rectangle, Size};

use crate::art::{Art, Image, Shown};
use crate::catalog::dialogue::Moment;
use crate::look::{self, Ink, Pen, Typeface};

/// What a primitive reads off one of a screen's items. A screen
/// implements it for the rows it holds, so a wall, a list, and a strip
/// draw the screen's own type and copy nothing.
pub trait Card {
    /// The art path the store resolves, empty where the item has
    /// none.
    fn art(&self) -> &str {
        ""
    }

    /// The library the art path resolves against, empty where every item
    /// of the primitive is in the library the caller names. A person's
    /// works span libraries, so each of those slots names its own.
    fn library(&self) -> &str {
        ""
    }

    /// The name a person reads. A slot whose art has not arrived shows
    /// it.
    fn name(&self) -> &str;

    /// The second line under a headshot in a stripe: the part the person
    /// played.
    fn detail(&self) -> &str {
        ""
    }

    /// The words a card leads with, which a wall of one line draws muted
    /// under every slot.
    fn caption(&self) -> &str {
        self.name()
    }

    /// The caption cut by the shaper at the read to the band the card
    /// draws it in. An item that measures none answers its caption and
    /// takes the band's own clip.
    fn fitted(&self) -> &str {
        self.caption()
    }

    /// The second line of a card, small, faint, and italic under the
    /// first. A person's works put the parts the person played here,
    /// except where every part left is an `as` run: then the character
    /// leads the card and the title and the year stand here. Every wall
    /// that draws one line leaves it empty.
    fn under(&self) -> &str {
        ""
    }

    /// The second line cut to the same band, the way the caption is.
    fn under_fitted(&self) -> &str {
        self.under()
    }

    /// The people who recommended the title to somebody at the screen, by
    /// their `Person` names. A card that has any says so on its first line,
    /// in place of the words it leads with.
    fn by(&self) -> &[String] {
        &[]
    }

    /// Whether the words the card leads with are a film's tagline, which
    /// draws in the italic face. A title draws in the roman one.
    fn leads_with_tagline(&self) -> bool {
        false
    }

    /// The line under the focused slot of a wall, drawn bright: the whole
    /// facts of the row that fit the slot's band.
    fn line_fitting(&self, _fits: &dyn Fn(&str) -> bool) -> &str {
        self.caption()
    }

    /// The moment of the film the card draws in place of the item's art:
    /// the frame a quoted line is said over. Nothing on every other card.
    fn moment(&self) -> Option<&Moment> {
        None
    }

    /// How many episodes of a folded show are current, which a strip
    /// draws as a pill over the still. Zero on every other item.
    fn new_episodes(&self) -> usize {
        0
    }

    /// The height of the item's art as a share of its width, which a strip
    /// draws each slot at. A poster, unless the item says otherwise, and an
    /// episode's still says otherwise.
    fn ratio(&self) -> f32 {
        wall::POSTER
    }

    /// The posters a shelf draws as a mosaic in its slot, each with the
    /// library it resolves against, and empty for every item that draws
    /// one art of its own.
    fn tiles(&self) -> &[(String, String)] {
        &[]
    }

    /// The share of the work a play of it reached, which draws as the bar
    /// along the foot of the art. Nothing on a slot no play names.
    fn watched(&self) -> Option<f32> {
        None
    }

    /// The people watching who have a play of the work, which draw as
    /// faces along the foot of the art. Empty on every slot but a film's,
    /// and while one person or nobody watches.
    fn faces(&self) -> &[crate::audience::Viewer] {
        &[]
    }
}

/// How bright a slot's art draws.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Tone {
    /// The art as it is.
    Full,
    /// The art of a slot the screen drew but the person did not choose,
    /// such as a sibling in a set strip.
    Dimmed,
    /// The art at an opacity a motion states, from 0 clear to 1 as it is.
    At(f32),
}

impl Tone {
    // The opacity the renderer draws the image at. The veil is the image's
    // own opacity and not a fill over it, because every fill of a layer
    // draws under every image of that layer.
    fn opacity(self) -> f32 {
        match self {
            Self::Full => 1.0,
            Self::Dimmed => look::DIM,
            Self::At(opacity) => opacity,
        }
    }
}

/// The order a wall or a strip asks the store for its art in one frame.
/// The store's queue serves the newest request first, so the slot asked
/// for last decodes first. Every slot is asked for from the last to the
/// first, the row ahead of the viewport before the drawn slots, and the
/// focused slot last. The focused poster then decodes first, the rest of
/// the screen follows in reading order, and the row ahead decodes after
/// everything on the screen. Every frame asks again for the art that has
/// not landed, and a repeat request moves to the top of the queue, so
/// each frame keeps this order.
pub(crate) fn asked(
    drawn: std::ops::Range<usize>,
    ahead: std::ops::Range<usize>,
    focus: Option<usize>,
) -> impl Iterator<Item = usize> {
    let focus = focus.filter(|index| drawn.contains(index));
    ahead
        .rev()
        .chain(drawn.rev().filter(move |index| Some(*index) != focus))
        .chain(focus)
}

/// The picture of one card, a face, or one cell of a mosaic.
#[derive(Clone, Copy)]
pub(crate) struct Picture<'a> {
    /// The library the path resolves against.
    pub library: &'a str,
    /// The path of the art file, empty where there is none.
    pub art: &'a str,
    /// The name the slot shows until the art arrives, and where there is
    /// none. Empty where the slot shows no name.
    pub name: &'a str,
}

// Every program draws art through this one function, so one place
// enforces the rule: the store is asked only for a slot that is drawn,
// at the slot's exact pixel size, and never for a row with no art
// path.
pub(crate) fn artwork<A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    store: &mut A,
    picture: Picture<'_>,
    slot: Rectangle,
    tone: Tone,
) {
    let Picture { library, art, name } = picture;
    if !art.is_empty()
        && let Some(image) = store.covered(library, art, slot.width as u32, slot.height as u32)
    {
        // The ground under a dimmed slot is the black one, so a sibling
        // darkens by the same amount whatever art lies behind the slot.
        if tone == Tone::Dimmed {
            frame.fill_rectangle(slot.position(), slot.size(), look::BACKGROUND);
        }
        paint(frame, &image, slot, tone);
        return;
    }

    // The name in an empty frame shrinks with the frame, so a headshot
    // slot fits a whole word per line where a poster slot fits several.
    frame.fill_rectangle(slot.position(), slot.size(), ink.slot);
    if !name.is_empty() {
        crate::views::ink::ink(
            frame,
            label(
                name,
                Point::new(slot.center_x(), slot.center_y()),
                look::DETAIL.min(slot.width / 8.0),
                ink.named,
                Alignment::Center,
                Vertical::Center,
                slot.width - 16.0,
            ),
        );
    }
}

/// The art of one card in its slot: the frame of its moment where it has
/// one, and its own art where it has none or the video has no such frame.
pub(crate) fn pictured<T: Card, A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    store: &mut A,
    library: &str,
    card: &T,
    slot: Rectangle,
) {
    let shown = card
        .moment()
        .map(|moment| store.moment(library, moment, slot.width as u32, slot.height as u32));
    match shown {
        Some(Shown::Ready(image)) => paint(frame, &image, slot, Tone::Full),
        // The slot keeps its ground until the frame lands, because a poster
        // drawn for the moment before would flash.
        Some(Shown::Waiting) => frame.fill_rectangle(slot.position(), slot.size(), ink.slot),
        Some(Shown::Missing) | None => artwork(
            frame,
            ink,
            store,
            Picture {
                library,
                art: card.art(),
                name: card.name(),
            },
            slot,
            Tone::Full,
        ),
    }
}

// The ground the slot shows between two cells of a mosaic.
const CELL_GAP: f32 = 2.0;

/// The four cells of a mosaic in reading order: the slot halved across,
/// less the gap between the halves, and each cell at the poster's own
/// ratio, so a cell crops nothing. The grid centers in the slot where the
/// ratio leaves it a fraction of a pixel short.
pub fn quarters(slot: Rectangle) -> [Rectangle; 4] {
    let width = (slot.width - CELL_GAP) / 2.0;
    let height = width * wall::POSTER;
    let left = slot.x;
    let right = slot.x + width + CELL_GAP;
    let top = slot.y + (slot.height - 2.0 * height - CELL_GAP) / 2.0;
    let bottom = top + height + CELL_GAP;
    [
        area(left, top, width, height),
        area(right, top, width, height),
        area(left, bottom, width, height),
        area(right, bottom, width, height),
    ]
}

/// The picture of one cell of a mosaic, with no art where the shelf holds
/// fewer posters than the grid has cells.
pub(crate) fn cell(tiles: &[(String, String)], index: usize) -> Picture<'_> {
    let (library, art) = match tiles.get(index) {
        Some((library, art)) => (library.as_str(), art.as_str()),
        None => ("", ""),
    };
    Picture {
        library,
        art,
        name: "",
    }
}

// A 2x2 of posters in one slot. Every cell goes through the call one
// poster goes through, so the store decodes a quarter-size poster the way
// it decodes a whole one, and a cell whose art has not landed draws the
// ground an empty slot draws.
pub(crate) fn mosaic<A: Art>(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    store: &mut A,
    tiles: &[(String, String)],
    slot: Rectangle,
    tone: Tone,
) {
    for (index, cell_of) in quarters(slot).into_iter().enumerate() {
        artwork(frame, ink, store, cell(tiles, index), cell_of, tone);
    }
}

// Image draws band by band, each band into its share of the rectangle,
// because the renderer uploads an image of two megabytes or more on a
// later frame, and this client draws no later frame until an event.
fn paint(frame: &mut canvas::Frame<Renderer>, art: &Image, into: Rectangle, tone: Tone) {
    for (band, handle) in art.bands(into) {
        frame.draw_image(band, canvas::Image::new(handle).opacity(tone.opacity()));
    }
}

/// How far the focus mark reaches past the edge of the slot it marks: the
/// stroke's outer edge.
pub const REACH: f32 = look::MARK_GAP + look::MARK;

// How far the center line of the focus stroke sits outside the slot: the
// gap, then half of the stroke, so the stroke's inner edge is the gap
// away from the art.
const OUTSET: f32 = look::MARK_GAP + look::MARK / 2.0;

/// The rectangle the focus stroke follows, outside the slot's own edge. A
/// stroke is a mesh, and every mesh of a layer draws under every image of
/// that layer, so a stroke on the edge would lose its inner half.
pub fn marked(slot: Rectangle) -> Rectangle {
    area(
        slot.x - OUTSET,
        slot.y - OUTSET,
        slot.width + 2.0 * OUTSET,
        slot.height + 2.0 * OUTSET,
    )
}

/// The rectangle a clip has to reach for the focus stroke on a slot to
/// draw whole. The stroke is centered on `marked`'s edge, so a clip of
/// that box cuts the stroke's outer half; this one reaches the gap and
/// the whole stroke.
pub fn clip_marked(slot: Rectangle) -> Rectangle {
    let reach = OUTSET + look::MARK / 2.0;
    area(
        slot.x - reach,
        slot.y - reach,
        slot.width + 2.0 * reach,
        slot.height + 2.0 * reach,
    )
}

/// The bar that marks the current member of a strip: the bottom edge of
/// the focus rectangle alone, so it reads as a place and not as focus.
pub fn underlined(slot: Rectangle) -> Rectangle {
    let around = marked(slot);
    area(
        around.x - look::MARK / 2.0,
        around.y + around.height - look::MARK / 2.0,
        around.width + look::MARK,
        look::MARK,
    )
}

// The focus stroke along this rectangle, in this color: the one mark
// focus takes everywhere, which the browser's outline draws as it travels
// and breathes. No screen strokes a mark of its own.
//
// A rectangle with no height is an underline: a screen answers one where a
// box around the focus would read too heavy, such as a year on a career's
// axis. The bar is what the stroke of that flat rectangle covers, so the
// outline that glides from a box down to it lands on it without a jump.
pub(crate) fn stroke(frame: &mut canvas::Frame<Renderer>, around: Rectangle, color: Color) {
    if let Some(bar) = flat(around) {
        pixels::fill(frame, pixels::level(bar), color);
        return;
    }
    pixels::outline(frame, around, look::MARK, color);
}

// The bar the focus stroke draws for a rectangle with no height: the
// stroke's width tall, centred on the rectangle's `y`, and half the
// stroke's width longer at each end, as a stroke's square corners are.
fn flat(around: Rectangle) -> Option<Rectangle> {
    (around.height <= 0.0).then(|| {
        area(
            around.x - look::MARK / 2.0,
            around.y - look::MARK / 2.0,
            around.width + look::MARK,
            look::MARK,
        )
    })
}

// The underline that marks the current member of a strip, in the same
// color as the focus stroke, so one word of the look says "here".
fn underline(frame: &mut canvas::Frame<Renderer>, ink: &Ink, slot: Rectangle) {
    let bar = underlined(slot);
    pixels::fill(frame, pixels::level(bar), ink.mark);
}

// One canvas text at this size, in the color and the upright face of a pen.
fn label(
    content: &str,
    position: Point,
    size: f32,
    pen: Pen,
    align_x: Alignment,
    align_y: Vertical,
    max_width: f32,
) -> canvas::Text {
    set(
        content,
        position,
        pen.face(size),
        pen.color,
        align_x,
        align_y,
        max_width,
    )
}

// One canvas text with the display's shaping, so every line on the screen
// is set the same way.
fn set(
    content: &str,
    position: Point,
    face: Typeface,
    color: Color,
    align_x: Alignment,
    align_y: Vertical,
    max_width: f32,
) -> canvas::Text {
    canvas::Text {
        content: content.to_string(),
        position,
        color,
        size: Pixels(face.size),
        // A block of text is measured in lines before it is drawn, so
        // the line height is stated in pixels here and not left to the
        // toolkit's ratio.
        line_height: LineHeight::Absolute(Pixels(face.size * text::LEADING)),
        font: face.font,
        align_x,
        align_y,
        max_width,
        shaping: Shaping::Advanced,
    }
}

pub(crate) use liken_iced::screen::rounded;

// A rectangle from its corner and its size, the shape every primitive
// builds its geometry from.
pub(crate) fn area(x: f32, y: f32, width: f32, height: f32) -> Rectangle {
    Rectangle {
        x,
        y,
        width,
        height,
    }
}

// The size of a rectangle, for the fills that take one.
pub(crate) fn extent(area: Rectangle) -> Size {
    Size::new(area.width, area.height)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn slot() -> Rectangle {
        area(100.0, 200.0, 300.0, 450.0)
    }

    #[test]
    fn the_art_is_asked_for_ahead_first_then_backward_then_the_focus() {
        let cases = [
            (0..4, 4..6, Some(1), vec![5, 4, 3, 2, 0, 1]),
            (0..4, 4..4, Some(3), vec![2, 1, 0, 3]),
            (0..4, 4..6, None, vec![5, 4, 3, 2, 1, 0]),
            // A focus outside the drawn slots asks for nothing more.
            (2..4, 4..5, Some(0), vec![4, 3, 2]),
        ];
        for (drawn, ahead, focus, want) in cases {
            let order: Vec<usize> = asked(drawn.clone(), ahead.clone(), focus).collect();
            assert_eq!(order, want, "{drawn:?} {ahead:?} {focus:?}");
        }
    }

    #[test]
    fn the_mark_lies_outside_the_slot_it_marks() {
        let slot = slot();
        let around = marked(slot);
        let inner = look::MARK / 2.0;
        assert!(around.x + inner < slot.x);
        assert!(around.y + inner < slot.y);
        assert!(around.x + around.width - inner > slot.x + slot.width);
        assert!(around.y + around.height - inner > slot.y + slot.height);
    }

    #[test]
    fn the_mark_reaches_no_further_than_its_reach() {
        let slot = slot();
        let around = marked(slot);
        assert_eq!(slot.y - (around.y - look::MARK / 2.0), REACH);
        assert_eq!(around.center_x(), slot.center_x());
    }

    // A flat rectangle draws as a bar the stroke's width tall, centred on
    // its line, and a rectangle with a height draws as a stroke around it.
    #[test]
    fn a_flat_focus_draws_as_a_bar_on_its_line() {
        assert_eq!(
            flat(area(100.0, 460.0, 16.0, 0.0)),
            Some(area(98.0, 458.0, 20.0, look::MARK))
        );
        assert_eq!(flat(slot()), None);
    }

    #[test]
    fn a_mosaic_fills_its_slot_with_four_cells_at_the_posters_ratio() {
        let slot = area(10.0, 20.0, strip::poster_width(), strip::POSTER);
        let cells = quarters(slot);
        for cell in cells {
            assert_eq!(cell.width, (slot.width - CELL_GAP) / 2.0);
            assert_eq!(cell.height, cell.width * wall::POSTER);
        }
        assert_eq!(cells[0].x, slot.x);
        assert_eq!(cells[1].x, cells[0].x + cells[0].width + CELL_GAP);
        assert_eq!(cells[2].x, cells[0].x);
        assert_eq!(cells[3].x, cells[1].x);
        assert_eq!(cells[1].y, cells[0].y);
        assert_eq!(cells[2].y, cells[0].y + cells[0].height + CELL_GAP);
        assert_eq!(cells[3].y, cells[2].y);
        assert_eq!(cells[1].x + cells[1].width, slot.x + slot.width);
    }

    #[test]
    fn a_mosaic_stays_inside_the_slot_it_draws_in() {
        let slot = area(10.0, 20.0, strip::poster_width(), strip::POSTER);
        let cells = quarters(slot);
        let over = cells[0].y - slot.y;
        let under = slot.y + slot.height - (cells[2].y + cells[2].height);
        assert!((0.0..1.0).contains(&over));
        assert!((over - under).abs() < 1e-3);
    }

    #[test]
    fn a_cell_the_shelf_holds_no_poster_for_names_no_art() {
        let tiles = [("screening/films".to_string(), "posters/one.jpg".to_string())];
        let first = cell(&tiles, 0);
        assert_eq!(
            (first.library, first.art),
            ("screening/films", "posters/one.jpg")
        );
        assert!(cell(&tiles, 1).art.is_empty());
        assert!(cell(&[], 0).art.is_empty());
    }

    #[test]
    fn art_the_person_chose_draws_at_full_opacity() {
        assert_eq!(Tone::Full.opacity(), 1.0);
        assert_eq!(Tone::Dimmed.opacity(), look::DIM);
        assert_eq!(Tone::At(0.25).opacity(), 0.25);
    }

    struct Named;

    impl Card for Named {
        fn name(&self) -> &str {
            "A Title"
        }
    }

    #[test]
    fn a_card_states_nothing_but_its_name_unless_it_says_otherwise() {
        assert_eq!(Named.art(), "");
        assert_eq!(Named.library(), "");
        assert_eq!(Named.detail(), "");
        assert_eq!(Named.under(), "");
        assert_eq!(Named.caption(), "A Title");
        assert!(!Named.leads_with_tagline());
        assert_eq!(Named.line_fitting(&|_| false), "A Title");
        assert_eq!(Named.new_episodes(), 0);
        assert_eq!(Named.ratio(), wall::POSTER);
    }
}
