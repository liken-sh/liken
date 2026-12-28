// The series page's front layer: the header at the top of the frame, and
// the wall of episode stills in the region under it. The header holds
// while focus is on the wall, because it carries the focused episode's
// line, its plot, and its playback row, and the wall scrolls inside its own region, clipped
// to it, so no still and no divider draws over the header. While focus
// is on a row under the seasons, the header rises out of the frame and
// the region rises with its foot, up to the line under the browser's
// strip, so the rows take the frame and still never cross the header.
//
// The page's view, at the end of this file, stacks the page's ground, this
// layer, and the loading state's layer.

use crate::audience::faces::Faces;
use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::{Element, Point, Rectangle, Theme, mouse};

use super::super::franchise::strips::Place;
use super::super::stripes::Face;
use super::super::{Drawing, Item};
use super::layout::{self, Layout};
use super::{COLUMNS, Focus, Series, Still, seasons};
use crate::art::Art;
use crate::clock::Time;
use crate::look;
use crate::views::across::Across;
use crate::views::curtain::{Curtain, Head, Layer};
use crate::views::footing::Footing;
use crate::views::{area, card, divider, people, rail, strip, text, wall};
use crate::views::{ink, layers};

// The header: its blocks, and where its playback row stands.
mod header;

pub(super) use header::{marked, marks, row_at, status, status_line, under};

/// The page's front layer as one canvas.
pub struct Page<'a, A> {
    /// What the page stands on, which holds the colors it draws with.
    pub footing: &'a Footing,
    /// The series the page is about.
    pub series: &'a Series,
    /// The store the logo and the stills come from.
    pub store: &'a RefCell<A>,
    /// The faces a film's poster draws along its foot.
    pub faces: &'a Faces,
    /// Whether the loading state has lifted the logo off the page, so the
    /// head leaves its box empty.
    pub lifted: bool,
    /// Whether the page holds focus, or the browser's strip over it does.
    pub held: bool,
    /// The second this frame draws, which the scrolls ease on.
    pub at: f64,
    /// The wall clock's reading, which an episode's row names its end
    /// time from.
    pub now: Time,
}

