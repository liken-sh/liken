// A kind is a plugin in the scanner and a screen design in the browser.
// This module holds the entries of the navigation stack: the home page
// at the bottom, and the screens each kind descends into. A screen holds
// the rows it read, decides what a press does, and composes the
// primitives in the views module. A new kind adds a screen here and,
// where it needs one, a primitive there. It adds no row to a table.

pub mod audience;
pub mod credits;
pub mod facts;
pub mod files;
pub mod foot;
pub mod franchise;
pub mod home;
pub mod lights;
pub mod loading;
pub mod movie;
pub mod person;
pub mod reached;
pub mod recommend;
pub mod series;
pub mod slots;
pub mod stripes;
pub mod upnext;
pub mod volume;
pub mod wall;

use std::borrow::Cow;
use std::cell::RefCell;
use std::convert::Infallible;

use iced_wgpu::Renderer;
use iced_winit::core::font::Weight;
use iced_winit::core::{Element, Rectangle, Theme};

use self::facts::Released;
use self::person::biography::{Biographies, Biography};
use self::slots::Backdrop;
use crate::art::{Art, Shape};
use crate::audience::Viewer;
use crate::audience::faces::Faces;
pub use crate::bus::mark::TitleMark;
use crate::catalog::anniversary;
use crate::catalog::dialogue::{Moment, Said};
use crate::catalog::draw::Date;
use crate::catalog::{InSeries, Played, Query, Room, Score, Selection, Slot, Source, progress};
use crate::views::banner;
use crate::views::curtain::{self, Curtain};
use crate::views::field::TextField;
use crate::views::footing::{Footing, Logo, Request};
use crate::views::{
    Card, card, strip,
    wall::{POSTER, STILL},
};

/// One entry of the navigation stack.
pub enum Screen {
    /// The home page, the screen the browser opens on and the bottom of
    /// the stack.
    Home(home::Home),
    /// The slots one query answers, as a wall of art under a band that
    /// carries the query's heading. It is boxed for the reason a page is.
    Wall(Box<wall::Wall>),
    /// One movie's page. Every page and the wall are boxed, so no stack
    /// entry carries the size of the largest of them.
    Movie(Box<movie::Movie>),
    /// One series' page, boxed for the reason a movie's page is.
    Series(Box<series::Series>),
    /// One person's page, boxed for the reason a movie's page is.
    Person(Box<person::Person>),
    /// One franchise's page, boxed for the reason a movie's page is.
    Franchise(Box<franchise::Franchise>),
}

/// What a press asks the browser to do. A screen reads the catalog and
/// moves its own focus. Only the browser holds the stack and the bus, so
/// a screen names the screen it opens and never pushes one itself.
pub enum Step {
    /// The press changed the screen alone.
    Stay,
    /// The press changed nothing at all, so the frame on the glass still
    /// draws what the screen holds. Only a press that moves no focus
    /// answers it, such as an arrow at the edge of the keyboard grid.
    Still,
    /// Push this screen over the one that answered.
    Open(Screen),
    /// Put this screen in the place of the one that answered, so back
    /// climbs to the screen that one was opened from.
    Replace(Screen),
    // Ask who is watching: raise the person picker with the room already
    // chosen, which is what enter on the circles of the continue-watching row
    // asks for. Only the browser holds the picker.
    Ask,
    /// Ask the operator to play what the person chose.
    Play {
        /// The library the choice resolves against.
        library: String,
        /// What the person chose.
        selection: Selection,
        /// The second the play starts at, where the person is in the middle
        /// of the work, and nothing where the play starts at the beginning.
        start: Option<i64>,
        // The work that follows this one. The page that answered the press
        // names it, and it is nothing where the container ends here.
        next: Option<Box<upnext::Next>>,
        /// Whether the play counts as the audience's progress in the work.
        /// A play from a line of dialogue does not, and leaves the place
        /// they had.
        recorded: bool,
    },
    /// Ask who would like this title: raise the picker that recommends it.
    /// Only the browser holds the audience and the bus.
    Recommend(recommend::Subject),
    /// Mark what the person chose watched, or clear its progress, for
    /// everyone at the screen. Only the browser holds the audience and the
    /// bus, so the page names the work and the browser publishes the mark.
    Mark {
        /// The library the choice resolves against.
        library: String,
        /// The movie or the episode the mark is on.
        selection: Selection,
        /// Which of the two marks.
        mark: TitleMark,
        /// How long the work runs, in seconds: the duration of the
        /// audience's play where one names it, and the catalog's running
        /// time where none does. Zero where neither holds one.
        duration: i64,
    },
    /// Mark the earlier episodes of one series watched and clear the later
    /// ones, for everyone at the screen, then take the play. Pick up here on
    /// an episode's row asks for it, so the marks are published before the
    /// play is requested.
    PickUp {
        /// The library the series is in.
        library: String,
        /// The series' id, whose aliases every episode's row takes.
        series: String,
        /// The episodes the press marks, in series order, each with its own
        /// mark: watched before the picked episode, cleared after it.
        episodes: Vec<crate::bus::mark::Episode>,
        /// The play of the picked episode, the step Play asks for.
        play: Box<Step>,
    },
}

