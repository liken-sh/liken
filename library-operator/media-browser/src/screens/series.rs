// A series' page. One screen holds the whole series: a header over the
// backdrop, and under it a wall of episode stills in aired order, with a
// divider before each season's first row, a strip for each franchise the
// series belongs to after the last season, the stripes of credited
// people after those, the More from strip of one of its studios or
// networks, and the other studios. The header stays at the top of the
// frame while focus is on the wall, because it shows the focused
// episode's facts and plot. Once focus moves to a row under the seasons,
// the header shows no episode, and the page scrolls it away the way a
// movie's page scrolls its head.

mod episode;
mod layout;
// The motion of the page: where the focus outline goes, and how far the
// wall and each row under its seasons have scrolled while they ease to
// rest.
mod motion;
mod moves;
mod page;
mod pickup;
pub mod progress;
mod seasons;

use super::franchise::strips::{Place, Strips};
use super::movie::{marked_duration, row, watch};
use super::recommend::Told;
use super::{InFranchise, Step, facts, foot, stripes};
use crate::catalog::draw::Date;
use std::collections::HashSet;

use crate::catalog::{Progress, Room, SeriesDetails, Source, Work};
use crate::clock::{self, Time};
use crate::focus::Run;
use crate::motion::{Glide, Rows};
use crate::views::{Card, rail, ratings};

/// How many stills a row of the episode wall holds. A still is wider
/// than a poster, so the wall holds fewer across.
pub const COLUMNS: usize = crate::views::wall::STILLS.columns;

/// Where focus is on the page.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Focus {
    /// One button of the row, or the mark that recommends the series, which
    /// stands after the buttons.
    Buttons(usize),
    /// One still of the episode wall.
    Still(usize),
    /// One button of an episode's own row: the still it was opened from,
    /// and the button. Select on a still opens the row, in the header
    /// where the series' buttons draw, and back returns to the still.
    Episode(usize, usize),
    /// One mark on the status line under an episode's row: the still it
    /// was opened from, and the mark.
    EpisodeMark(usize, usize),
    /// One bar of the seasons rail.
    Rail(usize),
    /// One rung of the franchise strips: which strip, and the heading or
    /// the member in it.
    Franchise(usize, Place),
    /// One headshot of one stripe: the stripe, and the slot in it.
    Stripe(usize, usize),
    /// One slot of the More from strip: a title, or the See all slot
    /// after the last title.
    More(usize),
    /// One studio or network on the production line of the foot.
    Studio(usize),
}

/// One season, as the divider before its first row draws it.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Season {
    /// The aired season number.
    pub number: i64,
    /// The heading at the divider's left: the season, and its year where
    /// the first episode of the season holds one.
    pub name: String,
    /// Where the season's episodes sit in the wall's one order.
    pub run: Run,
}

/// One episode, as a still of the wall and as the facts the header shows
/// while that still has focus.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Still {
    /// The episode's id inside its library, which its files are read by.
    pub id: String,
    /// The aired season number. A play request carries it.
    pub season: i64,
    /// The aired episode number. A play request carries it.
    pub episode: i64,
    /// The name a person reads. A still with no art shows it.
    pub name: String,
    /// The card's first line under the still, the episode's own name,
    /// cut by the shaper at the read to one cell of the wall.
    pub fitted: String,
    /// The card's second line: the episode number in the page's own
    /// spelling, then the runtime, cut to the same cell.
    pub under: String,
    /// The header's line while this still has focus: the season and
    /// episode numbers and the name. The header cuts it to one line.
    pub facts: String,
    /// The header's second line while this still has focus: the runtime
    /// and the air date. It is a line of its own so a long name never
    /// pushes the date out of the header.
    pub aired: String,
    /// The episode's plot. The header draws it in place of the series'
    /// plot while this still has focus.
    pub plot: String,
    /// The running time in seconds, zero where the catalog holds none. A
    /// watched mark on an episode with no play of the audience's names it.
    pub duration: i64,
    /// The path the still draws: the episode's own still, or the art of
    /// its series where the catalog holds no still for the episode.
    /// Empty where the series holds no art either.
    pub art: String,
    /// How far the audience reached in this episode, or nothing where no
    /// play of theirs names it.
    pub progress: Option<Progress>,
}

