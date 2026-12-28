// The series page's header: the logo or the title, the facts, the ratings,
// the focused episode's line and plot, and the playback row under the plot
// with its bar. The row is there while focus is on the wall too, so nothing
// moves when focus goes to it. The header draws no focus mark: `row_at` and
// `status_line` answer where the row and its marks stand, and the browser's
// outline goes around the focused button or mark there.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::{Point, Rectangle};

use super::super::layout::{self, COLUMN};
use super::super::{Focus, Series, Still, row, watch};
use super::Page;
use crate::art::Art;
use crate::look;
use crate::screens::facts;
use crate::views::{area, buttons, byline, curtain, header, ratings, screen, text, watch as line};

/// The top left of the playback row at these bounds.
pub(crate) fn row_at(series: &Series, bounds: Rectangle) -> Point {
    Point::new(screen::region(bounds).x, bounds.y + series.head().play)
}

/// The marks the row draws while `focus` is on the page, in order. The ones
/// after the first draw only while the row holds focus.
pub(crate) fn marks(series: &Series) -> Vec<line::Mark<'_>> {
    let marks = series.after_the_buttons();
    let count = match series.on_the_row() || series.focused().is_none() {
        true => marks.len(),
        false => series.raised(),
    };
    marks
        .into_iter()
        .take(count)
        .map(|(_, mark)| mark)
        .collect()
}

/// Which of the marks holds focus, counted from the first after the buttons.
pub(crate) fn marked(series: &Series, focus: Focus) -> Option<usize> {
    series
        .after_the_buttons()
        .iter()
        .position(|(stop, _)| *stop == focus)
}

/// What stands after the buttons of the row, and the bar under it, which is
/// the width of the text column.
pub(crate) fn status_line<'a>(
    series: &Series,
    status: &'a watch::Status,
    marks: &'a [line::Mark<'a>],
    focus: Option<usize>,
    ends: &'a str,
) -> line::Line<'a> {
    let still = series.focused();
    line::Line {
        share: watch::share(still.and_then(|still| still.progress.as_ref())),
        status: &status.words,
        finished: status.finished,
        people: &[],
        marks,
        focus,
        weight: series.weight,
        width: match still {
            Some(_) => COLUMN,
            None => 0.0,
        },
        row: line::Row {
            after: row::reach(&series.buttons()),
            marks: series.raised(),
            ends,
            most: COLUMN,
            status: line::Stands::OnTheRow,
        },
    }
}

/// The status of the episode the header shows, and no words on a series with
/// no episodes.
pub(crate) fn status(series: &Series) -> watch::Status {
    series.focused().map_or(
        watch::Status {
            words: String::new(),
            finished: false,
        },
        Still::status,
    )
}

/// The foot of the playback row that starts at `at`.
pub(crate) fn under(at: Point) -> Point {
    Point::new(at.x, at.y + buttons::HEIGHT)
}

impl<A: Art> Page<'_, A> {
    // The header's blocks, from the logo down to the row. Every block is cut to
    // its own lines and has one place, so a long title, a long line, or a long
    // plot never pushes the header past its height. `shown` is the part of the
    // frame the header shows at its lift. The logo's own clip keeps to it,
    // because a clip made inside another takes its own bounds and not the part
    // the two share.
    pub(super) fn header(
        &self,
        frame: &mut canvas::Frame<Renderer>,
        store: &mut A,
        bounds: Rectangle,
        shown: Rectangle,
        focus: Option<Focus>,
    ) {
        let series = self.series;
        let ink = &self.footing.ink;
        let head = series.head();
        let left = screen::region(bounds).x;
        let at = |top: f32| Point::new(left, bounds.y + top);

        let logo = super::head(bounds);
        let title = area(logo.x, logo.y, COLUMN, logo.height)
            .intersection(&shown)
            .unwrap_or(area(logo.x, shown.y, 0.0, 0.0));
        crate::views::clip::within(frame, title, |frame| {
            header::title(
                frame,
                self.footing,
                store,
                &header::Title {
                    stands: Vertical::Center,
                    library: &series.library,
                    logo: &series.logo,
                    name: &series.title,
                    at: logo,
                    decode: curtain::logo_decode(bounds),
                    width: COLUMN,
                    lifted: self.lifted,
                },
            );
        });

        ratings::draw(frame, ink, &series.ratings, at(layout::RATINGS));
        byline::paged(frame, ink, &series.told.by, at(head.by), COLUMN, self.faces);

        let ends = series.ends(self.now);
        let status = status(series);
        let marks = marks(series);
        let marked = focus.and_then(|focus| marked(series, focus));
        let line = status_line(series, &status, &marks, marked, &ends);

        let (name, aired, plot) = match series.focused() {
            Some(still) => (
                still.facts.as_str(),
                still.aired.as_str(),
                still.plot.as_str(),
            ),
            None => ("", "", series.plot.as_str()),
        };
        // A row with a start to resume has no room for the status, which then
        // follows the runtime and the air date.
        let aired = match line.says_status() || status.words.is_empty() {
            true => aired.to_string(),
            false => facts::joined(&[aired, &status.words]),
        };
        // Each line is cut to one line with an ellipsis, so it never ends on a
        // comma.
        for (content, top, pen) in [
            (series.facts.as_str(), layout::FACTS, ink.muted),
            (name, head.episode, ink.text),
            (&aired, head.aired, ink.muted),
        ] {
            let content = text::measured_cut(content, pen.face(look::FACTS), COLUMN);
            text::line(frame, &content, at(top), look::FACTS, pen, COLUMN);
        }
        text::block(
            frame,
            plot,
            at(head.plot),
            look::PLOT,
            ink.text,
            COLUMN,
            layout::PLOT_LINES,
        );

        let play = row_at(series, bounds);
        buttons::draw(frame, &row::Button::drawn(&series.buttons()), play);
        line::draw(frame, ink, &line, under(play), self.faces);
    }
}