impl Screen {
    /// Fold one press into the screen and answer what it asks the
    /// browser for.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        match self {
            Self::Home(screen) => screen.key(key, source),
            Self::Wall(screen) => screen.key(key, source),
            Self::Movie(screen) => screen.key(key, source),
            Self::Series(screen) => screen.key(key, source),
            Self::Person(screen) => screen.key(key, source),
            Self::Franchise(screen) => screen.key(key, source),
        }
    }

    /// Fold in the press that leaves a screen. A search wall takes one
    /// for itself: backspace removes a character of the text, escape over
    /// a shown grid closes the grid, and escape over a hidden grid clears
    /// the text. A series page takes one while an episode's row is open,
    /// and closes the row. Every other screen answers nothing, and the
    /// browser then goes back.
    pub fn escape(&mut self, key: &str, source: &mut dyn Source) -> Option<Step> {
        match self {
            Self::Wall(screen) => screen.escape(key, source),
            Self::Series(screen) => screen.escape(),
            _ => None,
        }
    }

    /// Whether this screen is the search wall. A letter opens the search
    /// wall from every other screen, and types on this one.
    pub fn searching(&self) -> bool {
        matches!(self, Self::Wall(screen) if screen.search.is_some())
    }

    /// Whether this screen is a search wall with no hit and no grid, so
    /// the field in the browser's strip is the one place focus can show.
    pub fn bare_search(&self) -> bool {
        matches!(self, Self::Wall(screen)
            if screen.slots.items.is_empty()
                && screen.search.as_ref().is_some_and(|search| search.keyboard.is_none()))
    }

    /// The search wall's field, which the browser's strip draws, or
    /// nothing on every other screen.
    pub fn field(&self) -> Option<&TextField> {
        match self {
            Self::Wall(screen) => screen.search.as_ref().map(|search| &search.field),
            _ => None,
        }
    }

    /// Show the search wall's keyboard grid, which is what select on the
    /// strip's field does. Every other screen shows nothing.
    pub fn show_grid(&mut self) {
        if let Self::Wall(screen) = self {
            screen.show_grid();
        }
    }

    /// Read this screen's rows again. A change that landed while the
    /// screen was covered was folded into the screen shown at the time,
    /// so the uncovered screen reads for itself.
    pub fn reread(&mut self, source: &mut dyn Source) {
        match self {
            Self::Home(screen) => screen.reread(source),
            Self::Wall(screen) => screen.reread(source),
            Self::Movie(screen) => screen.reread(source),
            Self::Series(screen) => screen.reread(source),
            Self::Person(screen) => screen.reread(source),
            Self::Franchise(screen) => screen.reread(source),
        }
    }

    /// Whether a rest of focus on this screen is worth a prefetch. Only a
    /// wall whose select opens a page over art answers true, so a press
    /// on any other screen schedules no frame.
    /// Whether the screen asks for a backdrop while focus rests. The home
    /// page answers as a wall does while a strip holds focus.
    pub fn prefetches(&self) -> bool {
        match self {
            Self::Home(screen) => screen.prefetches(),
            Self::Wall(screen) => screen.prefetches(),
            Self::Person(_) | Self::Franchise(_) => true,
            _ => false,
        }
    }

    /// The library and the backdrop path of the page under the focused
    /// item, so the store decodes it while focus rests and the page
    /// opens with it drawn. A screen that opens no page over art answers
    /// nothing.
    pub fn resting(&self, source: &mut dyn Source) -> Option<Backdrop> {
        match self {
            Self::Home(screen) => screen.resting(source),
            Self::Wall(screen) => screen.resting(source),
            Self::Person(screen) => screen.resting(source),
            Self::Franchise(screen) => screen.resting(source),
            _ => None,
        }
    }

    /// Whether this screen draws how far someone reached in this work: the
    /// film or the series of a page, a poster in one of its strips, a film
    /// or series slot of a wall, or a held member of a franchise. The
    /// browser reads a screen's progress again only for a change to a work
    /// it draws. The home page answers no, because the
    /// browser reads its continue-watching row on terms of its own.
    pub fn draws_progress_of(&self, library: &str, item: &str) -> bool {
        match self {
            Self::Movie(screen) => {
                (screen.library == library && screen.id == item)
                    || screen
                        .set
                        .as_ref()
                        .is_some_and(|set| reached::draws(&set.members, library, item))
                    || screen.franchises.draws(library, item)
                    || screen
                        .like
                        .as_ref()
                        .is_some_and(|like| reached::draws(&like.members, library, item))
                    || screen
                        .more
                        .as_ref()
                        .is_some_and(|more| reached::draws(&more.members, library, item))
            }
            Self::Series(screen) => {
                (screen.library == library && screen.id == item)
                    || screen.franchises.draws(library, item)
                    || screen
                        .more
                        .as_ref()
                        .is_some_and(|more| reached::draws(&more.members, library, item))
            }
            Self::Wall(screen) => reached::draws(&screen.slots.items, library, item),
            Self::Person(screen) => screen.draws_progress_of(library, item),
            Self::Franchise(screen) => screen.holds(library, item),
            Self::Home(_) => false,
        }
    }

    /// Read how far these people reached in what this screen draws. The
    /// browser calls it at every open and at every re-read, the way it
    /// reads a screen's volume files, because only the browser holds the
    /// audience. The two pages a title plays from read it, and so does
    /// every wall, whose film and series slots draw a bar under the art.
    /// The home page is the one screen that reads its own, through the
    /// reader thread.
    ///
    /// `viewers` are those people as a circle draws them, in the same
    /// order. Every poster draws them as its faces, and the franchise page
    /// also draws them as the circles of the room.
    pub fn read_progress(
        &mut self,
        source: &mut dyn Source,
        people: &[String],
        viewers: &[Viewer],
    ) {
        match self {
            Self::Movie(screen) => screen.read_progress(source, people, viewers),
            Self::Series(screen) => {
                series::progress::read(screen, source, people);
                let reach = reached::Reaches::read(source, people);
                screen.franchises.reach(&reach, people, viewers);
                if let Some(more) = screen.more.as_mut() {
                    reached::fill(&mut more.members, &reach, people, viewers);
                }
            }
            Self::Wall(screen) => screen.read_progress(source, people, viewers),
            Self::Franchise(screen) => franchise::progress::read(screen, source, people, viewers),
            Self::Person(screen) => screen.read_progress(source, people, viewers),
            Self::Home(_) => {}
        }
    }

    /// Read what this screen says about recommendations, for these people at
    /// the screen. The browser calls it wherever it reads the progress. A
    /// title's page has a line and a mark, and the wall of everything that was
    /// recommended is another list for another room, and a shorter one once
    /// somebody finishes a title. The home page reads its strip through the
    /// reader thread, and no other screen says anything.
    pub fn read_recommendations(&mut self, source: &mut dyn Source, room: &Room) {
        match self {
            Self::Movie(screen) => screen.read_recommendations(source, room),
            Self::Series(screen) => screen.read_recommendations(source, room),
            Self::Wall(screen) => {
                if let Query::Recommended { room: held } = &mut screen.slots.query {
                    *held = room.clone();
                    screen.reread(source);
                }
            }
            Self::Home(_) | Self::Person(_) | Self::Franchise(_) => {}
        }
    }

    /// Whether this screen says something about the recommendations of this
    /// work: the page of the title, and the wall of everything that was
    /// recommended, which any of them can change.
    pub fn draws_recommendations_of(&self, library: &str, item: &str) -> bool {
        match self {
            Self::Movie(screen) => screen.library == library && screen.id == item,
            Self::Series(screen) => screen.library == library && screen.id == item,
            Self::Wall(screen) => matches!(screen.slots.query, Query::Recommended { .. }),
            Self::Home(_) | Self::Person(_) | Self::Franchise(_) => false,
        }
    }

    /// Ask for the files this screen draws that live on a library
    /// volume and not in the catalog. Only a person's page holds one, and
    /// every other screen asks for nothing.
    pub fn volume<A: Art>(&mut self, store: &A, biographies: &mut Biographies) {
        if let Self::Person(screen) = self {
            screen.ask_biography(store, biographies);
        }
    }

    /// Take a biography that arrived. The answer is whether it changed what
    /// this screen draws.
    pub fn take_biography(&mut self, landed: &Biography) -> bool {
        match self {
            Self::Person(screen) => screen.take_biography(landed),
            _ => false,
        }
    }

    /// Whether this is a title's page, which draws on a ground of its own
    /// color, with the browser's strip over its art.
    pub fn titled(&self) -> bool {
        matches!(self, Self::Movie(_) | Self::Series(_))
    }

    /// The ground this screen draws in these bounds: a title's page over the
    /// whole frame, and the home page's banner over its card. Nothing on a
    /// screen that stays black, on a title with no art, and on a home page whose
    /// banner is off the frame at this second.
    pub fn grounded(&self, bounds: Rectangle, at: f64) -> Option<Request> {
        match self {
            Self::Movie(screen) => Request::of(
                &screen.library,
                &screen.backdrop,
                Shape::Film,
                bounds.size(),
            ),
            Self::Series(screen) => Request::of(
                &screen.library,
                &screen.backdrop,
                Shape::Series,
                bounds.size(),
            ),
            Self::Home(screen) => screen.grounded(bounds, at),
            Self::Wall(_) | Self::Person(_) | Self::Franchise(_) => None,
        }
    }

    /// Place the words of a title's page for the weight they draw in. Every
    /// other screen draws regular words.
    pub fn weigh(&mut self, weight: Weight) {
        match self {
            Self::Movie(screen) => screen.weigh(weight),
            Self::Series(screen) => screen.weight = weight,
            Self::Home(_) | Self::Wall(_) | Self::Person(_) | Self::Franchise(_) => {}
        }
    }

    /// The logo of the title this screen's words are about.
    pub fn logo(&self, bounds: Rectangle) -> Option<Logo> {
        let (library, art, size) = match self {
            Self::Movie(screen) => (&screen.library, &screen.logo, curtain::logo_decode(bounds)),
            Self::Series(screen) => (&screen.library, &screen.logo, curtain::logo_decode(bounds)),
            Self::Home(screen) => {
                let title = screen.banner()?.focused()?;
                (&title.item.library, &title.logo, banner::LOGO)
            }
            _ => return None,
        };
        Some(Logo {
            library: library.clone(),
            art: art.clone(),
            size,
        })
    }

    /// The grounds one press away from the one this screen draws: the
    /// banner's titles on either side.
    pub fn beside(&self, bounds: Rectangle) -> Vec<Request> {
        match self {
            Self::Home(screen) => screen.beside(bounds),
            _ => Vec::new(),
        }
    }

    /// The view of this screen, with its art drawn from the store. Only
    /// the two screens a title plays from draw the loading state, and
    /// every other screen ignores it, because a press enters that state
    /// on one of those two and no press reaches a screen while it runs.
    ///
    /// `faces` are the pictures of the people, which the home page and a
    /// franchise page draw in the circles of the room.
    pub fn view<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        faces: &'a Faces,
        drawing: Drawing<'a>,
    ) -> Element<'a, Infallible, Theme, Renderer> {
        let Drawing {
            footing, held, at, ..
        } = drawing;
        match self {
            Self::Home(screen) => screen.view(store, faces, footing, held, at),
            Self::Wall(screen) => screen.view(store, faces, held, at),
            Self::Movie(screen) => screen.view(store, faces, drawing),
            Self::Series(screen) => screen.view(store, faces, drawing),
            Self::Person(screen) => screen.view(store, faces, held, at),
            Self::Franchise(screen) => screen.view(store, faces, at),
        }
    }

    /// The rectangle the browser's focus outline goes to on this screen at
    /// these bounds, at the place every scroll comes to rest. Every screen
    /// answers it and draws no focus mark of its own, so one outline
    /// travels from the focus a press left to the focus it reached.
    /// Nothing where the screen holds nothing to focus, such as a wall
    /// with no slots.
    pub fn marked(&self, bounds: Rectangle) -> Option<Rectangle> {
        match self {
            Self::Home(screen) => screen.marked(bounds),
            Self::Wall(screen) => screen.marked(bounds),
            Self::Movie(screen) => screen.marked(bounds),
            Self::Series(screen) => screen.marked(bounds),
            Self::Person(screen) => screen.marked(bounds),
            Self::Franchise(screen) => screen.marked(bounds),
        }
    }

    /// Follow the places this screen's scrolls go to at these bounds: ease
    /// there on the pace of a press, or snap there where nothing pressed.
    /// The answer is the second the last scroll comes to rest, and a
    /// screen that eases no scroll answers that it rested long ago.
    pub fn follow(&mut self, bounds: Rectangle, at: f64, pace: Option<f64>) -> f64 {
        match self {
            Self::Home(screen) => screen.follow(bounds, at, pace),
            Self::Wall(screen) => screen.follow(bounds, at, pace),
            Self::Movie(screen) => screen.follow(bounds, at, pace),
            Self::Series(screen) => screen.follow(bounds, at, pace),
            Self::Person(screen) => screen.follow(bounds, at, pace),
            Self::Franchise(screen) => screen.follow(bounds, at, pace),
        }
    }

    /// The loading state's front layer, which the frame draws over the
    /// dim of the room: the mark and the logo on its way to the centre. A
    /// screen a title never plays from draws none, the way it draws no curtain
    /// under it.
    pub fn front<'a, A: Art>(
        &'a self,
        store: &'a RefCell<A>,
        footing: &'a Footing,
        curtain: Curtain<'a>,
        at: f64,
    ) -> Option<Element<'a, Infallible, Theme, Renderer>> {
        match self {
            Self::Movie(screen) => Some(screen.front(store, footing, curtain, at)),
            Self::Series(screen) => Some(screen.front(store, footing, curtain, at)),
            Self::Home(_) | Self::Wall(_) | Self::Person(_) | Self::Franchise(_) => None,
        }
    }
}