impl Still {
    /// When a press on the episode row's first button would end, read at
    /// `now`, for the words beside the row.
    pub fn ends(&self, now: Time) -> String {
        let duration = marked_duration(self.progress.as_ref(), self.duration);
        clock::ends(now, watch::left(self.progress.as_ref(), duration))
    }

    /// What the status line under the episode's row says about where the
    /// audience stands, against the duration a mark would state.
    pub fn status(&self) -> watch::Status {
        watch::status(
            self.progress.as_ref(),
            None,
            marked_duration(self.progress.as_ref(), self.duration),
            false,
        )
    }
}

impl Card for Still {
    fn art(&self) -> &str {
        &self.art
    }

    fn name(&self) -> &str {
        &self.name
    }

    fn fitted(&self) -> &str {
        &self.fitted
    }

    fn under(&self) -> &str {
        &self.under
    }

    fn watched(&self) -> Option<f32> {
        progress::share(self.progress.as_ref())
    }
}

/// The series page: the words it draws, the art it draws them over, its
/// episodes in aired order, and where focus is. Every line is built once
/// here, at the read, and not on every frame.
#[derive(Debug)]
pub struct Series {
    /// The catalog's library column, `namespace/name`.
    pub library: String,
    /// The series' id inside that library.
    pub id: String,
    /// The name a person reads. The page draws it where the series has no
    /// logo.
    pub title: String,
    /// The path of the logo file, empty where the series has none.
    pub logo: String,
    /// The path of the backdrop file, empty where the series has none.
    pub backdrop: String,
    /// Whether the series holds a trailer file. That is what puts the
    /// button row over the wall.
    pub trailer: bool,
    /// The year, the season count, and the content rating, on one line.
    pub facts: String,
    /// The scores the ratings line draws, in the order it draws them. They
    /// are the series' own, so the line stays while a still holds focus.
    pub ratings: Vec<ratings::Score>,
    /// The tagline, empty where the .nfo file named none.
    pub tagline: String,
    /// The series' plot. The header draws it while no still holds focus:
    /// on a series with no episodes, and while a stripe holds focus.
    pub plot: String,
    /// The franchises the series belongs to, one strip each, between the
    /// last season and the stripes.
    pub franchises: Strips,
    /// The credited people, as the stripes after the last season.
    pub stripes: stripes::Stripes,
    /// The studios and networks the series' body names, except the one
    /// the More from strip is about. The foot draws them whatever episode
    /// holds focus.
    pub studios: Vec<String>,
    /// The other titles of the first studio or network that made enough
    /// of them, after the stripes, or nothing where none did.
    pub more: Option<foot::more::More>,
    /// The studios and the focused episode's files, as the block after the
    /// last stripe.
    pub foot: foot::Foot,
    /// The seasons, in aired order, one divider each.
    pub seasons: Vec<Season>,
    /// Every episode of the series, in aired order.
    pub stills: Vec<Still>,
    /// The bars of the rail beside the wall, one per season or per range
    /// of seasons, and none on a series of four seasons or fewer.
    pub bars: Vec<rail::Bar>,
    /// Where a press of Pick up here changes an episode, read with the
    /// progress so an episode's row reads it and not the whole wall.
    reach: pickup::Reach,
    /// The still the wall last held, which a left press on the rail
    /// returns to.
    entered: usize,
    /// Whether the way into the page named the episode focus is on, so the
    /// progress read leaves focus where that way put it.
    placed: bool,
    // Whether the first progress read chose where focus lands. Later reads
    // keep the person's focus, so a play ticking on another screen does not
    // close the row they have open.
    landed: bool,
    // Whether the episode's row open now is the one the page opened on,
    // from a home card that named the episode. The person never saw the
    // wall, so back from that row leaves the page and does not close the
    // row onto a wall they did not ask for.
    arrived: bool,
    // The franchise page this page was opened from, which is the container
    // a play from here follows. It is nothing where the page was reached
    // any other way.
    pub via: Option<InFranchise>,
    // The episode a search found by a line, by its id, and the second of the
    // line, which that episode's row has a button for.
    line: Option<(String, i64)>,
    /// Who recommended the series to the people at the screen, and whom they
    /// recommended it to.
    pub told: Told,
    /// Where focus is.
    pub focus: Focus,
    // How far the wall has scrolled down, as it eases to the place that
    // keeps the focused still or row in view.
    scroll: Glide,
    // How far the header has scrolled up out of the frame, as it eases
    // away when focus moves under the seasons and back when focus returns
    // to the wall.
    lift: Glide,
    // How far each row under the seasons has scrolled across, as it eases
    // to the place that keeps its anchor in view.
    rows: Rows,
}

