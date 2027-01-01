use clock::Song;
use grid::form::{Chance, Change, Named, Part, Picks, Place, Then, Turn};

use crate::Pattern;
use crate::library::{Hit, ticks};
use crate::notation::{CRASH, HAT, OPEN, PEDAL, RIDE, RINGS, SHORT, SNARE, VELOCITY_STEP, voice};

/// The strength of the foot that closes an open hi-hat, as the patterns have it.
const FOOT: u8 = 4 * VELOCITY_STEP;

/// In the grid's ticks, as the places of the hits are.
const TICKS_IN_WHOLE_NOTE: i64 = 4 * grid::TICKS_PER_QUARTER_NOTE;

/// A snare up to this is a ghost note: the strengths 1 to 3.
const GHOST: u8 = 3 * VELOCITY_STEP;

/// The forms of the image, ready for each of its patterns.
pub(crate) struct Forms {
    all: Vec<Ready>,
    /// The default form of each pattern, by its place in the list.
    defaults: Vec<Option<usize>>,
    chance: Box<dyn Chance>,
    /// What the next bar has after a turn of this one.
    then: Then,
    /// The drums that played beat 1 of the next bar already, a bit for each key.
    early: u128,
}

struct Ready {
    named: Named,
    picks: Picks,
    /// For each pattern, or nothing for one in another meter.
    parts: Vec<Option<Vec<Laid>>>,
}

/// A part with the time of one pattern.
struct Laid {
    from: i64,
    only: Vec<u8>,
    hits: Vec<Hit>,
}

impl Laid {
    /// Takes the place of what the bar has there, up to its end. What a person plays early for
    /// the next beat 1 stays.
    fn lay(&self, end: i64, early: u128, bar: &mut Vec<Hit>) {
        let is_covered = |hit: &Hit| {
            (self.from..end).contains(&hit.place)
                && (self.only.is_empty() || self.only.contains(&hit.note))
        };
        bar.retain(|hit| !is_covered(hit));
        self.add(early, bar);
    }