/// What one frame gives the screen it draws.
#[derive(Debug, Clone, Copy)]
pub struct Drawing<'a> {
    /// The ground a title's page stands on, and the colors of what stands on
    /// it.
    pub footing: &'a Footing,
    /// The loading state over the page, while a play starts.
    pub curtain: Option<Curtain<'a>>,
    /// Whether the screen holds focus. The browser's strip takes focus off
    /// the screen under it, and the outline goes to the strip, so a screen
    /// then draws nothing as focused, such as the fill of a focused bar or
    /// the taller bar under a focused mark.
    pub held: bool,
    /// The second the frame draws, which a scroll eases on.
    pub at: f64,
    /// The wall clock's reading, which a title's playback row names its end
    /// time from.
    pub now: crate::clock::Time,
}

/// One title, as a wall slot or a strip poster draws it. Every item
/// carries its own library and kind, because a select opens the page for
/// the slot's kind and a wall may span libraries. The id is what a descent
/// carries. `episode` is what an
/// episode slot carries: the series a select opens and the numbers it
/// opens on, and an item that holds one draws as a still. `art_library` is
/// the library the art resolves against, where that is not the item's own:
/// a franchise slot opens in the `Library` of kind franchises, and its art
/// may be a member's poster on the member's own volume.
/// The caption is the words the card leads with, `under` is its second
/// line, and `line` is what the focused slot of a one-line wall shows.
/// `fitted` and `under_fitted` are those two lines cut by the shaper to
/// the band the card draws them in, so no frame measures them and no
/// line runs past its cell. A strip cuts every card at its read, and a
/// wall cuts the page of rows around its focus.
#[derive(Debug, Clone, PartialEq)]
pub struct Item {
    pub library: String,
    pub art_library: String,
    pub kind: String,
    pub id: String,
    pub name: String,
    /// The item's release date as the catalog holds it, which the wall's
    /// rail reads its years and decades off.
    pub released: String,
    /// The title's rating out of ten on a wall in a rating order, which the
    /// wall's rail reads its bands off, and nothing on every other wall.
    pub score: Option<Score>,
    pub caption: String,
    pub fitted: String,
    pub line: facts::Line,
    pub under: String,
    pub under_fitted: String,
    /// Whether the card's first line is the film's tagline, which draws
    /// in the italic face, and not the title, which draws in the roman
    /// one.
    pub tagline: bool,
    pub art: String,
    /// The posters a shelf draws as a mosaic, each with the library it
    /// resolves against. Only a library and a genre carry any; every
    /// other item draws the one art beside it.
    pub tiles: Vec<(String, String)>,
    pub episode: Option<InSeries>,
    /// How many episodes of a folded show are current, and zero on every
    /// other item.
    pub new: usize,
    /// How far a play of the work reached, on the slots of the
    /// continue-watching row, and nothing on every other item.
    pub progress: Option<Played>,
    /// How far the people watching got in a film, which every poster of
    /// a film draws. See [`reached`].
    pub reached: reached::Reached,
    // The franchise member a press opens the franchise page on. It is set
    // only on a card of the continue-watching row whose first reason is a
    // franchise, and it is nothing on every other item.
    pub franchise: Option<InFranchise>,
    /// Whether a search met only an episode's title or a plot, and not a
    /// name of the work.
    pub aside: bool,
    /// The people who recommended the title to somebody at the screen, by
    /// their `Person` names, the newest first. The card draws them in place
    /// of the words it leads with.
    pub by: Vec<String>,
    /// Whether the second line is the title that a search matched, which can
    /// be a long one.
    pub matched: bool,
    /// The line of dialogue a search found the work by. The card is then
    /// the frame of that moment with the line under it, and a press opens
    /// the page at the line.
    pub said: Option<Box<Said>>,
}