impl<A: Art> canvas::Program<Infallible, Theme, Renderer> for Page<'_, A> {
    type State = ();

    fn draw(
        &self,
        _state: &Self::State,
        renderer: &Renderer,
        _theme: &Theme,
        bounds: Rectangle,
        _cursor: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        let series = self.series;
        let ink = &self.footing.ink;
        // The page's focus while the page holds it, and none while the
        // browser's strip does, so a focused bar, mark, or member draws as
        // focused only while the outline is on the page.
        let focus = self.held.then_some(series.focus);
        let mut frame = canvas::Frame::new(renderer, bounds.size());
        let store = &mut *self.store.borrow_mut();

        // The header and the wall move together: the header rises out of
        // the frame by the lift the ease has reached at this second, and
        // the wall's region rises with the header's foot.
        let rest = placed(series, bounds);
        let lift = series.lift.toward(rest.lift, self.at);
        let wall = rest.at(lift);

        // A rising header shows only under the line the page shows its
        // blocks under, so it never draws under the browser's strip.
        // `ink::under` holds its text there too, because a line of text
        // keeps the clip of its own band.
        let raised = area(bounds.x, bounds.y - lift, bounds.width, bounds.height);
        let shown = layout::head_shown(bounds, lift, series.head().foot);
        ink::under(shown.y, || {
            crate::views::clip::within(&mut frame, shown, |frame| {
                self.header(frame, store, raised, shown, focus);
            });
        });

        let Placed {
            whole,
            region,
            inset,
            ..
        } = wall;
        let bands = &wall.layout.bands;
        let width = region.width - 2.0 * inset;
        let offset = series.scroll.toward(rest.offset, self.at);

        // The stills draw under the band a held divider keeps, and the
        // dividers over their own clip, because the renderer draws every
        // image of a layer over every fill of it, and a still that reached
        // the band would cross the divider's rule.
        // The clips cut the art at the top of the wall, and `ink::under`
        // keeps every caption and heading under it too, because a line of
        // text keeps the clip of its own band and would draw over the
        // header.
        let under_dividers = layout::stills(region);
        ink::under(under_dividers.y, || {
            crate::views::clip::within(&mut frame, under_dividers, |frame| {
                for (season, band) in bands.iter().enumerate() {
                    if band.shows(offset, region.height) {
                        wall::draw(
                            frame,
                            ink,
                            store,
                            &stills(series, &wall, season, offset, focus),
                        );
                    }
                }
            });
        });

        let dividers = area(region.x + inset, region.y, width, region.height);
        ink::under(region.y, || {
            crate::views::clip::within(&mut frame, region, |frame| {
                for (season, band) in series.seasons.iter().zip(bands) {
                    if !band.shows(offset, region.height) {
                        continue;
                    }
                    divider::tight(
                        frame,
                        ink,
                        layout::divider_box(dividers, band, offset),
                        &season.name,
                    );
                }

                if let Some(top) = wall.layout.empty {
                    let at = Point::new(region.x + inset, region.y + top - offset);
                    text::line(frame, EMPTY, at, look::FACTS, ink.muted, width);
                }

                // Each row draws at the scroll its own ease has reached at
                // this second, toward the place this frame's focus rests it at.
                for (index, row) in rows(series, &wall, offset, focus).into_iter().enumerate() {
                    let scroll = series.rows.at(index, row.scrolled(), self.at);
                    let line = captions_line(row.region(), region.y);
                    ink::under(line, || {
                        row.at(scroll).faced(self.faces).draw(frame, ink, store);
                    });
                }

                let (at, width) = foot_at(&wall, offset);
                series.foot.draw(frame, ink, at, width);
            })
        });

        let bars = layout::rail(whole);
        crate::views::clip::within(&mut frame, layout::rail_clip(bars), |frame| {
            let focus = match focus {
                Some(Focus::Rail(bar)) => Some(bar),
                _ => None,
            };
            // The bars stand on the page's own color, so each is a whole
            // plate and no page shows through it.
            rail::draw_at(
                frame,
                bars,
                &series.bars,
                focus,
                RAIL.0,
                RAIL.1,
                look::slot(),
            );
        });

        vec![frame.into_geometry()]
    }
}

/// The line a series with no episodes draws where its wall would be. The
/// scan reads an episode only from a file whose name carries its number,
/// so a folder of unnumbered files holds no episodes for the browser.
pub(super) const EMPTY: &str =
    "The scan found no episode files with a number such as S02E05 in this series' folder.";

