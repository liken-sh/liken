// A movie's page. The backdrop draws full bleed under the text, and the
// page reads down: the logo or the title, the facts, the tagline, the
// plot, the playback row, the status line under it, the stripes of credited
// people, the set strip, a strip for each franchise the movie belongs to,
// the More like this strip of a film in no set and no franchise, the
// More from strip of one of its studios, and the other studios, each of
// which opens that studio's wall.
// Focus lands on the first button of the row, so a film is two presses
// from the wall, as it was when the wall played it on select. That button
// is Resume where the audience is in the middle of the film.

// The motion of the page: where the focus outline goes, and how far the
// page and each row under its playback row have scrolled while they ease
// to rest.
pub mod alike;
mod motion;
mod page;
pub mod row;
// The line module: the button that plays from a line of dialogue.
pub mod line;
pub mod watch;

use crate::audience::faces::Faces;
use std::cell::RefCell;
use std::collections::HashSet;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_winit::core::font::Weight;
use iced_winit::core::{Element, Rectangle, Theme};

use super::franchise::strips::{self, Move, Place, Strips};
use super::wall::Wall;
use super::{
    Drawing, InFranchise, Item, Screen, Step, TitleMark, facts, files, foot, franchise, person,
    stripes, upnext,
};
use crate::art::Art;
use crate::audience::Viewer;
use crate::catalog::draw::Date;
use crate::catalog::progress::{self, Finish, Reach, thread};
use crate::catalog::recommend::Kind;
use crate::catalog::{
    MovieDetails, MovieSet, Progress, Query, Room, Selection, Slot, Source, Work,
};
use crate::clock::{self, Time};
use crate::focus;
use crate::motion::{Glide, Rows};
use crate::screens::reached;
use crate::screens::recommend::{Subject, Told};
use crate::views::curtain::{Curtain, Head, Layer};
use crate::views::footing::Footing;
use crate::views::{layers, ratings};

pub use page::{REST, VIEWPORT_TOP};

/// Where focus is on the page.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Focus {
    /// One button of the playback row.
    Buttons(usize),
    /// One mark, beside the playback row's buttons or under its bar.
    Marks(usize),
    /// One member of the set strip.
    Strip(usize),
    /// One rung of the franchise strips: which strip, and the heading or
    /// the member in it.
    Franchise(usize, Place),
    /// One headshot of one stripe: the stripe, and the slot in it.
    Stripe(usize, usize),
    /// One film of the More like this strip.
    Like(usize),
    /// One slot of the More from strip: a title, or the See all slot
    /// after the last title.
    More(usize),
    /// One studio on the production line of the foot.
    Studio(usize),
}

/// The words after a set's name on its strip heading. The count is the
/// members of the set, which is every film it holds. A set is narrower
/// than a franchise, and the heading says which of the two a strip is. A
/// set of one never reaches a page, because a set needs two members.
fn films(count: usize) -> String {
    format!("a {count}-film set")
}

/// The set the movie belongs to, as the strip draws it.
#[derive(Debug)]
pub struct Set {
    // The set's own id in the library. The read of what follows a film
    // walks the set's order by it.
    pub id: String,
    /// The strip's heading: the set's own title and the count of its
    /// films.
    pub heading: String,
    /// Every movie in the set, in release order.
    pub members: Vec<Item>,
    /// The index of the member this page is about.
    pub current: usize,
}

impl Set {
    // The members are the slots of a `Set` query, so the strip draws the
    // same slots a wall of the set would. `id` names the member this page is
    // about.
    fn of(set: MovieSet, query: &Query, id: &str) -> Option<Self> {
        let Query::Set {
            library,
            id: set_id,
        } = query
        else {
            return None;
        };
        let mut members: Vec<Item> = set
            .members
            .into_iter()
            .map(|member| Item::of(query, Slot::of(library, "movies", member)))
            .collect();
        // The strip draws the card's two lines, so both are cut by the
        // shaper here at the read, and not on every frame.
        super::fitted_strip(&mut members);
        let current = members.iter().position(|member| member.id == id)?;
        Some(Self {
            id: set_id.clone(),
            heading: facts::joined(&[&set.title, &films(members.len())]),
            members,
            current,
        })
    }
}

