// The navigation stack and the moves across it. The home page is the
// bottom and never leaves, so the screen is never empty. Open, back,
// home, and search push and pop the screens over it, and each of them
// takes focus off the strip, because the screen under it changed. Only
// the browser holds the stack, so a screen names the screen it opens
// and never pushes one itself.

use super::grounding::ahead;
use super::{Browser, lines};
use crate::art::Art;
use crate::catalog::{Selection, Source};
use crate::screens::{self, Step, loading};
use crate::views::footing::Request;

impl<S: Source, A: Art> Browser<S, A> {
    pub(super) fn top(&self) -> &screens::Screen {
        self.stack.last().unwrap_or(&self.home)
    }

    // Read the screen on top again. The home page goes through the
    // reader, so the read that uncovers it never holds the frame thread.
    pub(super) fn reread_top(&mut self) {
        let Some(top) = self.stack.last_mut() else {
            self.refresh_home();
            return;
        };
        top.reread(&mut self.source);
        self.read_people();
        let Some(top) = self.stack.last_mut() else {
            return;
        };
        top.volume(&*self.store.borrow(), &mut self.biographies);
    }

    // Give the biographies that arrived to the pages that draw them. A page
    // that was left takes nothing. The answer is whether a page changed.
    pub(super) fn landed_biographies(&mut self) -> bool {
        let landed = self.biographies.take();
        let mut changed = false;
        for biography in &landed {
            for screen in &mut self.stack {
                changed |= screen.take_biography(biography);
            }
        }
        changed
    }

    // Give the lines of dialogue that arrived to the search wall that asked
    // for them. A page can cover the wall by then, and back returns to the
    // wall, so it takes them there. The answer is whether the screen drawn
    // now changed.
    pub(super) fn landed_dialogue(&mut self) -> bool {
        let Some(heard) = self.source.heard() else {
            return false;
        };
        let top = self.stack.len();
        let bare = self.top().bare_search();
        let found =
            self.stack
                .iter_mut()
                .enumerate()
                .rev()
                .find_map(|(place, screen)| match screen {
                    screens::Screen::Wall(wall) if wall.search.is_some() => Some((place, wall)),
                    _ => None,
                });
        let changed = match found {
            Some((place, wall)) => wall.hear(heard) && place + 1 == top,
            None => false,
        };
        // An empty wall leaves focus on the field in the strip. The first
        // lines to land on it take the focus, as titles do on the press.
        if bare && !self.top().bare_search() {
            self.leave_strip();
        }
        changed
    }

    // Do what the screen that took the press asked for. Only the browser
    // holds the stack, so a screen names the screen it opens and never
    // pushes one itself.
    pub(super) fn take(&mut self, step: Step) {
        match step {
            Step::Stay | Step::Still => {}
            Step::Ask => self.raise_picker(),
            Step::Recommend(subject) => self.raise_recommend(subject),
            Step::Open(screen) => self.opened(screen),
            Step::Replace(screen) => {
                self.stack.pop();
                self.opened(screen);
            }
            Step::Play {
                library,
                selection,
                start,
                next,
                recorded,
            } => {
                // The press enters the state in the frame it lands in.
                // Nothing downstream is awaited: the request crosses the
                // bus, the operator creates the `Play`, and the pod
                // starts, and none of the three reaches this browser. A
                // choice with no film behind it enters nothing, because
                // no film will ever cover the page. The press enters no
                // lights. They answer the `Player`'s status alone, so a
                // `Play` this browser never asked for dims the page too.
                // The line under the mark is read here, once, so a press
                // on a page and an offer taken off the player's display
                // name the work that starts the same way. An offer taken
                // over a state that still stands under the film renames
                // that state and keeps its clock, because a state entered
                // again would run the page's departure a second time while
                // the film fades into it.
                self.asked_for(match &selection {
                    Selection::Movie { id } if recorded => Some((library.clone(), id.clone())),
                    _ => None,
                });
                if self.request_play(&library, &selection, start, next.as_deref(), recorded) {
                    let page = self.stack.last().unwrap_or(&self.home);
                    let line = loading::line(page, &mut self.source, &library, &selection);
                    match self.loading.as_mut().filter(|state| !state.leaving()) {
                        Some(state) => state.rename(line, self.clock),
                        None => self.loading = Some(loading::Loading::entered(self.clock, line)),
                    }
                }
            }
            // A mark enters no state on the screen. The progress store
            // changes when the progress role records the mark, and the
            // change reaches the pages the way a play's position does.
            Step::Mark {
                library,
                selection,
                mark,
                duration,
            } => self.request_mark(&library, &selection, mark, duration),
            // Pick up here publishes its marks before it asks for the play,
            // so the marks' press is no later than the play's first
            // position, and the play takes the thread from the last of them.
            Step::PickUp {
                library,
                series,
                episodes,
                play,
            } => {
                self.request_pick_up(&library, &series, &episodes);
                self.take(*play);
            }
        }
    }