// The franchise page a card opens and the member its focus lands on, by
// the member's position in story order.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct InFranchise {
    pub library: String,
    pub id: String,
    pub position: i64,
    // The member's runs, as the catalog's entry holds them: (season,
    // episode) pairs, where episode zero is a whole season, and an empty
    // list is the whole show.
    pub runs: Vec<(i64, i64)>,
}

impl InFranchise {
    /// Whether one aired episode is inside the member's runs, by the rule
    /// the catalog's entry uses. The series page cuts its next-episode walk
    /// with it, so a press on the second half of a show lands in that half.
    pub fn covers(&self, season: i64, episode: i64) -> bool {
        crate::catalog::franchise::covers(&self.runs, season, episode)
    }
}

/// An episode as a card of the continue-watching row, the up-next offer,
/// and the loading state name it: the episode number in two digits, as
/// every still spells it, and the title, `E06 · Delusion`.
pub fn episode_caption(episode: i64, title: &str) -> String {
    format!("E{episode:02} · {title}")
}

impl Item {
    /// One slot as an item, with both caption lines built once here, at
    /// the read, and not on every frame.
    /// A still reads as its episode title over the series, the numbers,
    /// and the runtime. A work whose parts are all `as` runs reads as the
    /// character over the title and the year.
    /// Every other slot leads with the words its kind leads with, a
    /// film's tagline or a title.
    /// The second line under those words is one of four: the parts a
    /// person's strip credits with the year; the kind word with the year
    /// where that strip credits none; the year and the runtime on a set's
    /// strip, where every member is a film and the kind word says nothing;
    /// or the facts line: the year, a series' season count, the runtime,
    /// and the rating. On a wall in a rating order, the facts line starts
    /// with the title's rating out of ten. A search hit that matched only an alternate title
    /// carries that title in place of any of the four.
    pub fn of(query: &Query, slot: Slot) -> Self {
        Self::spelled(slot, spelling(query))
    }

    /// One slot of the continue-watching row as an item. No query stands
    /// behind it, because the row is read from the progress store and not
    /// from a wall, so its card takes the facts spelling every slot outside
    /// a person's or a set's strip takes.
    // The second line is `under`, the reasons the row gives for the card,
    // and `franchise` is the member a press opens where the first reason is a
    // franchise.
    // An episode card leads with the episode number and the title, `E06 ·
    // Delusion`, two digits as every still spells them.
    pub fn resumed(slot: Slot, under: String, franchise: Option<InFranchise>) -> Self {
        let caption = slot
            .episode
            .as_ref()
            .map(|place| episode_caption(place.episode, &slot.title));
        let mut item = Self::spelled(slot, Spelling::Facts);
        if let Some(caption) = caption {
            item.fitted = caption.clone();
            item.caption = caption;
        }
        item.under_fitted = under.clone();
        item.under = under;
        item.franchise = franchise;
        item
    }

    // One slot as an item, with both caption lines cut to the spelling the
    // read asked for.
    pub(crate) fn spelled(slot: Slot, spelling: Spelling) -> Self {
        let year = facts::year(&slot.released);
        let numbers = slot
            .episode
            .as_ref()
            .map(|place| facts::numbered(place.season, place.episode))
            .unwrap_or_default();
        let series = slot
            .episode
            .as_ref()
            .map(|place| place.name.as_str())
            .unwrap_or_default();
        let runtime = facts::runtime(slot.duration);
        let work = facts::Work {
            released: &slot.released,
            seasons: slot.seasons,
            duration: slot.duration,
            rating: &slot.rating,
        };
        let line = match slot.episode.is_some() {
            true => facts::Line::of(&[series, &numbers]),
            false => {
                let facts = facts::work_facts(&work, Released::Year);
                let mut parts = vec![slot.title.as_str()];
                parts.extend(facts.iter().map(String::as_str));
                facts::Line::of(&parts)
            }
        };
        let facts = facts::work_line(&work, Released::Year);
        // A wall in a rating order leads its facts with the number it is
        // ordered by, and no other read answers one. It comes first because
        // the cut takes the end of a line.
        let score = slot.score.map(|score| score.to_string());
        let facts = facts::joined(&[score.as_deref().unwrap_or_default(), &facts]);
        // A set's strip leaves the rating out, because the films of one
        // set carry much the same rating.
        let set = facts::work_line(&facts::Work { rating: "", ..work }, Released::Year);
        // A whole show folded into one still reads the way one episode of
        // it does, so every still of a strip reads the same. The character
        // leads a work only where every part left is an `as` run.
        let leads = leading(&slot);
        let tagged = tagged(&slot);
        let (caption, under, tagline) = match (&slot.episode, spelling, played(&slot.parts)) {
            (Some(_), _, _) => (
                slot.title.clone(),
                facts::joined(&[series, &numbers, &runtime]),
                false,
            ),
            (None, Spelling::Parts, Some(character)) => {
                (character, facts::joined(&[&slot.title, year]), false)
            }
            (None, Spelling::Parts, None) => (
                leads,
                match slot.parts.is_empty() {
                    true => facts::joined(&[facts::kind_word(&slot.kind), year]),
                    false => facts::joined(&[&slot.parts, year]),
                },
                tagged,
            ),
            (None, Spelling::Set, _) => (leads, set, tagged),
            (None, Spelling::Anniversary(today), _) => match marked(&slot.released, today) {
                Some(words) => (
                    words,
                    facts::date_worded(&slot.released, &today.iso()),
                    false,
                ),
                None => (leads, facts, tagged),
            },
            (None, Spelling::Facts, _) => (leads, facts, tagged),
        };
        // A search hit that matched only an alternate title names that
        // title under its card, because the title the card shows does
        // not say why the hit is there.
        let under = match slot.matched.is_empty() {
            true => under,
            false => slot.matched.clone(),
        };
        // A film the viewers and the critics disagreed on is in its list
        // for its two scores, so they take the second line.
        let under = match &slot.scores {
            Some(scores) => scores.words(),
            None => under,
        };
        // A card of the shared strip for the people who died lately is there
        // for the person, so it leads with their name over the years of their
        // life. The poster has the title.
        let (caption, under, tagline) = match slot.remembers {
            Some(life) => (life.name, life.years, false),
            None => (caption, under, tagline),
        };
        // A line of dialogue leads its card, in the italic face a film's own
        // tagline takes. Under it are the title and the time of the line,
        // because the frame shows neither.
        let (caption, under, tagline) = match &slot.said {
            None => (caption, under, tagline),
            Some(said) => {
                let time = progress::position(said.at, 0);
                let title = match &slot.episode {
                    Some(place) => facts::joined(&[&place.name, &numbers]),
                    None => facts::joined(&[&slot.title, year]),
                };
                let under = facts::joined(&[&title, &time]);
                (said.quote.cut(|_| true), under, true)
            }
        };
        Self {
            library: slot.library,
            art_library: String::new(),
            kind: slot.kind,
            id: slot.id,
            name: slot.title,
            released: slot.released,
            score: slot.score,
            fitted: caption.clone(),
            caption,
            line,
            under_fitted: under.clone(),
            under,
            tagline,
            art: slot.art,
            tiles: Vec::new(),
            episode: slot.episode,
            new: slot.new,
            progress: slot.progress,
            reached: Default::default(),
            franchise: None,
            aside: slot.aside,
            by: slot.recommenders,
            matched: !slot.matched.is_empty(),
            said: slot.said,
        }
    }