/// The movie page: the words it draws, the art it draws them over, and
/// where focus is. Every line is built once here, at the read, and not
/// on every frame.
#[derive(Debug)]
pub struct Movie {
    /// The catalog's library column, `namespace/name`.
    pub library: String,
    /// The movie's id inside that library.
    pub id: String,
    /// The name a person reads. The page draws it where the movie has no
    /// logo.
    pub title: String,
    /// The path of the logo file, empty where the movie has none.
    pub logo: String,
    /// The path of the backdrop file, empty where the movie has none.
    pub backdrop: String,
    /// Whether the movie holds a trailer file. That is what puts the
    /// trailer button on the row.
    pub trailer: bool,
    /// The running time in seconds, zero where the catalog holds none. A
    /// watched mark on a film with no play of the audience's names it.
    pub duration: i64,
    /// The year, the runtime, the content rating, and the genres, on one
    /// line.
    pub facts: String,
    /// The scores the ratings line draws, in the order it draws them.
    pub ratings: Vec<ratings::Score>,
    /// The tagline, empty where the .nfo file named none.
    pub tagline: String,
    /// The plot. The page cuts it to four lines.
    pub plot: String,
    /// The credited people, as the stripes at the end of the page.
    pub stripes: stripes::Stripes,
    /// The studios the More from strip is not about, as the line after
    /// the strips.
    pub foot: foot::Foot,
    /// Every video file of the movie with its tracks, as the section under
    /// the studios.
    pub files: files::Files,
    /// The set the movie belongs to, or nothing where it belongs to none.
    pub set: Option<Set>,
    /// The franchises the movie belongs to, one strip each, under the set
    /// strip.
    pub franchises: Strips,
    /// The films that share people with this one, under the stripes, or
    /// nothing where the movie is in a set or a franchise, or no film
    /// shares a director or a lead actor with it.
    pub like: Option<alike::Like>,
    /// The other titles of the first studio that made enough of them,
    /// under More like this, or nothing where no studio did.
    pub more: Option<foot::more::More>,
    // The franchise page this page was opened from, which is the container
    // a play from here follows. It is nothing where the page was reached
    // any other way.
    pub via: Option<InFranchise>,
    /// The second of the line a search found the film by, which the row has
    /// a button for. Nothing where the page was reached any other way.
    pub line: Option<i64>,
    /// Where the audience's thread stands in the film, by the rule of the
    /// continue-watching row, or nothing where they have no thread. It
    /// decides the playback row and the second Resume starts at.
    pub progress: Option<Progress>,
    /// Where the audience stands together in the film, or nothing where
    /// they have not started it together. It decides the bar under the
    /// playback row and the status and the marks on the line under the
    /// bar. With one person or nobody at the screen it is `progress`.
    pub group: Option<Progress>,
    /// How the audience finished the film, which the status line names,
    /// and nothing where they have not.
    pub finish: Option<Finish>,
    /// Each person at the screen and where they stand in the film, which
    /// the status line draws after the audience's status, and none while
    /// one person or nobody watches.
    pub people: Vec<(Viewer, String)>,
    /// Who recommended the film to the people at the screen, and whom they
    /// recommended it to.
    pub told: Told,
    /// Where focus is.
    pub focus: Focus,
    // The weight of the page's small words, which goes with the ink the
    // browser draws the page in. The page places its words by it.
    pub(crate) weight: Weight,
    // How far the page has scrolled down, as it eases to the place that
    // keeps the focused block in view.
    scroll: Glide,
    // How far each row under the playback row has scrolled across, as it
    // eases to the place that keeps its anchor in view.
    rows: Rows,
}

impl Movie {
    /// Read one movie's page, or nothing where the library holds no movie
    /// under that id. Focus lands on the first button of the row. The page
    /// carries no progress until the browser reads it, because only the
    /// browser holds the audience.
    pub fn open(library: &str, id: &str, source: &mut dyn Source) -> Option<Self> {
        let details = source.movie(library, id)?;
        let set = set_of(library, id, &details, source);
        let franchises = Strips::of(library, id, source);
        // A set strip or a franchise strip already leads on from the film,
        // so only a film with neither reads the films like it.
        let like = match set.is_none() && franchises.is_empty() {
            true => alike::Like::of(source.alike(library, id)),
            false => None,
        };
        let shown = shown(library, id, set.as_ref(), &franchises);
        let more = foot::more::More::of(source.studios(&details.studios), &shown);
        let named = foot::more::named(&details.studios, more.as_ref());
        Some(Self {
            library: library.to_string(),
            id: id.to_string(),
            title: details.title.clone(),
            logo: details.logo.clone(),
            backdrop: details.backdrop.clone(),
            trailer: !details.trailer.is_empty(),
            duration: details.duration,
            facts: facts_of(&details),
            ratings: ratings::scores(&details.ratings),
            tagline: details.tagline.clone(),
            plot: details.plot.clone(),
            stripes: stripes::Stripes::of(source.credits(library, id)),
            // The files section states each file in full, so the foot
            // carries the studios alone.
            foot: foot::Foot::of(&named, &[]),
            files: files_of(library, id, source),
            set,
            franchises,
            like,
            more,
            via: None,
            line: None,
            progress: None,
            group: None,
            finish: None,
            people: Vec::new(),
            told: Told::default(),
            focus: Focus::Buttons(0),
            weight: Weight::Normal,
            scroll: Glide::still(0.0),
            rows: Rows::default(),
        })
    }

