use clock::Song;
use grid::form::{Chance, Change, Named, Part, Picks, Place, Then, Turn};

use crate::Pattern;
use crate::notation::{Point, VELOCITY_STEP, read_part};

/// The forms of the image, ready for each of its patterns.
pub(crate) struct Forms {
    all: Vec<Ready>,
    /// The default form of each pattern, by its place in the list.
    defaults: Vec<Option<usize>>,
    chance: Box<dyn Chance>,
    /// What the next bar has after a turn of this one.
    then: Then,
}

struct Ready {
    named: Named,
    picks: Picks,
    /// For each pattern, or nothing for one in another meter.
    parts: Vec<Option<Vec<Laid>>>,
}

/// A part with the swing of one pattern.
struct Laid {
    from: i64,
    /// The last tick of a note that began before the part.
    last: i64,
    notes: Vec<Point>,
}

impl Forms {
    pub fn new(
        forms: Vec<Named>,
        patterns: &[Pattern],
        chance: Box<dyn Chance>,
    ) -> Result<Self, String> {
        let default = |pattern: &Pattern| {
            forms.iter().position(|each| match &pattern.form {
                Some(name) => each.name == *name,
                None => each.form.default_for.contains(&pattern.label.style),
            })
        };
        let defaults = patterns.iter().map(default).collect();
        let all = forms
            .into_iter()
            .map(|named| Ready::new(named, patterns))
            .collect::<Result<_, _>>()?;
        Ok(Self {
            all,
            defaults,
            chance,
            then: Then::default(),
        })
    }

    pub fn is_empty(&self) -> bool {
        self.all.is_empty()
    }

    pub fn has(&self, number: usize) -> bool {
        self.all.iter().any(|each| each.named.number == number)
    }

    /// Finds the form that plays in this bar: the one with the number, or for 0 the default of
    /// the pattern. There's none while somebody teaches a loop, and none for a pattern in another
    /// meter, as for the drums.
    pub fn playing(&self, number: usize, pattern: usize, song: &Song) -> Option<usize> {
        let chosen = match number {
            0 => self.defaults[pattern],
            _ => self.all.iter().position(|each| each.named.number == number),
        };
        chosen.filter(|&index| {
            let Ready { named, parts, .. } = &self.all[index];
            !named.form.is_plain()
                && parts[pattern].is_some()
                && song.loop_bar().is_none_or(|bar| !bar.taught)
        })
    }

    /// The name of a form that plays, or of the one that changes nothing.
    pub fn name(&self, playing: Option<usize>) -> &str {
        let plain = || self.all.iter().find(|each| each.named.form.is_plain());
        let each = playing.map(|index| &self.all[index]).or_else(plain);
        each.map_or("plain", |each| &each.named.name)
    }

    /// The most points that a bar can have, when the longest one of a pattern has so many.
    pub fn most(&self, longest: usize) -> usize {
        let each = self.all.iter().map(|each| {
            let parts = each.parts.iter().flatten();
            let notes = parts.map(|parts| parts.iter().map(|part| part.notes.len()).sum());
            notes.max().unwrap_or(0)
        });
        longest + each.max().unwrap_or(0)
    }

    /// Forgets what chance chose and what comes after a turn, because the song stops.
    pub fn forget(&mut self) {
        self.rest();
        self.all.iter_mut().for_each(|each| each.picks.forget());
    }

    /// Passes a bar without a form. Nothing comes after a turn before it.
    pub fn rest(&mut self) {
        self.then = Then::default();
    }