    /// Plays on top of the bar, without the strokes on beat 1 that were early.
    fn add(&self, early: u128, bar: &mut Vec<Hit>) {
        let is_left = |hit: &&Hit| hit.place > 0 || early & (1 << hit.note) == 0;
        bar.extend(self.hits.iter().filter(is_left));
    }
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
            early: 0,
        })
    }

    pub fn is_empty(&self) -> bool {
        self.all.is_empty()
    }

    pub fn has(&self, number: usize) -> bool {
        self.all.iter().any(|each| each.named.number == number)
    }

    /// Finds the form that plays in this bar: the one with the number, or for 0 the default of
    /// the pattern. There's none while somebody teaches a loop, because the others would take a
    /// fill for its end, and none for a pattern in another meter.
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

    /// The most notes that a bar can have, when the longest one of a pattern has so many.
    pub fn most(&self, longest: usize) -> usize {
        let parts = self
            .all
            .iter()
            .flat_map(|each| each.parts.iter().flatten().flatten());
        let part = parts.map(|part| part.hits.len()).max().unwrap_or(0);
        // A few parts can be in one bar, and then come the crash and the foot.
        longest + 4 * part + 16
    }

    /// Forgets what chance chose and what comes after a turn, because the song stops.
    pub fn forget(&mut self) {
        self.rest();
        self.all.iter_mut().for_each(|each| each.picks.forget());
    }

    /// Keeps what a bar has of the next beat 1, for the parts that come then.
    pub fn hear(&mut self, song: &Song, bar: &[Hit]) {
        self.early = early_strokes(TICKS_IN_WHOLE_NOTE * song.beats / song.unit, bar);
    }

    /// Passes a bar without a form. Nothing comes after a turn before it.
    pub fn rest(&mut self) {
        (self.then, self.early) = (Then::default(), 0);
    }

    /// Writes the notes of a bar with a form. `open` is the place of a hi-hat that still rings,
    /// in the grid's ticks from the beginning of this bar. It's 0 for one that came early.
    pub fn play(
        &mut self,
        form: usize,
        patterns: &[Pattern],
        chosen: usize,
        song: &Song,
        open: Option<i64>,
        bar: &mut Vec<Hit>,
    ) {
        let (at, chance) = (Place::of(song), &mut *self.chance);
        let early = std::mem::take(&mut self.early);
        let end = TICKS_IN_WHOLE_NOTE * song.beats / song.unit;
        let Ready {
            named: Named { form, .. },
            picks,
            parts,
        } = &mut self.all[form];
        picks.draw(form, at, chance);

        let (mut index, mut time, mut ghosts) = (chosen, None, form.ghosts);
        for change in form.changes(at) {
            match change {
                Change::Pattern(name) => {
                    let found = patterns.iter().position(|each| each.label.name == *name);
                    index = found.unwrap_or(chosen);
                }
                Change::Time(drum) => time = voice(drum),
                Change::NoGhosts => ghosts = 0,
                Change::Bar { .. } | Change::Add(_) => {}
            }
        }
        let pattern = &patterns[index];
        let parts = parts[index].as_deref().unwrap_or_default();
        bar.extend_from_slice(pattern.groove(song));
        // With the time on the snare, a change would leave the song without a backbeat.
        if let Some(drum) = time.filter(|_| pattern.time != SNARE) {
            change_time(bar, pattern.time, drum);
        }
        // Every stroke of beat 1 stays, so that the bar arrives. The time does too: a train on
        // the snare has soft strokes that are no decoration.
        let is_ghost = |hit: &Hit| {
            matches!(hit.note, 38 | 40)
                && hit.velocity <= GHOST
                && hit.note != pattern.time
                && hit.place % end != 0
        };
        bar.retain(|hit| !is_ghost(hit) || chance.below(100) < usize::from(ghosts));
        for change in form.changes(at) {
            match change {
                Change::Bar { bar: one, of, part } if at.bar_of(*of) == *one => {
                    parts[*part].lay(end, early, bar);
                }
                Change::Add(part) => parts[*part].add(early, bar),
                _ => {}
            }
        }
        if let Turn::Plays(all) = form.turn(at, picks) {
            all.iter()
                .for_each(|&part| parts[part].lay(end, early, bar));
        }
        arrive(std::mem::replace(&mut self.then, form.then(at)), bar);
        // Beat 1 of the next bar, as far as a person played it early.
        strike_harder(self.then, end, bar);
        self.then.crash = self
            .then
            .crash
            .filter(|&digit| !louder_crash(digit, end, bar));
        self.early = early_strokes(end, bar);
        close(open, song, bar);

        // Two strokes of one drum at once are one, as loud as the louder one.
        bar.sort_unstable_by_key(|hit| (hit.order(), hit.note));
        bar.dedup_by(|second, first| {
            let same = (second.order(), second.note) == (first.order(), first.note);
            if same {
                first.velocity = first.velocity.max(second.velocity);
            }
            same
        });
        for hit in bar {
            // The kick, the snare, and the crash carry the beat, so they vary less.
            let most = match hit.note {
                35 | 36 | 38 | 40 | CRASH | 57 => usize::from(form.strength) * 2 / 3,
                _ => usize::from(form.strength),
            };
            let louder = chance.below(2 * most + 1) as i64 - most as i64;
            hit.velocity = (i64::from(hit.velocity) + louder).clamp(1, 127) as u8;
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
            let lay = |part: &Part| {
                let hits = Hit::all(&pattern.feel.part(part)?);
                let only = part.only.iter().filter_map(|drum| voice(drum));
                Ok(Laid {
                    from: part.from,
                    only: only.map(|(key, _)| key).collect(),
                    hits,
                })
            };
            let parts = form
                .parts
                .iter()
                .map(|part| lay(part.on(&pattern.label.name)));
            parts.collect::<Result<Vec<Laid>, String>>().map(Some)
        };
        Ok(Self {
            parts: patterns.iter().map(fitting).collect::<Result<_, _>>()?,
            picks: Picks::new(form),
            named,
        })
    }
}

/// The drums that play beat 1 of the next bar in this one already, a bit for each key.
fn early_strokes(end: i64, bar: &[Hit]) -> u128 {
    let strokes = bar.iter().filter(|hit| hit.place == end);
    strokes.fold(0, |early, hit| early | 1 << hit.note)
}

