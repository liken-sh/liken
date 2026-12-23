// The moves across a series' page outside an episode's row: the series'
// own button row, the wall of stills, the seasons rail beside it, and the
// franchise strips, the stripes of people, the More from strip, and the
// studios under it. `episode.rs` holds the moves inside an episode's row.

use super::{COLUMNS, Focus, Series, seasons};
use crate::catalog::recommend::Kind;
use crate::catalog::{Query, Selection, Source};
use crate::focus::{self, Run};
use crate::screens::franchise::strips::{self, Move};
use crate::screens::movie::{franchise_press, row};
use crate::screens::recommend::Subject;
use crate::screens::wall::Wall;
use crate::screens::{Screen, Step, person, stripes};

impl Series {
    // One press while the button row holds focus. The row is beside the
    // header's text column, over the first row of stills. Up moves no
    // focus, so the press reaches the browser's strip. Down and left
    // return to the still the wall last held, or to the block under the
    // wall where the series has no episodes.
    pub(super) fn on_button(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        match key {
            "enter" if self.telling() == Some(index) => Step::Recommend(Subject {
                library: self.library.clone(),
                id: self.id.clone(),
                kind: Kind::Series,
                title: self.title.clone(),
            }),
            "enter" => match self.buttons().get(index) {
                // A trailer is in no order, so it offers nothing after it.
                Some(row::Button::Trailer) => Step::Play {
                    library: self.library.clone(),
                    selection: Selection::Trailer {
                        id: self.id.clone(),
                    },
                    start: None,
                    next: None,
                    recorded: true,
                },
                _ => Step::Stay,
            },
            "up" => Step::Still,
            "down" | "left" => {
                self.focus = match self.stills.is_empty() {
                    true => self.under_wall(0),
                    false => Focus::Still(self.entered.min(self.stills.len() - 1)),
                };
                self.refoot(source);
                Step::Stay
            }
            _ => {
                self.focus = Focus::Buttons(focus::row(index, self.stops(), key));
                Step::Stay
            }
        }
    }

    pub(super) fn on_still(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        if key != "enter" {
            self.entered = index;
            self.focus = match key {
                "right" => match seasons::onto(self, index) {
                    Some(bar) => Focus::Rail(bar),
                    None => self.moved(index, key),
                },
                _ => self.moved(index, key),
            };
            self.refoot(source);
            return Step::Stay;
        }
        // Select opens the episode's row, which holds the buttons a movie's
        // page holds, so an episode resumes, starts over, and takes a mark
        // the way a film does.
        if index < self.stills.len() {
            self.focus = Focus::Episode(index, 0);
        }
        Step::Stay
    }

    // Where one press inside the wall lands: a still, or the rung under
    // the wall where down leaves the last row.
    fn moved(&self, index: usize, key: &str) -> Focus {
        let runs: Vec<Run> = self.seasons.iter().map(|season| season.run).collect();
        let moved = focus::sectioned(index, &runs, COLUMNS, key);
        match (key, moved == index) {
            ("down", true) => self.under_wall(moved),
            ("up", true) => self.over_wall(moved),
            _ => Focus::Still(moved),
        }
    }

    // The rung over the first row of stills: the first place of the series'
    // own row, which is the trailer or, on a series with none, the mark that
    // recommends it. It is the still itself where the row has neither.
    fn over_wall(&self, index: usize) -> Focus {
        match self.stops() {
            0 => Focus::Still(index),
            _ => Focus::Buttons(0),
        }
    }

    // One press while a bar of the rail holds focus. The foot is read
    // again because a left or a select puts focus back on a still.
    pub(super) fn on_rail(&mut self, bar: usize, key: &str, source: &mut dyn Source) -> Step {
        self.focus = seasons::key(self, bar, key);
        self.refoot(source);
        Step::Stay
    }

    // The rung under the last row of stills: the first franchise strip,
    // then the first stripe, then the More from strip, then the first
    // studio, and the still itself where the page holds none of them.
    fn under_wall(&self, index: usize) -> Focus {
        if let Some((strip, place)) = self.franchises.first() {
            return Focus::Franchise(strip, place);
        }
        match self.stripes.first() {
            Some((stripe, slot)) => Focus::Stripe(stripe, slot),
            None => self.after_stripes().unwrap_or(Focus::Still(index)),
        }
    }

    // The rung under the stripes: the More from strip, then the first
    // studio, and nothing where the page holds neither.
    fn after_stripes(&self) -> Option<Focus> {
        match self.more {
            Some(_) => Some(Focus::More(0)),
            None => self.studios(),
        }
    }