    /// Writes the points of a bar with a form. `hard` is true after a fill of the drums.
    pub fn play(
        &mut self,
        form: usize,
        patterns: &[Pattern],
        chosen: usize,
        song: &Song,
        hard: bool,
        bar: &mut Vec<Point>,
    ) {
        let (at, chance) = (Place::of(song), &mut *self.chance);
        let Ready {
            named: Named { form, .. },
            picks,
            parts,
        } = &mut self.all[form];
        picks.draw(form, at, chance);

        let another = form.changes(at).filter_map(|change| match change {
            Change::Pattern(name) => patterns.iter().find(|each| each.label.name == *name),
            _ => None,
        });
        let pattern = another.last().unwrap_or(&patterns[chosen]);
        bar.extend_from_slice(pattern.groove(song));
        // The drums keep the swing of their pattern, so the parts do that too.
        let parts = parts[chosen].as_deref().unwrap_or_default();
        for change in form.changes(at) {
            match change {
                Change::Bar { bar: one, of, part } if at.bar_of(*of) == *one => {
                    parts[*part].lay(bar);
                }
                Change::Add(part) => parts[*part].add(bar),
                _ => {}
            }
        }
        if let Turn::Plays(all) = form.turn(at, picks) {
            all.iter().for_each(|&part| parts[part].lay(bar));
        }
        let then = std::mem::replace(&mut self.then, form.then(at));
        for point in bar.iter_mut().filter(|point| point.step.is_some()) {
            if (then.hard || hard) && point.place == 0 {
                let harder = (point.velocity + VELOCITY_STEP).min(9 * VELOCITY_STEP);
                point.velocity = point.velocity.max(harder);
            }
            let most = usize::from(form.strength);
            let louder = chance.below(2 * most + 1) as i64 - most as i64;
            point.velocity = (i64::from(point.velocity) + louder).clamp(1, 127) as u8;
        }
    }
}

impl Ready {
    fn new(named: Named, patterns: &[Pattern]) -> Result<Self, String> {
        let form = &named.form;
        let fitting = |pattern: &Pattern| {
            if form.meter != Some((pattern.beats, pattern.unit)) {
                return Ok(None);
            }
            let of_the_pattern = |part: &Part| Laid::new(part.on(&pattern.label.name), pattern);
            let parts = form.parts.iter().map(of_the_pattern);
            parts.collect::<Result<Vec<Laid>, String>>().map(Some)
        };
        Ok(Self {
            parts: patterns.iter().map(fitting).collect::<Result<_, _>>()?,
            picks: Picks::new(form),
            named,
        })
    }
}

impl Laid {
    fn new(part: &Part, pattern: &Pattern) -> Result<Self, String> {
        const CLOCK_TICK: i64 = grid::TICKS_PER_QUARTER_NOTE / clock::TICKS_PER_QUARTER_NOTE;
        let grid = &pattern.grid;
        Ok(Self {
            from: part.from,
            last: grid.swung(part.from, grid.swing_note) / CLOCK_TICK - 1,
            notes: read_part(grid, part)?,
        })
    }

    /// Takes the place of what the bar has from there on. A note that is still held ends.
    fn lay(&self, bar: &mut Vec<Point>) {
        for point in bar.iter_mut() {
            if point.place >= self.from {
                point.step = None;
            } else {
                point.end = point.end.min(self.last.max(point.tick + 1));
            }
        }
        bar.extend_from_slice(&self.notes);
        settle(bar);
    }

    /// Adds the notes where the bar has a rest. Each one ends before the next note of the bar.
    fn add(&self, bar: &mut Vec<Point>) {
        for note in &self.notes {
            let mut notes = bar.iter().filter(|point| point.step.is_some());
            if notes
                .clone()
                .any(|other| other.tick <= note.tick && note.tick <= other.end)
            {
                continue;
            }
            let next = notes.find(|other| other.tick > note.tick);
            let end = next.map_or(note.end, |next| note.end.min(next.tick - 1));
            bar.push(Point {
                end: end.max(note.tick + 1),
                ..*note
            });
            settle(bar);
        }
    }
}

/// Puts the points in order, and makes one of a note and an eighth at the same time.
fn settle(bar: &mut Vec<Point>) {
    bar.retain(|point| point.eighth || point.step.is_some());
    bar.sort_unstable_by_key(|point| (point.tick, point.after, point.step.is_none()));
    bar.dedup_by(|second, first| {
        let same = (second.tick, second.after) == (first.tick, first.after);
        first.eighth |= same && second.eighth;
        same
    });
}