    /// Both lines of the card cut by the shaper to a band of this width,
    /// each at the size it draws at, so the smaller second line keeps
    /// the words the first would have lost.
    pub fn fit(&mut self, band: f32) {
        let under = card::under_room(band);
        self.fitted = match &self.said {
            // The cut keeps the words the search met, wherever in the line
            // they are.
            Some(said) => {
                let quote = said.quote.cut(|text| card::fits(text, band));
                card::cut(&quote, band)
            }
            None => card::cut(&self.caption, band),
        };
        self.under_fitted = match (&self.said, self.under.rsplit_once(facts::BETWEEN)) {
            // The time of a line ends the second line, and a long title gives
            // way to it.
            (Some(_), Some((title, time))) => {
                let time = format!("{}{time}", facts::BETWEEN);
                let room = under - card::under_width(&time);
                format!("{}{time}", card::under_cut(title, room))
            }
            // A title that matched a search is why the card is there, so it
            // keeps as much of its text as fits.
            _ if self.matched => card::under_cut(&self.under, under),
            // A fact that does not fit goes whole, so no card ends on a part of
            // a rating.
            _ => card::under_cut(&whole_facts(&self.under, under), under),
        };
    }
}

// The run of whole facts that fits this band, with the facts that do not fit
// dropped from the end. The first fact always stays. A run that is too wide
// by a few pixels draws with less space around its dots, so a film keeps its
// rating under a poster.
fn whole_facts(facts: &str, band: f32) -> Cow<'_, str> {
    let mut kept = facts;
    while card::under_width(kept) > band
        && let Some((shorter, _)) = kept.rsplit_once(facts::BETWEEN)
    {
        let closer = facts::closer(kept);
        if card::under_width(&closer) <= band {
            return closer.into();
        }
        kept = shorter;
    }
    kept.into()
}

/// Every card of a strip, cut at the read to the band its own ratio
/// draws it in. A strip slot is one poster or one still wide, so the band
/// is a constant of the strip and not of the frame.
pub fn fitted_strip(items: &mut [Item]) {
    for item in items.iter_mut() {
        item.fit(strip::caption_width(item.ratio()));
    }
}

// Which of the four spellings a card's two lines take. A person's strip
// credits the parts, a set's strip carries the year and the runtime, a
// strip of anniversaries leads with the years since the release over its
// date, and every other slot carries the facts.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum Spelling {
    Facts,
    Parts,
    Set,
    Anniversary(Date),
}

// The spelling the slots of one query take.
fn spelling(query: &Query) -> Spelling {
    match query {
        Query::Person { .. } | Query::Remembered { .. } => Spelling::Parts,
        Query::Set { .. } => Spelling::Set,
        Query::Anniversaries { today } => Spelling::Anniversary(*today),
        _ => Spelling::Facts,
    }
}

// The words a film's anniversary near this day leads its card with: `30
// years`, or `30 years today`. Nothing where the film reaches none.
fn marked(released: &str, today: Date) -> Option<String> {
    let found = anniversary::of(released, today)?;
    let years = facts::counted(found.years, "years");
    Some(match found.on == today {
        true => format!("{years} today"),
        false => years,
    })
}

// The words a card leads with: a film's tagline where the .nfo file held
// one, and the title everywhere else. A film's poster carries its title,
// so the card says something the poster cannot; a series is known by its
// name.
fn leading(slot: &Slot) -> String {
    match tagged(slot) {
        true => slot.tagline.clone(),
        false => slot.title.clone(),
    }
}

// Whether the words a card leads with are the film's tagline.
fn tagged(slot: &Slot) -> bool {
    slot.kind == MOVIES && !slot.tagline.is_empty()
}

// The kind a movie row carries, the one kind whose card leads with a
// tagline.
const MOVIES: &str = "movies";

// The characters of a parts line without the `as `, joined the way the
// parts were, and nothing where a part is not an `as` run, because then
// the parts line still says which role was which.
fn played(parts: &str) -> Option<String> {
    let runs = credits::runs(parts);
    if runs.is_empty() || !runs.iter().all(|run| run.starts_with(credits::AS)) {
        return None;
    }
    Some(
        runs.iter()
            .map(|run| &run[credits::AS.len()..])
            .collect::<Vec<&str>>()
            .join(", "),
    )
}

impl Card for Item {
    fn art(&self) -> &str {
        &self.art
    }

    fn ratio(&self) -> f32 {
        match self.episode.is_some() || self.said.is_some() {
            true => STILL,
            false => POSTER,
        }
    }

    // The art resolves against the library that holds it, which is the
    // item's own unless the item names another.
    fn library(&self) -> &str {
        match self.art_library.is_empty() {
            true => &self.library,
            false => &self.art_library,
        }
    }

    fn name(&self) -> &str {
        &self.name
    }

    fn caption(&self) -> &str {
        &self.caption
    }

    fn fitted(&self) -> &str {
        &self.fitted
    }

    fn under_fitted(&self) -> &str {
        &self.under_fitted
    }

