//! The up-next column. While the arranger has stepped the film back to the
//! left half of the screen, the display draws the next work in this column
//! on the right half, in place of the corner card. It shows the same art and
//! lines as the card: the reason, the title, the detail, and the time the
//! next work would end. Each line is one step larger than on the card,
//! because the column is read from across the room.

use iced::{Color, Point, Rectangle, Size};
use jiff::ZonedDateTime;

use super::{Art, Offer, ends_at};
use crate::canvas::{Anchor, Brush, Canvas, Line, clip};
use crate::{scrubber, theme};

/// The art box, 16:9 and as wide as the column.
pub(super) const ART: Size = Size::new(704.0, 396.0);
/// The top of the art. The focus panel starts under the line box of the
/// clock's end time.
const ART_Y: f32 =
    (theme::MARGIN_Y + theme::LINE_PITCH + theme::type_scale::SMALL + FOCUS_PAD).ceil();
/// The top of each line under the art, with 12 between two line boxes and 8
/// between the reason and the title. The lines are placed from the bottom
/// up: near the credits the scrubber draws the current time under the
/// column's right end, and the focus panel has to end above it. So a new
/// line in the column moves the lines above it up.
const REASON_Y: f32 = (TITLE_Y - 8.0 - theme::type_scale::SMALL).floor();
const TITLE_Y: f32 = (DETAIL_Y - 12.0 - theme::type_scale::TITLE).floor();
const DETAIL_Y: f32 = (ENDS_Y - 12.0 - theme::type_scale::LABEL).floor();
const ENDS_Y: f32 = (FOCUS_BOTTOM - FOCUS_PAD - theme::type_scale::LABEL).floor();
const _: () = assert!(REASON_Y >= ART_Y + ART.height + 18.0);
/// How far the focus panel extends past the column on the left, the right,
/// the top, and the last line.
const FOCUS_PAD: f32 = 16.0;
/// The bottom edge of the focus panel, at the top of the current time.
const FOCUS_BOTTOM: f32 = scrubber::TOP.floor();

/// The column's left edge. The column ends at the right margin.
pub(super) fn left(canvas: &Canvas) -> f32 {
    canvas.right() - ART.width
}

/// Draws the focus panel when `focused`, then the plate, the art, and the
/// lines.
pub(super) fn draw(
    brush: &mut Brush<'_>,
    offer: &Offer,
    focused: bool,
    art: &dyn Art,
    now: &ZonedDateTime,
) {
    let canvas = brush.canvas();
    let x = left(&canvas);
    if focused {
        brush.panel(Rectangle::new(
            Point::new(x - FOCUS_PAD, ART_Y - FOCUS_PAD),
            Size::new(
                ART.width + 2.0 * FOCUS_PAD,
                FOCUS_BOTTOM - ART_Y + FOCUS_PAD,
            ),
        ));
    }
    let plate = Rectangle::new(Point::new(x, ART_Y), ART);
    brush.rect(plate, theme::color::card());
    if let Some(size) = art.next() {
        art.draw(brush, centred(&canvas, plate, size));
    }
    for line in lines(&canvas, offer, now) {
        brush.text(line);
    }
}

/// Centers a picture of `size` on the plate, snapped to the output pixels.
/// The decode keeps the picture's aspect ratio, so a poster is narrower than
/// the plate and leaves plate showing on both sides.
fn centred(canvas: &Canvas, plate: Rectangle, size: Size) -> Rectangle {
    Rectangle::new(
        Point::new(
            canvas.snap(plate.center().x - size.width / 2.0).max(0.0),
            canvas.snap(plate.center().y - size.height / 2.0).max(0.0),
        ),
        size,
    )
}

/// The lines under the art, each clipped to the column's width. A field the
/// offer does not have draws no line, and the other lines keep their rows.
fn lines(canvas: &Canvas, offer: &Offer, now: &ZonedDateTime) -> Vec<Line> {
    let x = left(canvas);
    let room = ART.width;
    let line = |text: &str, y: f32, size: f32, color: Color| {
        Line::new(
            clip(text, size, room),
            Point::new(x, y),
            Anchor::TopLeft,
            size,
            color,
        )
    };
    let mut lines = Vec::new();
    if let Some(reason) = offer.reason.as_deref() {
        lines.push(line(
            &reason.to_uppercase(),
            REASON_Y,
            theme::type_scale::SMALL,
            theme::color::muted(),
        ));
    }
    if let Some(title) = offer.title.as_deref() {
        lines.push(line(
            title,
            TITLE_Y,
            theme::type_scale::TITLE,
            theme::color::text(),
        ));
    }
    if let Some(detail) = offer.detail.as_deref() {
        lines.push(line(
            detail,
            DETAIL_Y,
            theme::type_scale::LABEL,
            theme::color::muted(),
        ));
    }
    if let Some(ends) = ends_at(offer, now) {
        lines.push(line(
            &ends,
            ENDS_Y,
            theme::type_scale::LABEL,
            theme::color::muted(),
        ));
    }
    lines
}