impl Series {
    /// Read one series' page, or nothing where the library holds no
    /// series under that id. Focus lands on the first episode, so the
    /// header shows that episode's plot from the start, and a film is
    /// two presses from the wall.
    pub fn open(library: &str, id: &str, source: &mut dyn Source) -> Option<Self> {
        let mut page = Self::read(library, id, source)?;
        page.refoot(source);
        Some(page)
    }

    /// The page with focus on the episode these aired numbers name, which
    /// is where a select on an episode still lands. Focus stays on the first
    /// episode where the series holds no such episode.
    pub fn open_at(
        library: &str,
        id: &str,
        numbers: (i64, i64),
        source: &mut dyn Source,
    ) -> Option<Self> {
        let mut page = Self::read(library, id, source)?;
        let (season, episode) = numbers;
        if let Some(index) = page
            .stills
            .iter()
            .position(|still| still.season == season && still.episode == episode)
        {
            page.focus = Focus::Still(index);
            page.entered = index;
            page.placed = true;
        }
        page.refoot(source);
        Some(page)
    }

    // The page before its foot is read, with focus on the first episode.
    fn read(library: &str, id: &str, source: &mut dyn Source) -> Option<Self> {
        let details = source.series(library, id)?;
        let trailer = !details.trailer.is_empty();
        let (stills, seasons, bars) =
            seasons::wall_of(source.episodes(library, id), &Date::today().iso());
        let reach = pickup::Reach::of(&stills);
        let franchises = Strips::of(library, id, source);
        let more = foot::more::More::of(
            source.studios(&details.studios),
            &shown(library, id, &franchises),
        );
        let studios = foot::more::named(&details.studios, more.as_ref());
        Some(Self {
            library: library.to_string(),
            id: id.to_string(),
            title: details.title.clone(),
            logo: details.logo.clone(),
            backdrop: details.backdrop.clone(),
            trailer,
            facts: facts_of(&details),
            ratings: ratings::scores(&details.ratings),
            tagline: details.tagline.clone(),
            plot: details.plot.clone(),
            franchises,
            stripes: stripes::Stripes::of(source.credits(library, id)),
            studios,
            more,
            foot: foot::Foot::default(),
            seasons,
            stills,
            bars,
            reach,
            entered: 0,
            placed: false,
            landed: false,
            arrived: false,
            via: None,
            line: None,
            told: Told::default(),
            focus: Focus::Still(0),
            scroll: Glide::still(0.0),
            lift: Glide::still(0.0),
            rows: Rows::default(),
        })
    }

    // The foot follows the focused episode, so its lines change with focus
    // as the header's do. Focus on a stripe keeps the lines of the episode
    // the wall last held.
    fn refoot(&mut self, source: &mut dyn Source) {
        let Some(id) = self.focused().map(|still| still.id.clone()) else {
            return;
        };
        self.foot = foot::Foot::of(&self.studios, &source.files(&self.library, &id));
    }

    /// Read the page again, because the scanner can write the series or
    /// its episodes while the page is open. Focus stays where it was,
    /// inside what the read answered, and not on the episode a first
    /// read of the progress would land it on.
    pub fn reread(&mut self, source: &mut dyn Source) {
        let Some(mut fresh) = Self::open(&self.library, &self.id, source) else {
            return;
        };
        fresh.placed = true;
        fresh.landed = true;
        fresh.arrived = self.arrived;
        fresh.entered = self.entered.min(fresh.stills.len().saturating_sub(1));
        fresh.via = self.via.clone();
        fresh.line = self.line.clone();
        fresh.told = std::mem::take(&mut self.told);
        fresh.scroll = self.scroll;
        fresh.lift = self.lift;
        fresh.rows = std::mem::take(&mut self.rows);
        let focus = self.focus;
        *self = fresh;
        self.focus = self.hold(focus);
    }