    fn under(&self) -> &str {
        &self.under
    }

    fn line_fitting(&self, fits: &dyn Fn(&str) -> bool) -> &str {
        self.line.fitting(fits)
    }

    fn by(&self) -> &[String] {
        &self.by
    }

    fn leads_with_tagline(&self) -> bool {
        self.tagline
    }

    fn tiles(&self) -> &[(String, String)] {
        &self.tiles
    }

    fn moment(&self) -> Option<&Moment> {
        self.said.as_ref()?.frame.as_ref()
    }

    fn new_episodes(&self) -> usize {
        self.new
    }

    fn watched(&self) -> Option<f32> {
        self.reached
            .share
            .or_else(|| self.progress.map(|played| played.fraction()))
    }

    fn faces(&self) -> &[crate::audience::Viewer] {
        &self.reached.faces
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::memoriam::Life;
    use crate::catalog::{Fold, GenreSort, Sort};

    const LIBRARY: &str = "sample/features";

    fn library() -> Query {
        Query::Library {
            library: LIBRARY.into(),
            sort: Sort::default(),
        }
    }

    fn specimen() -> Slot {
        Slot {
            library: LIBRARY.into(),
            kind: "movies".into(),
            id: "movie:sample:1".into(),
            title: "Specimen 0001".into(),
            released: "1987-04-02".into(),
            art: "posters/1.jpg".into(),
            duration: 5_820,
            rating: "PG-13".into(),
            score: None,
            tagline: String::new(),
            parts: String::new(),
            episode: None,
            new: 0,
            seasons: 0,
            progress: None,
            matched: String::new(),
            remembers: None,
            scores: None,
            aside: false,
            said: None,
            recommenders: Vec::new(),
        }
    }

    #[test]
    fn a_slot_carries_the_facts_its_row_holds() {
        let item = Item::of(&library(), specimen());
        assert_eq!(item.line.words(), "Specimen 0001 · 1987 · 1h 37m · PG-13");
        assert_eq!(item.name, "Specimen 0001");
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "1987 · 1h 37m · PG-13");
        assert_eq!(item.art, "posters/1.jpg");
        assert_eq!(item.library(), LIBRARY);
        assert_eq!(item.kind, "movies");
        assert_eq!(item.ratio(), POSTER);
    }