    // The rung over the More from strip: the last stripe, the last
    // franchise strip, or the wall's last still, and nothing where the
    // page holds none of them.
    fn over_more(&self) -> Option<Focus> {
        match (self.stripes.last(), self.franchises.last()) {
            (Some((stripe, slot)), _) => Some(Focus::Stripe(stripe, slot)),
            (None, Some((strip, place))) => Some(Focus::Franchise(strip, place)),
            (None, None) => self.stills.len().checked_sub(1).map(Focus::Still),
        }
    }

    // One press on the More from strip. Select opens a title's page over
    // this one, or the wall of the studio from the See all slot.
    pub(super) fn on_more(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        let Some(more) = &self.more else {
            self.focus = Focus::Still(0);
            return Step::Stay;
        };
        match key {
            "enter" => return more.select(index, source),
            "up" => {
                self.focus = self.over_more().unwrap_or(self.focus);
                self.refoot(source);
            }
            "down" => self.focus = self.studios().unwrap_or(self.focus),
            _ => self.focus = Focus::More(focus::row(index, more.count(), key)),
        }
        Step::Stay
    }

    // The first studio, which the block over the foot moves down onto,
    // and nothing where the series names none.
    fn studios(&self) -> Option<Focus> {
        self.foot.studio(0).map(|_| Focus::Studio(0))
    }

    // One press on a studio. Select opens the wall of every title the
    // catalog holds from that studio, over this page. Up climbs to the
    // last stripe, the last franchise strip, or the wall's last still.
    pub(super) fn on_studio(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        match key {
            "enter" => {
                return match self.foot.studio(index) {
                    Some(name) => Step::Open(Screen::Wall(Box::new(Wall::open(
                        Query::studio(name),
                        source,
                    )))),
                    None => Step::Stay,
                };
            }
            "up" => {
                self.focus = match self.more {
                    Some(_) => Focus::More(0),
                    None => self.over_more().unwrap_or(Focus::Studio(index)),
                };
                self.refoot(source);
            }
            "down" => {}
            _ => {
                let count = self.foot.studios().count();
                self.focus = Focus::Studio(focus::row(index, count, key));
            }
        }
        Step::Stay
    }

    // The rung over the first stripe: the last franchise strip, and the
    // wall's last still where the page holds none.
    fn over_stripes(&self, rung: stripes::Rung) -> Focus {
        if let Some((strip, place)) = self.franchises.last() {
            return Focus::Franchise(strip, place);
        }
        match self.stills.len() {
            0 => Focus::Stripe(rung.0, rung.1),
            count => Focus::Still(count - 1),
        }
    }

    // One press on a franchise strip. A select on the heading opens the
    // franchise's page, and a select on a member opens that member's, the
    // way it does from a film's page.
    pub(super) fn on_franchise(
        &mut self,
        rung: strips::Rung,
        key: &str,
        source: &mut dyn Source,
    ) -> Step {
        if key == "enter" {
            return franchise_press(&self.franchises, rung, source);
        }
        self.focus = match self.franchises.key(rung, key) {
            Move::To((strip, place)) => Focus::Franchise(strip, place),
            Move::Above => match self.stills.len() {
                0 => Focus::Franchise(rung.0, rung.1),
                count => Focus::Still(count - 1),
            },
            Move::Below => match self.stripes.first() {
                Some((stripe, slot)) => Focus::Stripe(stripe, slot),
                None => self
                    .after_stripes()
                    .unwrap_or(Focus::Franchise(rung.0, rung.1)),
            },
        };
        self.refoot(source);
        Step::Stay
    }

    // One press on a stripe. Select opens the person's page, and a
    // name the credits could not resolve opens nothing.
    pub(super) fn on_stripe(
        &mut self,
        rung: stripes::Rung,
        key: &str,
        source: &mut dyn Source,
    ) -> Step {
        if key == "enter" {
            let Some(face) = self.stripes.face(rung) else {
                return Step::Stay;
            };
            if face.contributor.is_empty() {
                return Step::Stay;
            }
            let via = (self.library.clone(), self.id.clone());
            return match person::Person::open_from(
                &self.library,
                &face.contributor,
                Some(&via),
                source,
            ) {
                Some(page) => Step::Open(Screen::Person(Box::new(page))),
                None => Step::Stay,
            };
        }
        if key == "down" && self.stripes.last() == Some((rung.0, 0)) {
            self.focus = self.after_stripes().unwrap_or(self.focus);
            return Step::Stay;
        }
        self.focus = match self.stripes.key(rung, key) {
            Some((stripe, slot)) => Focus::Stripe(stripe, slot),
            // Up from the first stripe returns to the last franchise
            // strip, then to the wall's last row, and stays where the
            // series holds neither.
            None => self.over_stripes(rung),
        };
        self.refoot(source);
        Step::Stay
    }
}