    /// Read the page again, because the scanner can write the movie or
    /// its set while the page is open. Focus stays where it was. The
    /// progress crosses the read, so the button row the focus is held
    /// against is the row the page already drew.
    pub fn reread(&mut self, source: &mut dyn Source) {
        let Some(mut fresh) = Self::open(&self.library, &self.id, source) else {
            return;
        };
        fresh.progress = self.progress.clone();
        fresh.group = self.group.clone();
        fresh.finish = self.finish;
        fresh.people = std::mem::take(&mut self.people);
        fresh.told = std::mem::take(&mut self.told);
        fresh.via = self.via.clone();
        fresh.line = self.line;
        fresh.scroll = self.scroll;
        fresh.rows = std::mem::take(&mut self.rows);
        fresh.weigh(self.weight);
        let focus = self.focus;
        *self = fresh;
        self.focus = self.hold(focus);
    }

    /// Place the words for this weight, which is the one the page draws in.
    pub fn weigh(&mut self, weight: Weight) {
        self.weight = weight;
        if let Some(like) = self.like.as_mut() {
            like.weigh(weight);
        }
    }

    /// Read how far these people reached in the film. The browser calls it
    /// at every open and at every re-read, because only the browser holds
    /// the audience.
    // The film is a container of one leaf, and the thread rule over its
    // plays says where the playback row resumes, so the row and the
    // continue-watching card agree. A film with no play that names exactly
    // these people, or one they cleared to 0, carries no progress.
    //
    // The status line answers whether the people at the screen watched the
    // film together, and a night with a guest is a night they all watched.
    // So with two or more at the screen, the line reads the newest play
    // that names every one of them, whoever else it names. A film they
    // finished carries its finished play, so the line offers the clear.
    // Each person's words come from the answer the posters read their
    // faces from, so the line and a poster of the film never disagree.
    pub fn read_progress(
        &mut self,
        source: &mut dyn Source,
        people: &[String],
        viewers: &[Viewer],
    ) {
        let on_line = self.on_line();
        let marked = self.marked_with();
        let reach = reached::Reaches::read(source, people);
        if let Some(set) = self.set.as_mut() {
            reached::fill(&mut set.members, &reach, people, viewers);
        }
        self.franchises.reach(&reach, people, viewers);
        if let Some(like) = self.like.as_mut() {
            like.order(&reach.films);
            reached::fill(&mut like.members, &reach, people, viewers);
        }
        if let Some(more) = self.more.as_mut() {
            reached::fill(&mut more.members, &reach, people, viewers);
        }
        let film = reach.films.get(&(self.library.clone(), self.id.clone()));
        let started = film.is_some_and(|reach| reach.people.iter().any(|(_, share)| *share > 0.0));
        let resumes = source.plays_of(&self.library, &self.id, people);
        let together: Vec<&Progress> = resumes.iter().map(|play| &play.progress).collect();
        self.finish = progress::finish::finish(&progress::seen::since_clear(&together));
        let plays: Vec<thread::Play> = resumes
            .iter()
            .map(|play| thread::Play {
                leaf: 0,
                progress: play.progress.clone(),
                exact: play.exact,
            })
            .collect();
        self.progress = thread::standing(1, &plays)
            .map(|play| play.progress.clone())
            .filter(|progress| row::started(Some(progress)));
        self.group = match people.len() > 1 {
            true => progress::seen::newest(&resumes)
                .filter(|progress| row::started(Some(progress)))
                .cloned(),
            false => self.progress.clone(),
        };
        // A film nobody started says so once, and not once for each of them.
        self.people = match people.len() > 1 && (started || self.group.is_some()) {
            true => viewers
                .iter()
                .map(|viewer| (viewer.clone(), standing(film, &viewer.name)))
                .collect(),
            false => Vec::new(),
        };
        self.focus = self.hold(self.focus);
        self.hold_mark(marked);
        self.hold_line(on_line);
    }