#[cfg(test)]
mod tests {
    use super::*;

    fn offer() -> Offer {
        Offer {
            reason: Some("Next in Harbor Lights · S02".to_string()),
            title: Some("E05 · The Long Tide".to_string()),
            detail: Some("Harbor Lights · S02".to_string()),
            art: None,
            remaining: Some(2700),
        }
    }

    /// 1970-01-01 22:30 UTC.
    fn evening() -> jiff::ZonedDateTime {
        crate::clock::at(22 * 3600 + 30 * 60)
    }

    #[test]
    fn the_column_ends_at_the_right_margin() {
        let canvas = Canvas::default();
        assert_eq!(left(&canvas), 1120.0);
        assert_eq!(left(&canvas) + ART.width, canvas.right());
    }

    /// The clock, the art, and the four lines are one stack in which nothing
    /// covers another part, and the focus panel holds all but the clock.
    #[test]
    fn the_lines_stack_between_the_art_and_the_foot_of_the_panel() {
        let canvas = Canvas::default();
        let lines = lines(&canvas, &offer(), &evening());
        let words: Vec<(&str, f32)> = lines
            .iter()
            .map(|line| (line.content.as_str(), line.at.x))
            .collect();
        assert_eq!(
            words,
            [
                ("NEXT IN HARBOR LIGHTS · S02", 1120.0),
                ("E05 · The Long Tide", 1120.0),
                ("Harbor Lights · S02", 1120.0),
                ("45m · ends at 11:15 pm", 1120.0),
            ]
        );
        let clock_end = theme::MARGIN_Y + theme::LINE_PITCH + theme::type_scale::SMALL;
        assert!(clock_end <= ART_Y);
        assert!(ART_Y + ART.height <= lines[0].at.y);
        for pair in lines.windows(2) {
            assert!(pair[0].at.y + pair[0].size <= pair[1].at.y);
        }
        assert!(lines[3].at.y + lines[3].size + FOCUS_PAD <= FOCUS_BOTTOM);
    }

    /// The time that the film ends is over the column, and near the credits the
    /// current time is under its right end.
    #[test]
    fn the_focus_panel_covers_no_time() {
        let head = ART_Y - FOCUS_PAD;
        let ends = theme::MARGIN_Y + theme::LINE_PITCH + theme::type_scale::SMALL;
        assert!(
            head >= ends,
            "the panel starts at {head}, the end time ends at {ends}"
        );
        let foot = FOCUS_BOTTOM;
        let time = scrubber::TOP;
        assert!(
            foot <= time,
            "the panel ends at {foot}, the time starts at {time}"
        );
    }

    #[test]
    fn the_end_time_reads_like_the_detail() {
        let lines = lines(&Canvas::default(), &offer(), &evening());
        assert_eq!(lines[3].size, theme::type_scale::LABEL);
        assert_eq!(lines[3].color, theme::color::muted());
        assert_eq!(lines[3].size, lines[2].size);
    }

    /// The end time rolls past midnight.
    #[test]
    fn the_end_time_reads_the_wall_clock_plus_the_seconds_that_remain() {
        let late = crate::clock::at(23 * 3600 + 50 * 60);
        let lines = lines(&Canvas::default(), &offer(), &late);
        assert_eq!(lines[3].content, "45m · ends at 12:35 am");
    }

    #[test]
    fn an_offer_with_no_seconds_draws_no_end_time() {
        let offer = Offer {
            remaining: None,
            ..offer()
        };
        let rows: Vec<f32> = lines(&Canvas::default(), &offer, &evening())
            .iter()
            .map(|line| line.at.y)
            .collect();
        assert_eq!(rows, [REASON_Y, TITLE_Y, DETAIL_Y]);
    }

    #[test]
    fn the_title_takes_the_title_type() {
        let canvas = Canvas::default();
        let title = &lines(&canvas, &offer(), &evening())[1];
        assert_eq!(title.size, theme::type_scale::TITLE);
    }

    #[test]
    fn a_narrow_poster_is_centered_on_the_plate() {
        let canvas = Canvas::default();
        let plate = Rectangle::new(Point::new(left(&canvas), ART_Y), ART);
        let bounds = centred(&canvas, plate, Size::new(264.0, 396.0));
        assert_eq!(bounds.position(), Point::new(1340.0, ART_Y));
    }
}