/// Plays what keeps the time on another drum. A pattern that has that drum for it already goes
/// to the hi-hat, so that the change is heard.
///
/// The hand that leaves the hi-hat leaves its open strokes too.
/// When the stick comes from the ride to the hi-hat, the foot holds it closed and has no strokes.
fn change_time(bar: &mut Vec<Hit>, from: u8, to: (u8, i64)) {
    let (key, length) = if to.0 == from { (HAT, SHORT) } else { to };
    if (from, key) == (RIDE, HAT) {
        bar.retain(|hit| hit.note != PEDAL);
    }
    let moves = |note: u8| note == from || note == OPEN && from == HAT && key != HAT;
    for hit in bar.iter_mut().filter(|hit| moves(hit.note)) {
        (hit.note, hit.length) = (key, ticks(length, grid::TICKS_PER_QUARTER_NOTE));
    }
    // Two drums on one step are one stroke now, also when one of them was late.
    bar.sort_unstable_by_key(|hit| (hit.note, hit.place, hit.velocity));
    bar.dedup_by(|louder, hit| {
        let same = hit.note == key && (louder.note, louder.place) == (hit.note, hit.place);
        if same {
            *hit = *louder;
        }
        same
    });
}

/// Marks beat 1 after a turn. A hard one is a step louder for the kick and the snare. The
/// pattern can have a crash there already.
fn arrive(then: Then, bar: &mut Vec<Hit>) {
    strike_harder(then, 0, bar);
    let Some(digit) = then.crash else {
        return;
    };
    if !louder_crash(digit, 0, bar) {
        bar.push(Hit {
            tick: 0,
            after: 0,
            length: ticks(RINGS, grid::TICKS_PER_QUARTER_NOTE),
            note: CRASH,
            velocity: digit * VELOCITY_STEP,
            place: 0,
        });
    }
}

fn strike_harder(then: Then, place: i64, bar: &mut [Hit]) {
    let strong = |hit: &&mut Hit| hit.place == place && matches!(hit.note, 35 | 36 | 38 | 40);
    for hit in bar.iter_mut().filter(strong).filter(|_| then.hard) {
        let harder = (hit.velocity + VELOCITY_STEP).min(9 * VELOCITY_STEP);
        hit.velocity = hit.velocity.max(harder);
    }
}

/// Makes the pattern's own crash at a place as loud as this one, and returns whether there is
/// one.
fn louder_crash(digit: u8, place: i64, bar: &mut [Hit]) -> bool {
    let own = |hit: &&mut Hit| hit.place == place && hit.note == CRASH;
    let own = bar.iter_mut().find(own);
    own.map(|hit| hit.velocity = hit.velocity.max(digit * VELOCITY_STEP))
        .is_some()
}

/// Closes an open hi-hat with the foot on the next beat, when no stroke closes it. Its closed
/// strokes can be gone, because the ride keeps the time now or a turn covers them. `ringing` is
/// the place of one from the bar before.
fn close(ringing: Option<i64>, song: &Song, bar: &mut Vec<Hit>) {
    bar.extend(ringing.and_then(|open| foot(open, song, bar)));
    for index in 0..bar.len() {
        if bar[index].note == OPEN {
            bar.extend(foot(bar[index].place, song, bar));
        }
    }
}

/// The stroke of the foot that an open hi-hat needs in this bar, when it opened at a place.
pub(crate) fn foot(open: i64, song: &Song, bar: &[Hit]) -> Option<Hit> {
    let beat = TICKS_IN_WHOLE_NOTE / song.unit;
    let place = ((open.div_euclid(beat) + 1) * beat).max(0);
    // Another open stroke on the beat leaves no time for the foot.
    let is_closed = |hit: &Hit| match hit.note {
        HAT | PEDAL => hit.place > open && hit.place <= place,
        OPEN => hit.place == place,
        _ => false,
    };
    // The next bar closes what comes after the last beat.
    let is_needed = place < beat * song.beats && !bar.iter().any(is_closed);
    is_needed.then(|| Hit {
        tick: place * clock::TICKS_PER_QUARTER_NOTE / grid::TICKS_PER_QUARTER_NOTE,
        after: 0,
        length: ticks(SHORT, grid::TICKS_PER_QUARTER_NOTE),
        note: PEDAL,
        velocity: FOOT,
        place,
    })
}