    /// Read who recommended the film to the people at the screen, and whom
    /// they recommended it to. A press the store does not have yet is in the
    /// answer, so the page shows it at once.
    pub fn read_recommendations(&mut self, source: &mut dyn Source, room: &Room) {
        let marked = self.marked_with();
        self.told = Told::read(source, &self.library, &self.id, room);
        self.focus = self.hold(self.focus);
        self.hold_mark(marked);
    }

    // The mark that has focus, or nothing while focus is elsewhere.
    fn marked_with(&self) -> Option<watch::Mark> {
        match self.focus {
            Focus::Marks(index) => self.marks().get(index).copied(),
            _ => None,
        }
    }

    // Keep focus on the mark it was on, because a read can add or remove the
    // marks before it. A mark that went leaves focus at its place.
    fn hold_mark(&mut self, held: Option<watch::Mark>) {
        let place = held.and_then(|held| self.marks().iter().position(|mark| *mark == held));
        if let Some(index) = place {
            self.focus = Focus::Marks(index);
        }
    }

    /// Put focus on the mark that recommends the film, once the film ended and
    /// the people at the screen finished it. Focus that a person moved off the
    /// playback row stays. The answer is whether focus moved.
    pub fn finished(&mut self) -> bool {
        let done = self.group.as_ref().is_some_and(|play| play.finished);
        let mark = self
            .marks()
            .iter()
            .position(|mark| *mark == watch::Mark::Recommend);
        match (done, self.focus, mark) {
            (true, Focus::Buttons(_), Some(index)) => {
                self.focus = Focus::Marks(index);
                true
            }
            _ => false,
        }
    }

    /// The buttons this page draws. Play is always there, or Resume and
    /// Start over in its place while the audience is in the middle of the
    /// film. Trailer joins them where the `files` table holds a trailer
    /// for the movie.
    pub fn buttons(&self) -> Vec<row::Button> {
        line::joined(row::of(self.progress.as_ref(), self.trailer), self.line)
    }

    /// The marks the status line offers under the playback row.
    pub fn marks(&self) -> Vec<watch::Mark> {
        let mut marks = watch::marks(self.group.as_ref());
        if self.told.offered {
            marks.push(watch::Mark::Recommend);
        }
        marks
    }

    /// How many of the marks stand on the playback row after its buttons: the
    /// one that marks the film watched, where the row has room for it.
    pub(super) fn raised(&self) -> usize {
        let marks = self.drawn_marks();
        match (self.marks().first(), marks.first()) {
            (Some(watch::Mark::Watched), Some(mark)) => {
                usize::from(page::holds(&self.buttons(), mark))
            }
            _ => 0,
        }
    }