    // Push a screen, read how far the audience reached in what it draws,
    // and ask for the files it draws off the volume. A screen reaches neither
    // for itself: only the browser holds the audience and the store that
    // resolves a library's root.
    pub(super) fn opened(&mut self, mut screen: screens::Screen) {
        let room = self.audience.room(self.clock);
        let viewers = self.audience.viewers(self.clock);
        screen.read_progress(&mut self.source, &room.here, &viewers);
        screen.read_recommendations(&mut self.source, &room);
        screen.volume(&*self.store.borrow(), &mut self.biographies);
        self.stack.push(screen);
        self.on_strip = false;
        self.turned();
    }

    // Another page is on the screen. The art the last one still waits for would
    // hold up this one's, so the store forgets it.
    fn turned(&mut self) {
        self.pages += 1;
        self.store.get_mut().clear();
    }

    // Ask the store for the ground of the page under the focused item, in
    // the shape and at the size the page draws it. The answer is dropped. The
    // ask is the point: the ground lands in the cache before the page opens.
    pub(super) fn prefetch(&mut self) {
        let top = self.stack.last().unwrap_or(&self.home);
        let (width, height) = self.page;
        let size = iced_winit::core::Size::new(width as f32, height as f32);
        let request = top
            .resting(&mut self.source)
            .and_then(|(library, art, shape)| Request::of(&library, &art, shape, size));
        if let Some(request) = request {
            ahead(self.store.get_mut(), &request);
        }
    }

    // Back pops one descent and re-reads the screen it uncovers,
    // because a change that landed while that screen was covered was
    // folded into the screen that was shown at the time and not into
    // this one. The home page is the one screen that is read only where
    // it is behind, so back to it draws the page a person left at once.
    //
    // At the home page there is nowhere to climb, so back is home: focus
    // returns to the banner. Back never asks for the shade, because a
    // person backing out of a deep page would otherwise darken the
    // screen one press past where they meant to stop. The quiet window
    // brings the shade down, and media-operator answers the power key.
    pub(super) fn back(&mut self) {
        self.on_strip = false;
        if self.stack.pop().is_some() {
            self.turned();
            self.reread_top();
            let top = lines::screen(self.top());
            self.did(format!("went back to {top}"));
            return;
        }
        self.home();
    }

    // Push the search wall over the screen the person is on, so back
    // returns to it. The text seeds the field. The grid shows when the
    // way in was a button and not a keyboard.
    pub(super) fn search(&mut self, text: &str, grid: bool) {
        let screen = screens::wall::searched(text, grid, &mut self.source);
        self.opened(screen);
        self.did(match grid {
            true => "opened the search wall with the keyboard grid",
            false => "opened the search wall with the character typed",
        });
    }

    // Home drops every screen over the home page in one press and then
    // reads the home page the way back landing on it does: only where
    // the page is behind. On the home page there is nothing to drop, and
    // the press puts focus back on the first row.
    pub(super) fn home(&mut self) {
        self.on_strip = false;
        if self.stack.is_empty() {
            if let screens::Screen::Home(home) = &mut self.home {
                home.top();
            }
            self.did("moved focus to the top of the home page");
            return;
        }
        self.stack.clear();
        self.turned();
        self.refresh_home();
        self.did("went to the home page");
    }
}