/// The side the seasons rail stands at, and how its bars fit the region.
pub(super) const RAIL: (rail::Side, rail::Fit<'static>) = (rail::Side::Right, rail::Fit::Fitted);

/// The wall's measures at these bounds: the region the rail and the wall
/// share, the region the wall keeps beside the rail, how far the rows
/// under the stills stand in from the region's edges, the layout of the
/// seasons and the rows, and how far the wall scrolls to rest with focus
/// in view.
pub(super) struct Placed {
    pub(super) whole: Rectangle,
    pub(super) region: Rectangle,
    inset: f32,
    layout: Layout,
    pub(super) offset: f32,
    pub(super) lift: f32,
}

impl Placed {
    /// The same wall with the header lifted this far: the regions move
    /// with the foot of the header, which is where a frame part way
    /// through an ease draws them. The rail keeps its height, so its bars
    /// keep the fit they were counted for.
    pub(super) fn at(&self, lift: f32) -> Self {
        let by = lift - self.lift;
        Self {
            whole: area(
                self.whole.x,
                self.whole.y - by,
                self.whole.width,
                self.whole.height,
            ),
            region: layout::lifted(self.region, by),
            inset: self.inset,
            layout: self.layout.clone(),
            offset: self.offset,
            lift,
        }
    }

    // The same wall scrolled this far down its region.
    fn scrolled(self, offset: f32) -> Self {
        Self { offset, ..self }
    }
}

/// The line no text of a row may reach above, for a row that draws in
/// this box under a region that starts at `top`. A row whose top has
/// scrolled past the region's top shows only part of its posters or
/// headshots, so it draws none of its text: names under pictures that
/// are cut away would read as a row of their own.
pub(super) fn captions_line(row: Rectangle, top: f32) -> f32 {
    match row.y < top {
        true => row.y + row.height,
        false => top,
    }
}

/// The top left of the foot at the wall's scroll, and its width: under
/// the stills' own inset, so the studios start where the stills do.
fn foot_at(placed: &Placed, offset: f32) -> (Point, f32) {
    (
        Point::new(
            placed.region.x + placed.inset,
            placed.region.y + placed.layout.foot - offset,
        ),
        placed.region.width - 2.0 * placed.inset,
    )
}

/// The box of one studio on the foot at the wall's resting scroll, or
/// nothing past the last.
pub(super) fn studio_box(series: &Series, placed: &Placed, index: usize) -> Option<Rectangle> {
    let (at, width) = foot_at(placed, placed.offset);
    series
        .foot
        .placed(at, width, series.weight)
        .get(index)
        .copied()
}

/// The part of the wall's whole region the stills draw in: the
/// rail takes the right edge of the region, and the stills keep the rest.
pub(super) fn stills_region(whole: Rectangle, bars: &[rail::Bar]) -> Rectangle {
    rail::beside_at(whole, bars, RAIL.0)
}

/// The wall of this series at these bounds, at rest.
pub(super) fn placed(series: &Series, bounds: Rectangle) -> Placed {
    let head = series.head().foot;
    let whole = layout::region(bounds, head);
    let region = stills_region(whole, &series.bars);
    let cells = wall::lined(region.width, wall::STILL, COLUMNS, card::LINES);
    let inset = (cells.width - cells.poster_width) / 2.0;
    let layout = Layout::of(
        &series.seasons,
        cells,
        series.franchises.bands().len(),
        series.stripes.bands().len(),
        series.more.is_some(),
        series
            .foot
            .height(region.width - 2.0 * inset, series.weight),
    );
    let rest = layout.rest(
        seasons::standing(series),
        &series.seasons,
        bounds.height,
        head,
    );
    Placed {
        whole,
        region,
        inset,
        layout,
        offset: 0.0,
        lift: 0.0,
    }
    .at(rest.lift)
    .scrolled(rest.offset)
}

/// The grid of one season's stills at this scroll down of the wall, with
/// focus where `focus` puts it. The band a held divider keeps stands over
/// the stills' own region, so it counts as content the wall has scrolled
/// past.
pub(super) fn stills<'a>(
    series: &'a Series,
    wall: &Placed,
    season: usize,
    offset: f32,
    focus: Option<Focus>,
) -> wall::Grid<'a, Still> {
    let run = series.seasons[season].run;
    let band = wall.layout.bands[season];
    let region = layout::stills(wall.region);
    wall::Grid {
        faces: None,
        items: &series.stills[run.first..run.first + run.count],
        focus: match focus {
            Some(Focus::Still(index)) if index >= run.first && index < run.first + run.count => {
                Some(index - run.first)
            }
            _ => None,
        },
        library: &series.library,
        ratio: wall::STILL,
        columns: COLUMNS,
        lines: card::LINES,
        offset: offset + (region.y - wall.region.y) - band.rows_top,
        region,
    }
}