    // The marks as the status line draws them.
    fn drawn_marks(&self) -> Vec<crate::views::watch::Mark<'_>> {
        self.marks()
            .into_iter()
            .map(|mark| mark.drawn(&self.told))
            .collect()
    }

    // The film as the picker of who would like it names it.
    fn subject(&self) -> Subject {
        Subject {
            library: self.library.clone(),
            id: self.id.clone(),
            kind: Kind::Movie,
            title: self.title.clone(),
        }
    }

    /// When a press on the playback row's first button would end, read at
    /// `now`, for the words beside the row. While the focus is on the button
    /// of a line, they are about a play from there.
    pub fn ends(&self, now: Time) -> String {
        let duration = marked_duration(self.progress.as_ref(), self.duration);
        let left = match self.line.filter(|_| self.on_line()) {
            Some(at) => duration - line::start(at),
            None => watch::left(self.progress.as_ref(), duration),
        };
        clock::ends(now, left)
    }

    /// What the status line says about where the audience stands, against
    /// the duration a mark would state.
    pub fn status(&self) -> watch::Status {
        watch::status(
            self.group.as_ref(),
            self.finish,
            marked_duration(self.group.as_ref(), self.duration),
            self.people.len() > 1,
        )
    }

    /// Fold one press in. Left and right move across the row that holds
    /// focus, and the mark beside the playback row's buttons is on their row.
    /// Down reaches the marks under the bar, then the stripes of people, then
    /// the set strip, then the franchise strips, then the More like this
    /// strip, then the More from strip, and then the studios, and up
    /// climbs back to the playback row. A franchise strip's heading is a rung over its
    /// members.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        match self.focus {
            Focus::Buttons(index) => self.on_button(index, key, source),
            Focus::Marks(index) => self.on_mark(index, key),
            Focus::Strip(index) => self.on_strip(index, key, source),
            Focus::Franchise(strip, place) => self.on_franchise((strip, place), key, source),
            Focus::Stripe(stripe, slot) => self.on_stripe((stripe, slot), key, source),
            Focus::Like(index) => self.on_like(index, key, source),
            Focus::More(index) => self.on_more(index, key, source),
            Focus::Studio(index) => self.on_studio(index, key, source),
        }
    }

    /// The view: the page over the ground it stands on, and the ground again
    /// over both while the loading state runs. The dim of the room and the
    /// curtain's front are the frame's own layers over this one.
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
            front: page::Page {
                footing,
                movie: self,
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

    fn on_button(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        match key {
            "enter" => match self.buttons().get(index) {
                Some(button) => self.press(*button, source),
                None => Step::Stay,
            },
            // The buttons are the topmost focus, so up moves nothing and
            // the press reaches the browser's strip.
            "up" => Step::Still,
            "down" => {
                self.focus = self.under_the_bar().unwrap_or(self.focus);
                Step::Stay
            }
            // The mark on the row follows the last button.
            "right" if index + 1 == self.buttons().len() && self.raised() > 0 => {
                self.focus = Focus::Marks(0);
                Step::Stay
            }
            _ => {
                self.focus = Focus::Buttons(focus::row(index, self.buttons().len(), key));
                Step::Stay
            }
        }
    }

    // One press on a mark. The mark on the playback row moves as a button of
    // the row does. Up from a mark under the bar returns to the first button of
    // the row, which plays the film. Down goes on to the marks under the bar
    // or to the first row of the page, and stays on the mark where the page
    // holds none.
    fn on_mark(&mut self, index: usize, key: &str) -> Step {
        let marks = self.marks();
        match key {
            "enter" => match marks.get(index).map(|mark| mark.title()) {
                Some(Some(mark)) => self.mark(
                    Selection::Movie {
                        id: self.id.clone(),
                    },
                    mark,
                ),
                Some(None) => Step::Recommend(self.subject()),
                None => Step::Stay,
            },
            "up" if index < self.raised() => Step::Still,
            "up" => {
                self.focus = Focus::Buttons(0);
                Step::Stay
            }
            "down" if index < self.raised() => {
                self.focus = self.under_the_bar().unwrap_or(self.focus);
                Step::Stay
            }
            "down" => {
                self.focus = self.below().unwrap_or(self.focus);
                Step::Stay
            }
            "left" if index < self.raised() => {
                self.focus = Focus::Buttons(self.buttons().len() - 1);
                Step::Stay
            }
            _ if index < self.raised() => Step::Stay,
            _ => {
                let raised = self.raised();
                let place = focus::row(index - raised, marks.len() - raised, key);
                self.focus = Focus::Marks(raised + place);
                Step::Stay
            }
        }
    }

    fn on_strip(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        let Some(set) = &self.set else {
            self.focus = Focus::Buttons(0);
            return Step::Stay;
        };
        match key {
            "enter" => {
                let Some(member) = set.members.get(index) else {
                    return Step::Stay;
                };
                if member.id == self.id {
                    return Step::Stay;
                }
                // A sibling replaces this page and does not cover it, so
                // back from any film of a set returns to the wall. The
                // strip is a way to move inside a set, not a screen of
                // its own.
                match Self::open(&self.library, &member.id, source) {
                    Some(page) => Step::Replace(Screen::Movie(Box::new(page))),
                    None => Step::Stay,
                }
            }
            "up" => {
                self.focus = self.over_set();
                Step::Stay
            }
            "down" => {
                self.focus = self.after_set().unwrap_or(self.focus);
                Step::Stay
            }
            _ => {
                self.focus = Focus::Strip(focus::row(index, set.members.len(), key));
                Step::Stay
            }
        }
    }

    // One press on a stripe. Select opens the person's page, and a
    // name the credits could not resolve opens nothing.
    fn on_stripe(&mut self, rung: stripes::Rung, key: &str, source: &mut dyn Source) -> Step {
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
            None => self.over_rows(),
        };
        Step::Stay
    }

    // One press on a studio. Select opens the wall of every title the
    // catalog holds from that studio, over this page, so back returns
    // here.
    fn on_studio(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        match key {
            "enter" => match self.foot.studio(index) {
                Some(name) => Step::Open(Screen::Wall(Box::new(Wall::open(
                    Query::studio(name),
                    source,
                )))),
                None => Step::Stay,
            },
            "up" => {
                self.focus = self.over_foot();
                Step::Stay
            }
            "down" => Step::Stay,
            _ => {
                let count = self.foot.studios().count();
                self.focus = Focus::Studio(focus::row(index, count, key));
                Step::Stay
            }
        }
    }

    // One press on the More like this strip. Select opens the film's page
    // over this one, so back returns here: the film is not of this one's
    // order, as a sibling in a set is.
    fn on_like(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        let Some(like) = &self.like else {
            self.focus = Focus::Buttons(0);
            return Step::Stay;
        };
        match key {
            "enter" => {
                let Some(member) = like.members.get(index) else {
                    return Step::Stay;
                };
                match Self::open(&member.library, &member.id, source) {
                    Some(page) => Step::Open(Screen::Movie(Box::new(page))),
                    None => Step::Stay,
                }
            }
            "up" => {
                self.focus = self.over_like();
                Step::Stay
            }
            "down" => {
                self.focus = self.after_like().unwrap_or(self.focus);
                Step::Stay
            }
            _ => {
                self.focus = Focus::Like(focus::row(index, like.members.len(), key));
                Step::Stay
            }
        }
    }

    // One press on the More from strip. Select opens a title's page over
    // this one, or the studio's wall from the See all slot, so back
    // returns here either way.
    fn on_more(&mut self, index: usize, key: &str, source: &mut dyn Source) -> Step {
        let Some(more) = &self.more else {
            self.focus = Focus::Buttons(0);
            return Step::Stay;
        };
        match key {
            "enter" => more.select(index, source),
            "up" => {
                self.focus = self.over_more();
                Step::Stay
            }
            "down" => {
                self.focus = self.studios().unwrap_or(self.focus);
                Step::Stay
            }
            _ => {
                self.focus = Focus::More(focus::row(index, more.count(), key));
                Step::Stay
            }
        }
    }

    // The rung under the stripes of people: the set strip at this film, then
    // the rung under that strip.
    fn after_stripes(&self) -> Option<Focus> {
        match &self.set {
            Some(set) => Some(Focus::Strip(set.current)),
            None => self.after_set(),
        }
    }

    // The rung under the set strip: the first franchise strip, then the rung
    // under the franchises.
    fn after_set(&self) -> Option<Focus> {
        match self.franchises.first() {
            Some((strip, place)) => Some(Focus::Franchise(strip, place)),
            None => self.after_franchises(),
        }
    }

    // The rung under the franchise strips: the More like this strip, then the
    // rung under that strip.
    fn after_franchises(&self) -> Option<Focus> {
        match self.like {
            Some(_) => Some(Focus::Like(0)),
            None => self.after_like(),
        }
    }

    // The rung under More like this: the More from strip, then the first
    // studio, and nothing where the page holds neither.
    fn after_like(&self) -> Option<Focus> {
        match self.more {
            Some(_) => Some(Focus::More(0)),
            None => self.studios(),
        }
    }

    // The first studio, and nothing where the movie names none.
    fn studios(&self) -> Option<Focus> {
        self.foot.studio(0).map(|_| Focus::Studio(0))
    }

    // The rung over the More like this strip: the last franchise strip, then
    // the rung over the franchises.
    fn over_like(&self) -> Focus {
        match self.franchises.last() {
            Some((strip, place)) => Focus::Franchise(strip, place),
            None => self.over_franchises(),
        }
    }

    // The rung over the More from strip: the More like this strip, then
    // the rung over that strip.
    fn over_more(&self) -> Focus {
        match self.like {
            Some(_) => Focus::Like(0),
            None => self.over_like(),
        }
    }

    // The rung over the studios: the More from strip, then the rung over
    // that strip.
    fn over_foot(&self) -> Focus {
        match self.more {
            Some(_) => Focus::More(0),
            None => self.over_more(),
        }
    }

    // The rung under the playback row: the first mark under the bar, and the
    // first row of the page where the bar has no mark under it.
    fn under_the_bar(&self) -> Option<Focus> {
        let raised = self.raised();
        match raised < self.marks().len() {
            true => Some(Focus::Marks(raised)),
            false => self.below(),
        }
    }

    // The rung over the first row of the page: the first mark under the bar,
    // and the playback row where the bar has no mark under it.
    fn over_rows(&self) -> Focus {
        let raised = self.raised();
        match raised < self.marks().len() {
            true => Focus::Marks(raised),
            false => Focus::Buttons(0),
        }
    }

    // The rung under the status line: the first stripe of people, then the
    // rung under the stripes, and nothing where the page holds no row and no
    // studio.
    fn below(&self) -> Option<Focus> {
        match self.stripes.first() {
            Some((stripe, slot)) => Some(Focus::Stripe(stripe, slot)),
            None => self.after_stripes(),
        }
    }

    // The rung over the franchise strips: the set strip at this film, then
    // the rung over the set.
    fn over_franchises(&self) -> Focus {
        match &self.set {
            Some(set) => Focus::Strip(set.current),
            None => self.over_set(),
        }
    }

    // The rung over the set strip: the last stripe of people, and what is over
    // the rows where the movie credits nobody.
    fn over_set(&self) -> Focus {
        match self.stripes.last() {
            Some((stripe, slot)) => Focus::Stripe(stripe, slot),
            None => self.over_rows(),
        }
    }

    // One press on a franchise strip. A select on the heading opens the
    // franchise's page, and a select on a member replaces this page
    // with that member's, the way a sibling in a set strip does.
    fn on_franchise(&mut self, rung: strips::Rung, key: &str, source: &mut dyn Source) -> Step {
        if key == "enter" {
            return franchise_press(&self.franchises, rung, source);
        }
        self.focus = match self.franchises.key(rung, key) {
            Move::To((strip, place)) => Focus::Franchise(strip, place),
            Move::Above => self.over_franchises(),
            Move::Below => self
                .after_franchises()
                .unwrap_or(Focus::Franchise(rung.0, rung.1)),
        };
        Step::Stay
    }

    // The play one button asks for: the trailer, the film from the second
    // the audience reached, or the film from the beginning.
    fn press(&self, button: row::Button, source: &mut dyn Source) -> Step {
        let film = Selection::Movie {
            id: self.id.clone(),
        };
        let (selection, start) = match button {
            row::Button::Trailer => (
                Selection::Trailer {
                    id: self.id.clone(),
                },
                None,
            ),
            row::Button::Resume => (
                film,
                self.progress.as_ref().map(|progress| progress.position),
            ),
            row::Button::From(at) => (film, Some(line::start(at))),
            // A film's row never offers Pick up here, which marks earlier
            // episodes, so the button would only play the film.
            row::Button::Play | row::Button::StartOver | row::Button::PickUp => (film, None),
        };
        // A trailer is in no order, so it offers nothing after it.
        let next = match button {
            row::Button::Trailer => None,
            _ => upnext::after_film(
                source,
                &self.library,
                &self.id,
                self.set.as_ref().map(|set| set.id.as_str()),
                self.via.as_ref(),
            ),
        };
        Step::Play {
            library: self.library.clone(),
            selection,
            start,
            next: next.map(Box::new),
            recorded: !matches!(button, row::Button::From(_)),
        }
    }

    // One mark on the film, for everyone at the screen.
    fn mark(&self, selection: Selection, mark: TitleMark) -> Step {
        Step::Mark {
            library: self.library.clone(),
            selection,
            mark,
            duration: marked_duration(self.group.as_ref(), self.duration),
        }
    }

    // Where focus lands after a re-read: where it was, unless the row it
    // was on grew shorter or the set went away.
    fn hold(&self, focus: Focus) -> Focus {
        match focus {
            Focus::Buttons(index) => Focus::Buttons(index.min(self.buttons().len() - 1)),
            Focus::Marks(index) => Focus::Marks(index.min(self.marks().len() - 1)),
            Focus::Strip(index) => match &self.set {
                Some(set) => Focus::Strip(index.min(set.members.len() - 1)),
                None => Focus::Buttons(0),
            },
            Focus::Franchise(strip, place) => match self.franchises.held((strip, place)) {
                Some((strip, place)) => Focus::Franchise(strip, place),
                None => Focus::Buttons(0),
            },
            Focus::Stripe(stripe, slot) => match self.stripes.held((stripe, slot)) {
                Some((stripe, slot)) => Focus::Stripe(stripe, slot),
                None => Focus::Buttons(0),
            },
            Focus::Like(index) => match &self.like {
                Some(like) => Focus::Like(index.min(like.members.len() - 1)),
                None => Focus::Buttons(0),
            },
            Focus::More(index) => match &self.more {
                Some(more) => Focus::More(index.min(more.count() - 1)),
                None => Focus::Buttons(0),
            },
            Focus::Studio(index) => match self.foot.studios().count() {
                0 => Focus::Buttons(0),
                count => Focus::Studio(index.min(count - 1)),
            },
        }
    }
}

