// The focus outline: one stroke over the screen, the strip, or the picker,
// whichever holds focus. When a press moves focus, the outline travels
// from where it is drawn to the box the new focus answers, and the rows
// under it scroll to rest on the same press. While focus rests, the
// outline breathes. The browser holds the outline, because only the
// browser knows which layer holds focus and when the page under it
// changed; every screen, from the home page to a title's page, answers
// where its focus is and draws no mark of its own.
//
// A press that changes the page, such as opening a title or going back,
// is not a move across one page, so the outline lands on the new page's
// focus at once.

use iced_winit::core::{Color, Rectangle};

use super::Browser;
use crate::art::{Art, Shape};
use crate::catalog::Source;
use crate::look::{self, Ink};
use crate::motion::Outline;
use crate::screens::Screen;
use crate::views;
use crate::views::curtain::Head;

/// The layer of the frame that holds focus, which the outline draws over.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Layer {
    Screen,
    Strip,
    Picker,
}

/// Where focus is: the rectangle the stroke follows, the layer that holds
/// focus, and the page under it, counted by the browser's moves across the
/// stack.
#[derive(Debug, Clone, Copy, PartialEq)]
pub(super) struct Target {
    pub(super) around: Rectangle,
    pub(super) layer: Layer,
    page: u64,
}

impl Target {
    // Whether the outline travels from this focus to that one: both on one
    // page, and both on the picker or both off it. The strip stands over
    // every page, so a move between the strip and the page under it is a
    // move on one page. The picker is a question over the page, so the
    // outline lands on it, and back off it, at once.
    fn travels_to(&self, next: &Target) -> bool {
        self.page == next.page && (self.layer == Layer::Picker) == (next.layer == Layer::Picker)
    }
}

/// The outline as one frame draws it.
#[derive(Debug, Clone, Copy, PartialEq)]
pub(super) struct Drawn {
    pub(super) around: Rectangle,
    pub(super) color: Color,
    pub(super) layer: Layer,
}

impl<S: Source, A: Art> Browser<S, A> {
    // The frame every screen draws in: the window, at the logical size.
    pub(super) fn bounds(&self) -> Rectangle {
        views::area(0.0, 0.0, self.page.0 as f32, self.page.1 as f32)
    }

    // Where focus is now, at rest: the focused tile or link of a picker
    // while one is up, the strip's target while the strip holds focus, and
    // the screen's own answer otherwise. Nothing under the shade, and
    // nothing while the loading curtain covers the page, because the
    // outline draws over the page's layer and the curtain draws inside it.
    pub(super) fn target(&self) -> Option<Target> {
        if self.asleep() || self.loading.is_some() {
            return None;
        }
        let bounds = self.bounds();
        let asking = match (self.picker_layer(), self.recommend_layer()) {
            (Some(picker), _) => Some(picker.focused(bounds)),
            (None, Some(picker)) => Some(picker.focused(bounds)),
            (None, None) => None,
        };
        let (around, layer) = match asking {
            Some(around) => (Some(around), Layer::Picker),
            None if self.on_strip => (
                self.strip().and_then(|strip| strip.focused(bounds.width)),
                Layer::Strip,
            ),
            None if self.waits() => (None, Layer::Screen),
            None => (self.top().marked(bounds), Layer::Screen),
        };
        around.map(|around| Target {
            around: match layer {
                Layer::Screen => around,
                Layer::Strip | Layer::Picker => views::marked(around),
            },
            layer,
            page: self.pages,
        })
    }

    // Whether a title's page still draws in black with no block on it, so
    // there is nothing for an outline to go around.
    fn waits(&self) -> bool {
        self.top().titled() && !self.grounding.footing().words
    }

    // Follow where focus and the scrolls of the screen on top are now. A
    // press passes its pace, and the outline and the scrolls travel there;
    // with no press they snap, because a re-read, a resize, or a page that
    // changed is not a move a person made. The answer is the second the
    // last motion ends.
    pub(super) fn follow(&mut self, pace: Option<f64>) -> f64 {
        let at = self.clock;
        let bounds = self.bounds();
        let top = self.stack.last_mut().unwrap_or(&mut self.home);
        let mut rests = top.follow(bounds, at, pace);
        let target = self.target();
        self.outline = match (self.outline.take(), target) {
            (_, None) => None,
            (Some((mut outline, from)), Some(to)) => {
                match pace {
                    Some(pace) if from.travels_to(&to) => outline.travel(to.around, at, pace),
                    _ if outline.to() != to.around => outline = Outline::still(to.around),
                    _ => {}
                }
                rests = rests.max(outline.ends());
                Some((outline, to))
            }
            (None, Some(to)) => Some((Outline::still(to.around), to)),
        };
        rests
    }

    // The outline this second draws: where it travels, in the color its
    // breath gives it. A focus that moved since the last follow, such as on
    // a resize between a tick and its frame, draws where it is now.
    pub(super) fn drawn(&self) -> Option<Drawn> {
        let target = self.target()?;
        let around = match &self.outline {
            Some((outline, _)) if outline.to() == target.around => outline.at(self.clock),
            _ => target.around,
        };
        Some(Drawn {
            around,
            color: look::breathed(&self.ink_under(target.layer), self.breath.level(self.clock)),
            layer: target.layer,
        })
    }

    // The colors of what the outline stands on: the page of a title, and black
    // for every other screen and for a picker, which covers the page. The
    // outline of the home page's banner goes around the card, on the black
    // beside it.
    fn ink_under(&self, layer: Layer) -> Ink {
        match layer {
            Layer::Strip => self.strip_ink(),
            Layer::Screen if self.top().titled() => self.grounding.footing().ink,
            Layer::Screen | Layer::Picker => Ink::black(),
        }
    }

    // The colors of the strip: what reads on the art of a title's page, or on
    // the page once its art has scrolled away, and the light ones on the black
    // of every other screen.
    pub(super) fn strip_ink(&self) -> Ink {
        let bounds = self.bounds();
        let footing = self.grounding.footing();
        let (shape, rise) = match self.top() {
            Screen::Movie(page) => (Shape::Film, page.rise(bounds, self.clock)),
            Screen::Series(page) => (Shape::Series, page.rise(bounds, self.clock)),
            _ => return Ink::black(),
        };
        footing.strip_at(shape, rise, bounds.height)
    }

    // The second the outline or a scroll next changes, or nothing under
    // the shade or a film.
    pub(super) fn outline_frame(&self, at: f64) -> Option<f64> {
        if self.asleep() || self.refresh.covered() {
            return None;
        }
        self.breath.next_frame(at, self.target().is_some())
    }
}