/// The rows the wall scrolls across, in the page's order: the franchise
/// strips, then the stripes of people, then the More from strip, at this
/// scroll down and with focus where `focus` puts it.
pub(super) fn rows<'a>(
    series: &'a Series,
    wall: &Placed,
    offset: f32,
    focus: Option<Focus>,
) -> Vec<Across<'a, Item, Face>> {
    let Placed { region, inset, .. } = *wall;
    let place = |top: f32, height: f32| {
        area(
            region.x + inset,
            region.y + top - offset,
            region.width - 2.0 * inset,
            height,
        )
    };
    let mut rows = Vec::new();
    let franchises = series
        .franchises
        .bands()
        .iter()
        .zip(&wall.layout.franchises);
    for (index, (band, top)) in franchises.enumerate() {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &band.members,
            current: band.current,
            kept: None,
            focus: match focus {
                Some(Focus::Franchise(strip, Place::Member(member))) if strip == index => {
                    Some(member)
                }
                _ => None,
            },
            heading: &band.heading,
            library: &series.library,
            last: None,
            lines: card::LINES,
            headed: matches!(
                focus,
                Some(Focus::Franchise(strip, Place::Heading)) if strip == index
            ),
            weight: series.weight,
            region: place(*top, layout::strip_height()),
            scroll: None,
        }));
    }
    let stripes = series.stripes.bands().iter().zip(&wall.layout.stripes);
    for (index, (band, top)) in stripes.enumerate() {
        rows.push(Across::Stripe(people::Stripe {
            people: &band.faces,
            focus: match focus {
                Some(Focus::Stripe(stripe, slot)) if stripe == index => Some(slot),
                _ => None,
            },
            heading: band.heading,
            library: &series.library,
            region: place(*top, people::HEIGHT),
            scroll: None,
        }));
    }
    if let (Some(more), Some(top)) = (&series.more, wall.layout.more) {
        rows.push(Across::Strip(strip::Strip {
            faces: None,
            room: None,
            members: &more.members,
            current: None,
            kept: None,
            focus: match focus {
                Some(Focus::More(index)) => Some(index),
                _ => None,
            },
            heading: &more.heading,
            library: &series.library,
            last: Some(more.last()),
            lines: card::LINES,
            headed: false,
            weight: series.weight,
            region: place(top, layout::strip_height()),
            scroll: None,
        }));
    }
    rows
}

/// The box the series' logo draws in at these bounds, which is where the
/// loading state starts the logo's move. The header stands at the top of
/// the frame whatever the wall under it has scrolled to.
pub fn head(bounds: Rectangle) -> Rectangle {
    area(
        crate::views::screen::region(bounds).x,
        bounds.y + layout::LOGO,
        layout::LOGO_WIDTH,
        layout::LOGO_HEIGHT,
    )
}

// The page as the browser draws it: its ground, this front layer, and the
// loading state's layer over both.
impl Series {
    /// The view: the header and the wall over the ground the page stands on,
    /// and the ground again over both while the loading state runs. The dim of
    /// the room and the curtain's front are the frame's own layers over this
    /// one.
    pub fn view<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        faces: &'a Faces,
        drawing: Drawing<'a>,
    ) -> Element<'a, Infallible, Theme, Renderer> {
        let Drawing {
            footing,
            curtain,
            held,
            at,
            now,
        } = drawing;
        layers::Page {
            footing,
            head: self,
            at,
            front: Page {
                footing,
                series: self,
                store,
                faces,
                lifted: curtain.is_some(),
                held,
                at,
                now,
            },
            over: curtain.map(|curtain| self.curtain(store, footing, curtain, at)),
        }
        .view()
    }

    /// The curtain's front layer, which the frame draws over the dim.
    pub fn front<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        footing: &'a Footing,
        curtain: Curtain<'a>,
        at: f64,
    ) -> Element<'a, Infallible, Theme, Renderer> {
        layers::front(self.curtain(store, footing, curtain, at))
    }

    // The loading state's layer for this page. Both the ground under the dim
    // and the logo over it are drawn from it, so the two read the same title,
    // ground, and clock.
    fn curtain<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        footing: &'a Footing,
        curtain: Curtain<'a>,
        at: f64,
    ) -> Layer<'a, A> {
        Layer {
            library: &self.library,
            footing,
            at,
            logo: &self.logo,
            name: &self.title,
            store,
            head: self,
            curtain,
        }
    }
}

impl Head for Series {
    fn head(&self, bounds: Rectangle) -> Rectangle {
        head(bounds)
    }

    fn rise(&self, bounds: Rectangle, at: f64) -> f32 {
        layout::rise(
            self.lift.toward(placed(self, bounds).lift, at),
            self.head().foot,
            bounds.height,
        )
    }
}

#[cfg(test)]
mod tests;
