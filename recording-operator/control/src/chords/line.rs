//! The chords that somebody hears, on the line that a chord loop has. They are of the first
//! input of `spec.chords.inputs` that has any. Whoever can read a loop can read this: the lit
//! block is the chord of now, the bright one after it comes next, and everything else is dim.

use screen_contract::{ChordPlace, Loop as DrawnLoop};

use super::heard::CHORD_STAYS;
use super::looped::{LINE_STEP, bars_of_loop, lasts, next_chord};
use super::{SongChords, SongForm};
use crate::facts::Facts;
use crate::numbers::real;
use crate::pages::Pages;
use crate::time::{Span, Time};

/// How many chords the line has before the one of now, which so never changes its place.
const PAST_ON_LINE: usize = 2;

/// How long the line stays when nothing sounds. Chords with a longer rest between them belong
/// to two songs.
const SONG_RESTS: Span = Span::seconds(4);

impl Pages {
    /// There is none when there is nothing to show.
    pub(super) fn draw_played_song(&self, f: &Facts) -> Option<DrawnLoop> {
        // Something without a name, such as a voice, leaves the line to the next input.
        let (heard, mut drawn) = f
            .heard_chords()
            .0
            .iter()
            .find_map(|heard| Some((heard, heard.line(f)?)))?;
        if !self.clock_goes(f) {
            drawn.name = Some(heard.input.clone());
        }
        Some(drawn)
    }
}

impl SongChords {
    /// Whether the input sounds, or did a moment ago.
    fn is_heard(&self, now: Time) -> bool {
        !self.sounded_at.is_never() && now - self.sounded_at < SONG_RESTS
    }

    /// Whether a song is about to sound. With the splitter, its first chord is known some
    /// seconds before anybody hears it, so that somebody can come in with it.
    fn comes(&self, now: Time) -> bool {
        !self.next.is_empty() && self.at > now
    }

    fn line(&self, f: &Facts) -> Option<DrawnLoop> {
        if !self.is_heard(f.now) && !self.comes(f.now) {
            return None;
        }
        let form = self.form.as_ref().and_then(|form| form.draw(f, &self.next));
        form.or_else(|| self.draw(f))
    }

    /// Puts the last chords and the next one on places that stay the same. The last one is in
    /// the lit block while somebody hears it, and stays in its place without the light until
    /// there is another name. So the line never moves without a new chord.
    fn draw(&self, f: &Facts) -> Option<DrawnLoop> {
        let mut drawn = DrawnLoop {
            bars: vec![Vec::new(); PAST_ON_LINE + 2],
            heard: true,
            ..DrawnLoop::default()
        };
        let played = self.played(f.now);
        let mut since = f.now;
        for (place, each) in (0..=PAST_ON_LINE).rev().zip(played.iter().rev()) {
            if since - each.to >= SONG_RESTS {
                break;
            }
            drawn.bars[place] = vec![each.name.clone()];
            since = each.from;
        }
        let shown = drawn.bars[PAST_ON_LINE]
            .first()
            .cloned()
            .unwrap_or_default();
        let last = played.last().filter(|_| !shown.is_empty());
        let lit = last.filter(|last| f.now - last.to < CHORD_STAYS);
        if lit.is_some() {
            drawn.now = Some(ChordPlace {
                bar: PAST_ON_LINE + 1,
                chord: 1,
            });
        }
        // The next chord can be the one whose name went away. It goes on then.
        if !self.next.is_empty() && (self.next != shown || lit.is_none()) {
            drawn.bars[PAST_ON_LINE + 1] = vec![self.next.clone()];
            drawn.next = Some(ChordPlace {
                bar: PAST_ON_LINE + 2,
                chord: 1,
            });
            if let Some(lit) = lit {
                // A chord that is late can have a time before the one of now, and is due.
                lasts(&mut drawn, f, lit.from, self.at.max(lit.from + LINE_STEP));
            }
        }
        (last.is_some() || drawn.next.is_some()).then_some(drawn)
    }
}

impl SongForm {
    /// Shows all of the form with the place in it, as a loop. There is none when the time isn't
    /// in this pass of the form or the next one.
    fn draw(&self, f: &Facts, next: &str) -> Option<DrawnLoop> {
        let bars = self.halves.len() / 2;
        let over = f.now - self.began;
        if over < Span::ZERO || over >= self.bar * i64::try_from(2 * bars).ok()? {
            return None;
        }
        let count = over.as_nanoseconds() / self.bar.as_nanoseconds();
        let at = usize::try_from(count).ok()? % bars;
        let texts: Vec<String> = (0..bars).map(|bar| self.text_of(bar)).collect();
        let mut now = ChordPlace {
            bar: at + 1,
            chord: 1,
        };
        let mut drawn = DrawnLoop {
            bars: bars_of_loop(&texts),
            ..DrawnLoop::default()
        };
        let begins = self.began + self.bar * count;
        if drawn.bars[at].len() == 2
            && real((f.now - begins).as_nanoseconds())
                >= self.middle * real(self.bar.as_nanoseconds())
        {
            now.chord = 2;
        }
        drawn.now = Some(now);
        drawn.next = next_chord(&drawn.bars, now)
            .filter(|after| drawn.bars[after.bar - 1][after.chord - 1] == next);
        lasts(&mut drawn, f, begins, begins + self.bar);
        Some(drawn)
    }

    /// A bar as a loop has it. A chord that begins in the middle needs the one before it.
    fn text_of(&self, bar: usize) -> String {
        let count = self.halves.len();
        let (mut first, second) = (&self.halves[2 * bar], &self.halves[2 * bar + 1]);
        if !second.is_empty() {
            let before = (0..count).map(|back| &self.halves[(2 * bar + count - back) % count]);
            first = before
                .into_iter()
                .find(|name| !name.is_empty())
                .unwrap_or(first);
        }
        if first == second || second.is_empty() {
            return first.clone();
        }
        format!("{first} {second}").trim().to_owned()
    }
}