    // Where focus lands after a re-read: where it was, unless the
    // wall or the stripe it was on grew shorter.
    fn hold(&self, focus: Focus) -> Focus {
        match focus {
            Focus::Buttons(index) => match self.stops() {
                0 => Focus::Still(0),
                stops => Focus::Buttons(index.min(stops - 1)),
            },
            Focus::Still(index) => Focus::Still(index.min(self.stills.len().saturating_sub(1))),
            // The row changes with the episode's progress, so a re-read
            // keeps the episode and clamps the button.
            Focus::Episode(index, button) => match self.stills.get(index) {
                Some(_) => Focus::Episode(index, button.min(self.episode_row(index).len() - 1)),
                None => Focus::Still(0),
            },
            Focus::EpisodeMark(index, mark) => match self.stills.get(index) {
                Some(still) => Focus::EpisodeMark(
                    index,
                    mark.min(watch::marks(still.progress.as_ref()).len() - 1),
                ),
                None => Focus::Still(0),
            },
            Focus::Rail(..) if self.bars.is_empty() => Focus::Still(0),
            Focus::Rail(bar) => Focus::Rail(bar.min(self.bars.len() - 1)),
            Focus::Franchise(strip, place) => match self.franchises.held((strip, place)) {
                Some((strip, place)) => Focus::Franchise(strip, place),
                None => Focus::Still(0),
            },
            Focus::Stripe(stripe, slot) => match self.stripes.held((stripe, slot)) {
                Some((stripe, slot)) => Focus::Stripe(stripe, slot),
                None => Focus::Still(0),
            },
            Focus::More(index) => match &self.more {
                Some(more) => Focus::More(index.min(more.count() - 1)),
                None => Focus::Still(0),
            },
            Focus::Studio(index) => match self.foot.studios().count() {
                0 => Focus::Still(0),
                count => Focus::Studio(index.min(count - 1)),
            },
        }
    }

    /// The still the header draws the facts and the plot of, or
    /// nothing while a stripe holds focus and on a series whose episodes
    /// have not landed.
    pub fn focused(&self) -> Option<&Still> {
        match self.focus {
            Focus::Still(index) | Focus::Episode(index, _) | Focus::EpisodeMark(index, _) => {
                self.stills.get(index)
            }
            Focus::Buttons(..)
            | Focus::Rail(..)
            | Focus::Franchise(..)
            | Focus::Stripe(..)
            | Focus::More(..)
            | Focus::Studio(..) => None,
        }
    }

    /// The buttons this page draws: Trailer where the `files` table holds
    /// a trailer for the series, and no button at all where it holds none.
    /// While an episode's row holds focus, the page draws that row in
    /// their place.
    pub fn buttons(&self) -> Vec<row::Button> {
        if let Focus::Episode(index, _) | Focus::EpisodeMark(index, _) = self.focus
            && index < self.stills.len()
        {
            return self.episode_row(index);
        }
        match self.trailer {
            true => vec![row::Button::Trailer],
            false => Vec::new(),
        }
    }

    // How many places focus can stand at on the series' own row: its buttons,
    // and the mark that recommends it, which stands after them.
    fn stops(&self) -> usize {
        usize::from(self.trailer) + usize::from(self.told.offered)
    }

    /// Where the mark that recommends the series stands on its own row, or
    /// nothing where nobody is there to recommend it to. An episode's row
    /// takes the place of the series' row while it is open, and has no such
    /// mark, because a person recommends the series.
    pub(crate) fn telling(&self) -> Option<usize> {
        (self.told.offered && self.opened().is_none()).then_some(usize::from(self.trailer))
    }

    /// Read who recommended the series to the people at the screen, and whom
    /// they recommended it to.
    pub fn read_recommendations(&mut self, source: &mut dyn Source, room: &Room) {
        self.told = Told::read(source, &self.library, &self.id, room);
        self.focus = self.hold(self.focus);
    }

    /// The height of the page's header, which has a line more on a series
    /// that somebody recommended.
    pub(crate) fn head(&self) -> f32 {
        layout::head(!self.told.by.is_empty())
    }

    /// The episode whose own row is open, with its status line under it,
    /// or nothing while the series' row or the wall holds focus.
    pub fn opened(&self) -> Option<&Still> {
        match self.focus {
            Focus::Episode(index, _) | Focus::EpisodeMark(index, _) => self.stills.get(index),
            _ => None,
        }
    }

    /// The marks the open episode's status line offers, and none while no
    /// episode's row is open.
    pub fn marks(&self) -> Vec<watch::Mark> {
        match self.opened() {
            Some(still) => watch::marks(still.progress.as_ref()),
            None => Vec::new(),
        }
    }

