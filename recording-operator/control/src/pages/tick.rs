use super::{Open, Pages};
use crate::effects::Effect;
use crate::facts::{Facts, Level};
use crate::take::SURELY_PLAYED;
use crate::time::Span;

/// The longest time that a line of levels stands for.
const LONGEST_LEVELS: Span = Span::millis(100);

impl Pages {
    /// Follows the player, the recorder, and the levels. `control` calls it for everything new,
    /// and when [`Self::due`] says so.
    pub fn tick(&mut self, f: &Facts) -> Vec<Effect> {
        if f.now >= self.complaint_until {
            self.complaint.clear();
        }
        self.keep_numbers(f);
        self.follow_clock(f);
        self.follow_saving(f);
        self.follow_teaching(f);
        self.follow_chords(f);
        if !f.asks_for_layers() {
            if self.song.is_some() {
                self.close_song(f);
            }
            self.open = Open::LiveView;
            self.check_field(f);
            return self.settle(f);
        }
        self.restore(f);
        self.quiet(f);
        let (levels, lasted) = self.new_levels(f);
        for song in &mut self.leaving {
            song.refresh_closed(f);
        }
        if let Some(song) = &mut self.song {
            song.refresh(f);
            self.begin_late(f);
            self.follow(f, levels, lasted);
        }
        self.end_idle(f, levels);
        self.check_field(f);
        self.settle(f)
    }

    /// Adds what follows from the new state, and returns the effects.
    pub(crate) fn settle(&mut self, f: &Facts) -> Vec<Effect> {
        if self.song.is_some() {
            let commands = std::mem::take(&mut self.effects);
            self.tell_player(f);
            // A run plays what is loaded, so the load comes first.
            self.effects.extend(commands);
        }
        let mut why = None;
        for song in self.song.iter_mut().chain(&mut self.leaving) {
            why = song.give_up_late(f).or(why);
            self.effects.extend(
                song.next_write(f, &mut self.last_number)
                    .map(Effect::WriteSong),
            );
        }
        self.leaving.retain(|song| song.has_unwritten());
        if let Some(why) = why {
            self.complain(f, why);
        }
        std::mem::take(&mut self.effects)
    }

    /// The levels that no tick had, and the time that they stand for. It also learns how loud a
    /// quiet input is.
    fn new_levels<'a>(&mut self, f: &'a Facts) -> (&'a [Level], Span) {
        if !f.levels_known() || f.levels_at <= self.heard_at {
            return (&[], Span::ZERO);
        }
        let lasted = (f.levels_at - self.heard_at).min(LONGEST_LEVELS);
        self.heard_at = f.levels_at;
        let run = self.song.as_ref().and_then(|song| song.run.as_ref());
        if !run.is_some_and(|run| run.take) {
            self.ears.hear(f.now, &f.levels, run.is_some());
            self.hear_somebody(f);
        }
        (&f.levels, lasted)
    }

    /// Remembers the input that somebody plays between the takes. The row of the new layer has
    /// its name.
    fn hear_somebody(&mut self, f: &Facts) {
        let mut loudest = SURELY_PLAYED;
        for level in f
            .levels
            .iter()
            .filter(|level| !f.clock.is_by_sequencer(&level.name))
        {
            let row = f
                .inputs
                .iter()
                .find(|row| !row.backing && row.has(&level.name));
            if let Some(row) = row.filter(|_| level.peak > loudest) {
                loudest = level.peak;
                self.heard.clone_from(&row.name);
            }
        }
    }
}