impl Head for Movie {
    fn head(&self, bounds: Rectangle) -> Rectangle {
        page::head(self, bounds)
    }

    fn rise(&self, bounds: Rectangle, at: f64) -> f32 {
        let (blocks, scroll) = self.drawn(bounds, at);
        blocks.rise(scroll, bounds.height)
    }
}

// Where one person stands in the film, from the store's answer for it:
// watched, the share they reached, or not started.
fn standing(film: Option<&Reach>, person: &str) -> String {
    let share = film.and_then(|reach| {
        reach
            .people
            .iter()
            .find(|(name, _)| name == person)
            .map(|(_, share)| *share)
    });
    let finished = film.and_then(|reach| reach.finish(person)).is_some();
    watch::person(share, finished)
}

/// The duration a mark on one work states: the duration of the audience's
/// play where one names it, and the catalog's running time where none does.
/// The play's duration is the length of the file that ran, so it matches
/// the rows the store already holds for the work.
pub(crate) fn marked_duration(progress: Option<&Progress>, catalog: i64) -> i64 {
    match progress {
        Some(progress) if progress.duration > 0 => progress.duration,
        _ => catalog,
    }
}

/// What a select on a franchise strip opens. The heading opens the
/// franchise's own page, which covers this one, so back returns here. A
/// member replaces this page, because it is another title of the same
/// story and not a screen of its own. The movie page and the series page
/// share this one rule.
pub(crate) fn franchise_press(
    franchises: &Strips,
    rung: strips::Rung,
    source: &mut dyn Source,
) -> Step {
    if let Place::Heading = rung.1 {
        let Some(band) = franchises.band(rung) else {
            return Step::Stay;
        };
        return match franchise::Franchise::open(&band.library, &band.id, source) {
            Some(page) => Step::Open(Screen::Franchise(Box::new(page))),
            None => Step::Stay,
        };
    }
    let Some(member) = franchises.member(rung) else {
        return Step::Stay;
    };
    let opened = match member.kind.as_str() {
        "movies" => Movie::open(&member.library, &member.id, source)
            .map(|page| Screen::Movie(Box::new(page))),
        _ => super::series::Series::open(&member.library, &member.id, source)
            .map(|page| Screen::Series(Box::new(page))),
    };
    match opened {
        Some(screen) => Step::Replace(screen),
        None => Step::Stay,
    }
}