    #[test]
    fn an_episode_leads_with_its_own_title_over_its_show_and_draws_as_a_still() {
        let query = Query::Released {
            fold: crate::catalog::Fold::Airing,
        };
        let item = Item::of(
            &query,
            Slot {
                kind: "episodes".into(),
                id: "episode:sample:1".into(),
                title: "Segment 04".into(),
                released: "2026-09-01".into(),
                duration: 2_760,
                episode: Some(InSeries {
                    series: "series:sample:03".into(),
                    name: "Serial 03".into(),
                    season: 3,
                    episode: 4,
                }),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Segment 04");
        assert_eq!(item.line.words(), "Serial 03 · S03\u{a0}·\u{a0}E04");
        assert_eq!(item.under(), "Serial 03 · S03\u{a0}·\u{a0}E04 · 46m");
        assert_eq!(item.ratio(), STILL);
        assert_eq!(item.kind, "episodes");
    }

    #[test]
    fn a_folded_show_reads_the_way_one_episode_of_it_does() {
        let query = Query::Released {
            fold: Fold::Shows { today: 0 },
        };
        let item = Item::of(
            &query,
            Slot {
                kind: "episodes".into(),
                id: "series:sample:03".into(),
                title: "Segment 08".into(),
                released: "2026-09-01".into(),
                duration: 3_120,
                new: 2,
                episode: Some(InSeries {
                    series: "series:sample:03".into(),
                    name: "Serial 03".into(),
                    season: 4,
                    episode: 8,
                }),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Segment 08");
        assert_eq!(item.under(), "Serial 03 · S04\u{a0}·\u{a0}E08 · 52m");
        assert_eq!(item.line.words(), "Serial 03 · S04\u{a0}·\u{a0}E08");
        assert_eq!(item.ratio(), STILL);
        assert_eq!(item.new_episodes(), 2);
    }

    #[test]
    fn a_films_card_leads_with_its_tagline_and_keeps_its_title_as_its_name() {
        let item = Item::of(
            &library(),
            Slot {
                tagline: "One of a kind.".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "One of a kind.");
        assert_eq!(item.under(), "1987 · 1h 37m · PG-13");
        assert_eq!(item.name(), "Specimen 0001");
        assert_eq!(item.line.words(), "Specimen 0001 · 1987 · 1h 37m · PG-13");
    }

    #[test]
    fn a_film_the_nfo_held_no_tagline_for_leads_with_its_title() {
        assert_eq!(Item::of(&library(), specimen()).caption(), "Specimen 0001");
    }

    #[test]
    fn a_series_card_leads_with_its_title_whatever_its_tagline_says() {
        let item = Item::of(
            &library(),
            Slot {
                tagline: "One of a kind.".into(),
                ..serial()
            },
        );
        assert_eq!(item.caption(), "Serial 03");
        assert_eq!(item.under(), "2004 · 5 seasons · TV-14");
    }

    #[test]
    fn a_persons_card_of_a_film_leads_with_the_tagline_over_the_parts_and_the_year() {
        let item = Item::of(
            &person(),
            Slot {
                tagline: "One of a kind.".into(),
                parts: "Director, Writer".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "One of a kind.");
        assert_eq!(item.under(), "Director, Writer · 1987");
    }

    #[test]
    fn a_card_cuts_both_its_lines_to_the_band_it_is_given() {
        let mut item = Item::of(
            &library(),
            Slot {
                title: "W".repeat(60),
                ..specimen()
            },
        );
        item.fit(210.0);
        assert!(item.fitted().ends_with('\u{2026}'));
        assert!(
            crate::views::text::measured(
                item.fitted(),
                crate::look::Typeface::regular(crate::look::CAPTION)
            ) <= 210.0
        );
        assert_eq!(item.under_fitted(), item.under());
        item.fit(150.0);
        assert_eq!(item.under_fitted(), "1987 \u{b7} 1h 37m");
    }

    #[test]
    fn every_card_of_a_strip_is_cut_to_the_band_its_own_ratio_draws_in() {
        let mut items = vec![
            Item::of(
                &library(),
                Slot {
                    title: "W".repeat(60),
                    ..specimen()
                },
            ),
            Item::of(
                &library(),
                Slot {
                    title: "W".repeat(60),
                    episode: Some(InSeries::default()),
                    ..specimen()
                },
            ),
        ];
        fitted_strip(&mut items);
        let poster = crate::views::text::measured(
            items[0].fitted(),
            crate::look::Typeface::regular(crate::look::CAPTION),
        );
        let still = crate::views::text::measured(
            items[1].fitted(),
            crate::look::Typeface::regular(crate::look::CAPTION),
        );
        assert!(poster <= strip::caption_width(POSTER));
        assert!(still > poster);
    }

    #[test]
    fn a_recency_slot_of_a_title_is_captioned_with_the_title() {
        let query = Query::Added {
            fold: crate::catalog::Fold::Titles,
        };
        assert_eq!(Item::of(&query, specimen()).caption(), "Specimen 0001");
    }

    fn person() -> Query {
        Query::Person {
            library: LIBRARY.into(),
            path: ".contributors/A Player".into(),
        }
    }

    #[test]
    fn a_persons_work_is_captioned_with_its_title_over_its_parts_and_its_year() {
        let item = Item::of(
            &person(),
            Slot {
                parts: "Director, as The Part".into(),
                duration: 0,
                rating: String::new(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(fitting(&item, 80), "Specimen 0001 · 1987");
        assert_eq!(item.under(), "Director, as The Part · 1987");
    }

    #[test]
    fn a_persons_work_with_no_parts_left_reads_its_kind_and_its_year() {
        let item = Item::of(
            &person(),
            Slot {
                parts: String::new(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "Film · 1987");
    }

    #[test]
    fn a_title_on_a_recency_strip_carries_its_facts_under_it() {
        let item = Item::of(&Query::Added { fold: Fold::Airing }, specimen());
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "1987 · 1h 37m · PG-13");
    }

    #[test]
    fn a_title_on_a_wall_in_a_rating_order_leads_its_facts_with_the_rating() {
        let query = Query::Library {
            library: LIBRARY.into(),
            sort: Sort::Lowest,
        };
        let rated = Slot {
            score: Score::of(3.4),
            ..specimen()
        };
        let item = Item::of(&query, rated);
        assert_eq!(item.under(), "3.4 · 1987 · 1h 37m · PG-13");
        assert_eq!(item.score, Score::of(3.4));

        let unrated = Item::of(&query, specimen());
        assert_eq!(unrated.under(), "1987 · 1h 37m · PG-13");
    }

    #[test]
    fn a_card_that_stands_for_a_person_leads_with_the_name_over_the_years() {
        let mut item = Item::of(
            &Query::InMemoriam { today: TODAY },
            Slot {
                tagline: "One of a kind.".into(),
                remembers: Some(Life {
                    name: "Ada Maximiliana Example-Specimen".into(),
                    years: "1930\u{2013}2026".into(),
                }),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Ada Maximiliana Example-Specimen");
        assert_eq!(item.name(), "Specimen 0001");
        assert!(!item.leads_with_tagline());

        item.fit(strip::caption_width(POSTER));

        assert!(item.fitted().ends_with('\u{2026}'));
        assert_eq!(item.under_fitted(), "1930\u{2013}2026");
    }

    // The day the anniversary cards below are read on.
    const TODAY: Date = Date {
        year: 2027,
        month: 4,
        day: 2,
    };

    fn anniversaries(released: &str) -> Item {
        Item::of(
            &Query::Anniversaries { today: TODAY },
            Slot {
                released: released.into(),
                tagline: "One of a kind.".into(),
                ..specimen()
            },
        )
    }

    #[test]
    fn an_anniversary_card_leads_with_the_years_over_the_date_of_the_release() {
        let cases = [
            ("1987-04-02", "40 years today", "April 2, 1987"),
            ("1987-04-07", "40 years", "April 7, 1987"),
            ("2002-03-30", "25 years", "March 30, 2002"),
        ];
        for (released, caption, under) in cases {
            let item = anniversaries(released);
            assert_eq!((item.caption(), item.under()), (caption, under));
            assert!(!item.leads_with_tagline());
            assert_eq!(item.name(), "Specimen 0001");
        }
    }

    #[test]
    fn a_film_with_no_anniversary_near_the_day_keeps_the_card_of_every_strip() {
        let item = anniversaries("1988-04-02");
        assert_eq!(item.caption(), "One of a kind.");
        assert_eq!(item.under(), "1988 · 1h 37m · PG-13");
        assert!(item.leads_with_tagline());
    }

    #[test]
    fn a_disputed_films_card_carries_both_its_scores_under_it() {
        let item = Item::of(
            &Query::Disputed {
                side: crate::catalog::reception::Side::Viewers,
            },
            Slot {
                scores: Some(crate::catalog::reception::Scores {
                    imdb: 76,
                    metacritic: 30,
                    tomatometer: 34,
                }),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "IMDb 7.6 · Critics 30");
    }

    // The widest line of scores a card can hold still draws whole.
    #[test]
    fn the_scores_of_a_disputed_film_fit_the_band_of_a_poster() {
        let words = crate::catalog::reception::Scores {
            imdb: 68,
            metacritic: 100,
            tomatometer: 100,
        }
        .words();
        let band = card::under_room(strip::caption_width(POSTER));
        assert!(whole_facts(&words, band).ends_with("Critics 100"));
    }

    // A band that holds the season and not the episode leaves out both numbers,
    // because a season alone does not say which episode the card is.
    #[test]
    fn a_card_too_narrow_for_the_episode_does_not_name_the_season_alone() {
        let mut item = Item::of(
            &library(),
            Slot {
                episode: Some(crate::catalog::InSeries {
                    series: "series:1".into(),
                    name: "The Lamplighters".into(),
                    season: 1,
                    episode: 5,
                }),
                ..specimen()
            },
        );
        let season = card::under_width("The Lamplighters \u{b7} S01");
        item.fit(season);
        assert_eq!(item.under_fitted(), "The Lamplighters");
        item.fit(season + 80.0);
        assert!(
            item.under_fitted().contains("E05"),
            "{}",
            item.under_fitted()
        );
    }

    // The second line of a search hit names the episode that matched, so a
    // long title of an episode is cut and does not go whole.
    #[test]
    fn a_hit_shows_the_start_of_a_long_title_of_an_episode() {
        let mut item = Item::of(
            &library(),
            Slot {
                matched: "S01 \u{b7} E05 \u{b7} A Very Long Goodbye to the Lamplighters".into(),
                ..specimen()
            },
        );
        item.fit(250.0);
        let under = item.under_fitted();
        assert!(under.starts_with("S01 \u{b7} E05 \u{b7} A Very"), "{under}");
        assert!(under.ends_with('\u{2026}'), "{under}");
    }

    // The year, the runtime, and the rating of a film stay together under a
    // poster of a strip, with less space around the dots where they need it.
    #[test]
    fn a_film_keeps_its_rating_under_the_poster_of_a_strip() {
        for (rating, under) in [
            ("R", "1987 \u{b7} 1h 37m \u{b7} R"),
            (
                "PG-13",
                "1987\u{200a}\u{b7}\u{200a}1h 37m\u{200a}\u{b7}\u{200a}PG-13",
            ),
            (
                "TV-MA",
                "1987\u{200a}\u{b7}\u{200a}1h 37m\u{200a}\u{b7}\u{200a}TV-MA",
            ),
        ] {
            let mut item = Item::of(
                &library(),
                Slot {
                    rating: rating.into(),
                    ..specimen()
                },
            );
            item.fit(strip::caption_width(POSTER));
            assert_eq!(item.under_fitted(), under);
        }
    }

    // The strip of what somebody recommended draws whole facts under the
    // faces, so a series loses its rating and not a part of it.
    #[test]
    fn a_recommended_series_drops_the_fact_that_does_not_fit() {
        let query = Query::Recommended {
            room: Room::default(),
        };
        let mut item = Item::of(
            &query,
            Slot {
                recommenders: vec!["bo".into()],
                ..serial()
            },
        );
        item.fit(strip::caption_width(POSTER));
        assert_eq!(item.under_fitted(), "2004 · 5 seasons");
        assert_eq!(item.by(), ["bo".to_string()]);
    }

    // One serial as a slot of the strip that read it: five seasons, and
    // the columns a series row carries.
    fn serial() -> Slot {
        Slot {
            kind: "series".into(),
            id: "series:sample:03".into(),
            title: "Serial 03".into(),
            released: "2004-09-22".into(),
            duration: 0,
            rating: "TV-14".into(),
            seasons: 5,
            ..specimen()
        }
    }

    #[test]
    fn a_series_carries_its_season_count_between_its_year_and_its_rating() {
        let genre = Query::Genre {
            name: "Mystery".into(),
            order: crate::catalog::Order::Released,
            sort: GenreSort::default(),
        };
        let item = Item::of(&genre, serial());
        assert_eq!(item.caption(), "Serial 03");
        assert_eq!(item.under(), "2004 · 5 seasons · TV-14");
        assert_eq!(item.ratio(), POSTER);
    }

    // The focused line of a one-line wall names the same facts as the
    // card, so a series' line carries its season count too.
    #[test]
    fn a_series_line_names_its_season_count_as_its_card_does() {
        let item = Item::of(&library(), serial());
        assert_eq!(item.line.words(), "Serial 03 · 2004 · 5 seasons · TV-14");
    }

    #[test]
    fn a_series_of_one_season_and_a_series_of_none_read_in_their_own_words() {
        let genre = Query::Genre {
            name: "Mystery".into(),
            order: crate::catalog::Order::Released,
            sort: GenreSort::default(),
        };
        let one = Item::of(
            &genre,
            Slot {
                seasons: 1,
                ..serial()
            },
        );
        assert_eq!(one.under(), "2004 · 1 season · TV-14");
        let none = Item::of(
            &genre,
            Slot {
                seasons: 0,
                ..serial()
            },
        );
        assert_eq!(none.under(), "2004 · TV-14");
    }

    #[test]
    fn a_persons_card_of_a_series_leads_with_the_character_it_credits() {
        let item = Item::of(
            &person(),
            Slot {
                parts: "as The Part".into(),
                ..serial()
            },
        );
        assert_eq!(item.caption(), "The Part");
        assert_eq!(item.under(), "Serial 03 · 2004");
    }

    #[test]
    fn a_card_of_two_roles_keeps_its_title_over_the_parts_it_credits() {
        let item = Item::of(
            &person(),
            Slot {
                parts: "Director, as The Lead".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "Director, as The Lead · 1987");
    }

    #[test]
    fn a_card_of_two_characters_leads_with_both_of_them() {
        let item = Item::of(
            &person(),
            Slot {
                parts: "as One, as Two".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "One, Two");
        assert_eq!(item.under(), "Specimen 0001 · 1987");
    }

    #[test]
    fn a_card_leads_with_the_whole_name_of_a_character_with_a_comma_in_it() {
        let item = Item::of(
            &person(),
            Slot {
                parts: "as Arlo Vance, Jr.".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Arlo Vance, Jr.");
        assert_eq!(item.under(), "Specimen 0001 · 1987");
    }

    #[test]
    fn a_persons_card_of_a_series_with_no_parts_left_reads_its_kind_and_its_year() {
        let item = Item::of(&person(), serial());
        assert_eq!(item.under(), "Series · 2004");
    }

    #[test]
    fn a_title_on_a_genre_strip_carries_its_facts_under_it() {
        let genre = Query::Genre {
            name: "Western".into(),
            order: crate::catalog::Order::Released,
            sort: GenreSort::default(),
        };
        let item = Item::of(&genre, specimen());
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "1987 · 1h 37m · PG-13");
    }

    #[test]
    fn a_film_on_a_set_strip_carries_its_year_and_its_runtime_under_it() {
        let set = Query::Set {
            library: LIBRARY.into(),
            id: "set:sample:01".into(),
        };
        let item = Item::of(&set, specimen());
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(item.under(), "1987 · 1h 37m");
    }

    #[test]
    fn a_card_that_leads_with_a_tagline_says_so_and_every_other_card_does_not() {
        let tagged = Slot {
            tagline: "One of a kind.".into(),
            ..specimen()
        };
        let item = Item::of(&library(), tagged);
        assert_eq!(item.caption(), "One of a kind.");
        assert!(item.leads_with_tagline());
        assert!(!Item::of(&library(), specimen()).leads_with_tagline());
        assert!(!Item::of(&library(), serial()).leads_with_tagline());
    }

    // The facts that a band of this many characters holds.
    fn fitting(item: &Item, room: usize) -> &str {
        item.line_fitting(&|line| line.chars().count() <= room)
    }

    #[test]
    fn a_narrow_band_drops_a_slot_s_facts_from_the_end() {
        let item = Item::of(&library(), specimen());
        assert_eq!(fitting(&item, 37), "Specimen 0001 · 1987 · 1h 37m · PG-13");
        assert_eq!(fitting(&item, 36), "Specimen 0001 · 1987 · 1h 37m");
        assert_eq!(fitting(&item, 24), "Specimen 0001 · 1987");
        assert_eq!(fitting(&item, 19), "Specimen 0001");
        assert_eq!(fitting(&item, 4), "Specimen 0001");
    }

    #[test]
    fn a_slot_leaves_both_its_lines_as_the_words_they_are_until_a_strip_cuts_them() {
        let item = Item::of(
            &library(),
            Slot {
                title: "W".repeat(60),
                ..specimen()
            },
        );
        assert_eq!(item.fitted(), item.caption());
        assert_eq!(item.under_fitted(), item.under());
    }

    #[test]
    fn a_slot_leaves_out_what_its_row_does_not_hold() {
        let item = Item::of(
            &library(),
            Slot {
                id: "movie:sample:2".into(),
                title: "Specimen 0002".into(),
                ..Slot::default()
            },
        );
        assert_eq!(item.line.words(), "Specimen 0002");
        assert_eq!(fitting(&item, 4), "Specimen 0002");
    }

    #[test]
    fn a_hit_on_an_alternate_title_names_it_in_place_of_the_facts() {
        let query = Query::Search {
            text: "specimen four".into(),
        };
        let mut item = Item::of(
            &query,
            Slot {
                matched: "Specimen Four: The Long Return of the Specimen".into(),
                ..specimen()
            },
        );
        assert_eq!(item.caption(), "Specimen 0001");
        assert_eq!(
            item.under(),
            "Specimen Four: The Long Return of the Specimen"
        );
        item.fit(120.0);
        assert!(item.under_fitted().len() < item.under().len());
        assert!(item.under_fitted().starts_with("Specimen"));
    }
}
