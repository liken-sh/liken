// The ground under the page on top: asked for once a frame, before the page
// draws, so it is the first thing a page asks the store for. The browser
// holds when it was asked for and when it landed, because the page waits in
// black for it, and rises out of the black when it lands.

use iced_winit::core::Rectangle;

use super::Browser;
use crate::art::{Art, Ground, Shape, Shown};
use crate::catalog::Source;
use crate::look;
use crate::screens::Screen;
use crate::views::footing::{Footing, Request};
use crate::views::header;

/// The ground of the page on top, as the store last answered for it.
#[derive(Debug, Default)]
pub(super) struct Grounding {
    held: Option<Held>,
    // What this frame draws on, from the last ask.
    footing: Footing,
}

#[derive(Debug)]
struct Held {
    request: Request,
    shown: Shown<Ground>,
    // Whether the title's logo is on its way. The title is text only where no
    // logo will come, so the words wait for that answer too.
    unnamed: bool,
    // The second of the first ask.
    asked: f64,
    // The second the ground landed after a wait, and nothing for a ground
    // that was ready on the first ask, which does not fade.
    landed: Option<f64>,
}

impl Held {
    // The words of a banner draw at once, on the frame's own fill. The words
    // of a page wait.
    fn words_at(&self) -> f64 {
        match self.request.shape {
            Shape::Card => self.asked,
            Shape::Film | Shape::Series => self.asked + look::WORDS_AFTER,
        }
    }

    fn waits(&self) -> bool {
        self.unnamed || matches!(self.shown, Shown::Waiting)
    }

    fn footing(&self, at: f64) -> Footing {
        let words = !self.waits() || at >= self.words_at();
        match &self.shown {
            Shown::Waiting | Shown::Missing => Footing {
                words,
                ..Footing::black()
            },
            Shown::Ready(ground) => Footing {
                words,
                risen: self.landed.map_or(1.0, |landed| {
                    look::eased(look::share(at - landed, look::RISE))
                }),
                ..Footing::on(ground.clone(), self.request.shape)
            },
        }
    }

    // The second this page next changes with nothing landing: the end of the
    // black, and every frame of the rise.
    fn next_frame(&self, at: f64) -> Option<f64> {
        if self.landed.is_some_and(|landed| at < landed + look::RISE) {
            return Some(at);
        }
        Some(self.words_at()).filter(|due| self.waits() && at < *due)
    }
}

impl Grounding {
    /// What the page on top stands on in this frame.
    pub(super) fn footing(&self) -> &Footing {
        &self.footing
    }

    // Whether this is a banner's card that landed. A banner scrolled off the
    // frame keeps its card and asks for nothing, so the card is there when the
    // banner scrolls back, even where the store let it go.
    fn carded(&self) -> bool {
        self.held.as_ref().is_some_and(|held| {
            held.request.shape == Shape::Card && matches!(held.shown, Shown::Ready(_))
        })
    }

    pub(super) fn next_frame(&self, at: f64) -> Option<f64> {
        self.held.as_ref()?.next_frame(at)
    }

    // Take the store's answer for this request. A ground that landed stays,
    // even where the store let it go, so a page never falls back to black.
    fn take(&mut self, request: Request, shown: Shown<Ground>, unnamed: bool, at: f64) {
        let held = match self.held.take().filter(|held| held.request == request) {
            None => Held {
                request,
                shown,
                unnamed,
                asked: at,
                landed: None,
            },
            Some(mut held) => {
                held.unnamed &= unnamed;
                match (&held.shown, &shown) {
                    (Shown::Ready(_), Shown::Waiting) => held,
                    (Shown::Waiting | Shown::Missing, Shown::Ready(_)) => Held {
                        shown,
                        landed: Some(at),
                        ..held
                    },
                    _ => Held { shown, ..held },
                }
            }
        };
        self.footing = held.footing(at);
        self.held = Some(held);
    }
}

impl<S: Source, A: Art> Browser<S, A> {
    // Ask for the ground of the page on top. The banner's neighbours are
    // asked for once its own ground is there, so a press along it finds them.
    pub(super) fn ask_for_the_ground(&mut self) {
        let bounds = self.bounds();
        self.ground(bounds);
        // The page places its words before it draws them, so it holds the weight
        // of the ink that this frame draws them in.
        let weight = self.grounding.footing.ink.text.weight;
        if let Some(page) = self.stack.last_mut() {
            page.weigh(weight);
        }
    }

    fn ground(&mut self, bounds: Rectangle) {
        let Some(request) = self.top().grounded(bounds, self.clock) else {
            let scrolled = matches!(self.top(), Screen::Home(_));
            if !(scrolled && self.grounding.carded()) {
                self.grounding = Grounding::default();
            }
            return;
        };
        let shown = grounded(self.store.get_mut(), &request);
        let ready = matches!(shown, Shown::Ready(_));
        let unnamed = self.top().logo(bounds).is_some_and(|logo| {
            let (width, height) = logo.size;
            let shown = header::logo(
                self.store.get_mut(),
                &logo.library,
                &logo.art,
                width,
                height,
            );
            matches!(shown, Shown::Waiting)
        });
        self.grounding.take(request, shown, unnamed, self.clock);
        if ready {
            for request in self.top().beside(bounds) {
                ahead(self.store.get_mut(), &request);
            }
        }
    }
}

/// Ask the store for the ground of a page that may open next.
pub(super) fn ahead<A: Art>(store: &mut A, request: &Request) {
    let (width, height) = request.size;
    store.ahead(&request.library, &request.art, width, height, request.shape);
}

// Ask the store for the ground of the page on the screen.
fn grounded<A: Art>(store: &mut A, request: &Request) -> Shown<Ground> {
    let (width, height) = request.size;
    store.ground(&request.library, &request.art, width, height, request.shape)
}