// The files section of one movie. The file it marks as the one a play
// takes is the file the play request's own read resolves to, so the page and
// the play cannot disagree. That read takes the first primary video file by
// path, whatever the `Player`, so only the tracks in it follow the
// `Player`'s preferences.
fn files_of(library: &str, id: &str, source: &mut dyn Source) -> files::Files {
    let videos: Vec<_> = source
        .files(library, id)
        .into_iter()
        .filter(|file| file.kind == "video" && file.role == "primary")
        .map(|file| {
            let tracks = source.tracks(library, &file.path);
            (file, tracks)
        })
        .collect();
    let film = Selection::Movie { id: id.to_string() };
    let playing = source
        .play(library, &film)
        .into_iter()
        .next()
        .map(|item| item.path);
    files::Files::of(&videos, playing.as_deref(), &source.preferences())
}

// The titles the page already draws: its own, and the members of its set
// strip and its franchise strips, which the More from strip leaves out.
fn shown(library: &str, id: &str, set: Option<&Set>, franchises: &Strips) -> HashSet<Work> {
    let members = set
        .map(|set| set.members.as_slice())
        .into_iter()
        .chain(
            franchises
                .bands()
                .iter()
                .map(|band| band.members.as_slice()),
        )
        .flatten()
        .map(|item| (item.library.clone(), item.id.clone()));
    std::iter::once((library.to_string(), id.to_string()))
        .chain(members)
        .collect()
}

fn set_of(library: &str, id: &str, details: &MovieDetails, source: &mut dyn Source) -> Option<Set> {
    if details.set_id.is_empty() {
        return None;
    }
    let query = Query::Set {
        library: library.to_string(),
        id: details.set_id.clone(),
    };
    Set::of(source.set(library, &details.set_id)?, &query, id)
}

/// The facts line of one movie's page: the date, the runtime, the
/// content rating, and the genres, on one line.
pub(crate) fn facts_of(details: &MovieDetails) -> String {
    facts::joined(&[&facts_without_genres(details), &details.genres.join(", ")])
}

/// The date, the runtime, and the content rating. The banner reads this
/// line, because it draws the genres on a line of their own.
/// The date is spelled against today, which the line reads at the read
/// and not on every frame.
pub(crate) fn facts_without_genres(details: &MovieDetails) -> String {
    let work = facts::Work {
        released: &details.released,
        seasons: 0,
        duration: details.duration,
        rating: &details.rating,
    };
    facts::work_line(&work, facts::Released::On(&Date::today().iso()))
}

#[cfg(test)]
mod tests;