    // The same marks as the status line draws them.
    pub(crate) fn drawn_marks(&self) -> Vec<crate::views::watch::Mark<'_>> {
        self.marks()
            .into_iter()
            .map(|mark| mark.drawn(&self.told))
            .collect()
    }

    /// Open the row of the episode the way into the page named, with focus
    /// on its first button, which is Resume or Play. A home card that names
    /// one episode opens the page this way, so the play is one press from
    /// the card. A page opened on no episode stays on its wall.
    pub fn arrive(&mut self) {
        if let (true, Focus::Still(index)) = (self.placed, self.focus) {
            self.focus = Focus::Episode(index, 0);
            self.arrived = true;
        }
    }

    /// Fold in the press that leaves a screen. Back over an episode's row
    /// closes the row and returns focus to its still, unless the page
    /// opened on that row: then it answers nothing, as every other focus
    /// does, and the browser goes back to the screen the card was on.
    pub fn escape(&mut self) -> Option<Step> {
        if self.arrived {
            return None;
        }
        let (Focus::Episode(index, _) | Focus::EpisodeMark(index, _)) = self.focus else {
            return None;
        };
        self.focus = Focus::Still(index);
        Some(Step::Stay)
    }

    /// Fold one press in. Left and right move inside one season, up and
    /// down move by a row and cross the dividers, down from the last row
    /// reaches the franchise strips and then the stripes, and select opens
    /// the episode's row, whose buttons play or mark it.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        let held = self.focus;
        let step = match self.focus {
            Focus::Buttons(index) => self.on_button(index, key, source),
            Focus::Still(index) => self.on_still(index, key, source),
            Focus::Episode(index, button) => self.on_episode((index, button), key, source),
            Focus::EpisodeMark(index, mark) => self.on_episode_mark((index, mark), key),
            Focus::Rail(bar) => self.on_rail(bar, key, source),
            Focus::Franchise(strip, place) => self.on_franchise((strip, place), key, source),
            Focus::Stripe(stripe, slot) => self.on_stripe((stripe, slot), key, source),
            Focus::More(index) => self.on_more(index, key, source),
            Focus::Studio(index) => self.on_studio(index, key, source),
        };
        // A press that leaves the row of the arrival shows the wall, and a
        // row opened from the wall after that closes on back as any other.
        if !matches!(self.focus, Focus::Episode(..) | Focus::EpisodeMark(..)) {
            self.arrived = false;
        }
        // An up that moved nothing is the browser's: the strip over every
        // screen takes focus on it.
        match key == "up" && self.focus == held && matches!(step, Step::Stay) {
            true => Step::Still,
            false => step,
        }
    }
}

// The titles the page already draws: its own, and the members of its
// franchise strips, which the More from strip leaves out.
fn shown(library: &str, id: &str, franchises: &Strips) -> HashSet<Work> {
    let members = franchises
        .bands()
        .iter()
        .flat_map(|band| band.members.iter())
        .map(|item| (item.library.clone(), item.id.clone()));
    std::iter::once((library.to_string(), id.to_string()))
        .chain(members)
        .collect()
}

/// The facts line of one series: the year, the season count, the
/// content rating, the creators, and the genres, the way a film's line
/// reads. The header cuts the line at the column's edge, so the genres
/// come last: a cut drops a genre before it drops a creator's name.
pub(crate) fn facts_of(details: &SeriesDetails) -> String {
    facts::joined(&[
        &facts_without_genres(details),
        &created_by(&details.creators),
        &details.genres.join(", "),
    ])
}

// The creators as one fact, or nothing for a series whose body names
// none.
fn created_by(creators: &[String]) -> String {
    match creators.is_empty() {
        true => String::new(),
        false => format!("Created by {}", creators.join(", ")),
    }
}

/// The same line without the genres, for the home page's banner, which
/// draws the genres on a line of its own. A series has no one runtime,
/// so its line reads the year, the season count, and the rating, and a
/// series whose episodes have not landed names no seasons.
pub(crate) fn facts_without_genres(details: &SeriesDetails) -> String {
    let work = facts::Work {
        released: &details.released,
        seasons: details.seasons,
        duration: 0,
        rating: &details.rating,
    };
    facts::work_line(&work, facts::Released::Year)
}

#[cfg(test)]
mod tests;
