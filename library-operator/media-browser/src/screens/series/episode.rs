// An episode's own row on the series page: the buttons that play the
// episode or pick up the series from it, the marks on the status line
// under the row, and what a press on either asks the browser for.
// `pickup.rs` holds which episodes Pick up here marks.

use super::{Focus, Series, Still, progress};
use crate::catalog::{Selection, Source};
use crate::clock::{self, Time};
use crate::screens::movie::{line, marked_duration, row, watch};
use crate::screens::{Step, upnext};
use crate::views::watch as view;

// The words of a button that draws as a mark, as the row says them.
const PICK_UP: &str = "Pick up here";
const TRAILER: &str = "Trailer";

// A button of a playback row, drawn as a mark.
fn worded(button: row::Button, words: &'static str) -> view::Mark<'static> {
    view::Mark {
        icon: button.icon(),
        words,
        to: &[],
    }
}

impl Series {
    // A select on a button of the episode's row. It presses the button and
    // returns focus to the still, so the page a film returns to is the wall.
    pub(super) fn on_episode(
        &mut self,
        (index, button): (usize, usize),
        source: &mut dyn Source,
    ) -> Step {
        if index >= self.stills.len() {
            self.focus = Focus::Still(0);
            return Step::Stay;
        }
        let Some(pressed) = self.episode_row(index).get(button).copied() else {
            return Step::Stay;
        };
        self.focus = Focus::Still(index);
        self.press(index, pressed, source)
    }

    // A select on a mark of the episode's row. It marks the episode and
    // returns focus to the still, as a button of the row does.
    pub(super) fn on_episode_mark(&mut self, (index, mark): (usize, usize)) -> Step {
        let Some(still) = self.stills.get(index) else {
            self.focus = Focus::Still(0);
            return Step::Stay;
        };
        let marks = watch::marks(still.progress.as_ref());
        let Some(pressed) = marks.get(mark).copied() else {
            return Step::Stay;
        };
        self.focus = Focus::Still(index);
        self.mark(index, pressed)
    }

    /// The buttons that play the episode the header shows, in the order the
    /// row draws them. Pick up here is not one of them. It changes other
    /// episodes, so it stands among the marks.
    pub fn buttons(&self) -> Vec<row::Button> {
        let mut buttons = match self.focused() {
            Some(_) => self.episode_row(self.shown()),
            None => Vec::new(),
        };
        buttons.retain(|button| *button != row::Button::PickUp);
        buttons
    }

    /// Everything after the buttons on the row, in the order the row draws
    /// it, each with the focus that stands on it: the marks of the episode,
    /// Pick up here, and the marks about the whole series. The mark that
    /// marks the episode watched is the first, where the row offers it.
    pub(super) fn after_the_buttons(&self) -> Vec<(Focus, view::Mark<'_>)> {
        let mut marks = Vec::new();
        if let Some(still) = self.focused() {
            let index = self.shown();
            let offered = watch::marks(still.progress.as_ref());
            marks.extend(
                offered.into_iter().enumerate().map(|(place, mark)| {
                    (Focus::EpisodeMark(index, place), mark.drawn(&self.told))
                }),
            );
            let picked = self
                .episode_row(index)
                .iter()
                .position(|button| *button == row::Button::PickUp);
            if let Some(place) = picked {
                marks.insert(
                    self.raised(),
                    (
                        Focus::Episode(index, place),
                        worded(row::Button::PickUp, PICK_UP),
                    ),
                );
            }
        }
        if self.trailer {
            marks.push((Focus::Buttons(0), worded(row::Button::Trailer, TRAILER)));
        }
        if let Some(place) = self.telling() {
            marks.push((Focus::Buttons(place), self.told.mark()));
        }
        marks
    }

    /// How many of those marks the row draws while focus is somewhere else:
    /// the one that marks the episode watched, where the row offers it. The
    /// others draw while focus is on the row, after everything that draws at
    /// rest, so nothing moves when focus reaches it. A series with no episodes
    /// has nothing else on its row, so it draws them all.
    pub(super) fn raised(&self) -> usize {
        self.focused().map_or(0, |still| {
            let first = watch::marks(still.progress.as_ref()).first().copied();
            usize::from(first == Some(watch::Mark::Watched))
        })
    }

    /// Every place focus can stand at on the row, from the left.
    pub(super) fn row(&self) -> Vec<Focus> {
        let index = self.shown();
        (0..self.buttons().len())
            .map(|button| Focus::Episode(index, button))
            .chain(self.after_the_buttons().into_iter().map(|(focus, _)| focus))
            .collect()
    }

    // One mark on one episode, for everyone at the screen.
    fn mark(&self, index: usize, mark: watch::Mark) -> Step {
        let still = &self.stills[index];
        let Some(mark) = mark.title() else {
            return Step::Stay;
        };
        Step::Mark {
            library: self.library.clone(),
            selection: self.episode(still),
            mark,
            duration: marked_duration(still.progress.as_ref(), still.duration),
        }
    }

    // The selection that names one episode of this series.
    fn episode(&self, still: &Still) -> Selection {
        Selection::Episode {
            series: self.id.clone(),
            season: still.season,
            episode: still.episode,
        }
    }

    // What one button of an episode's row asks for: the episode from the
    // second the audience reached, or the episode from the beginning.
    fn press(&self, index: usize, button: row::Button, source: &mut dyn Source) -> Step {
        let still = &self.stills[index];
        let numbers = (still.season, still.episode);
        let selection = self.episode(still);
        let start = match button {
            row::Button::Resume => progress::start(still),
            row::Button::From(at) => Some(line::start(at)),
            row::Button::Play
            | row::Button::StartOver
            | row::Button::Trailer
            | row::Button::PickUp => None,
        };
        let play = Step::Play {
            library: self.library.clone(),
            selection,
            start,
            next: upnext::after_episode(
                source,
                &self.library,
                &self.id,
                &self.title,
                numbers,
                self.via.as_ref(),
            )
            .map(Box::new),
            recorded: !matches!(button, row::Button::From(_)),
        };
        match button {
            row::Button::PickUp => Step::PickUp {
                library: self.library.clone(),
                series: self.id.clone(),
                episodes: self.picked_up(index),
                play: Box::new(play),
            },
            _ => play,
        }
    }

    /// The row of one episode: Play, or Resume and Start over while the
    /// audience is in the middle of it, as a movie's page draws them with
    /// no trailer, because an episode holds none. Pick up here follows
    /// where a press of it would mark an earlier episode or clear a later
    /// one, and not where it would do no more than Play.
    pub fn episode_row(&self, index: usize) -> Vec<row::Button> {
        let still = &self.stills[index];
        let mut buttons = row::of(still.progress.as_ref(), false);
        if self.reach.changes(still) {
            buttons.push(row::Button::PickUp);
        }
        line::joined(buttons, self.line_of(still))
    }

    /// The same page, opened by a line of one episode said at this second,
    /// with that episode's row open and focus on the button that plays from
    /// the line. The numbers the page was opened at name the episode.
    pub fn at_line(mut self, at: i64) -> Self {
        self.arrive();
        if let Focus::Episode(index, _) = self.focus {
            self.line = Some((self.stills[index].id.clone(), at));
            let place = line::place(&self.episode_row(index)).unwrap_or(0);
            self.focus = Focus::Episode(index, place);
        }
        self
    }

    fn line_of(&self, still: &Still) -> Option<i64> {
        let (id, at) = self.line.as_ref()?;
        (*id == still.id).then_some(*at)
    }

    /// When a press on the open episode's row would end, read at `now`, for
    /// the words beside the row: a play from the line while its button has
    /// focus, and the row's first button otherwise.
    pub fn ends(&self, now: Time) -> String {
        let Some(still) = self.focused() else {
            return String::new();
        };
        let line = self.line_of(still).filter(|_| {
            matches!(self.focus, Focus::Episode(index, button)
                if line::place(&self.episode_row(index)) == Some(button))
        });
        match line {
            Some(at) => {
                let duration = marked_duration(still.progress.as_ref(), still.duration);
                clock::ends(now, duration - line::start(at))
            }
            None => still.ends(now),
        }
    }
}
