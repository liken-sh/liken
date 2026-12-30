//! What stands in each row: an input, the return of an instrument, some inputs together,
//! or what plays an instrument.
mod families;

use super::{
    caps::Badges,
    grid::{self, Grid, Item, Kind},
};
use families::Families;

use crate::{
    contract::{self, Instrument, Line, PlayAlongState},
    elapsed,
    history::Sound,
    meter::PLAYED,
    score::Note,
    studio::Studio,
};

#[derive(Clone, PartialEq, Debug)]
pub struct Input {
    pub name: String,
    pub numbers: String,
    pub tracks: Vec<usize>,
    pub instrument: Option<usize>,
}

pub fn mixer(line: &Line) -> Vec<Input> {
    let tracks = &line.tracks;
    let input = |name: String, tracks: Vec<usize>, instrument| {
        let numbers = tracks
            .iter()
            .filter_map(|i| line.tracks[*i].number)
            .map(|n| n.to_string())
            .collect::<Vec<_>>()
            .join("·");
        Input {
            name,
            numbers,
            tracks,
            instrument,
        }
    };
    let mut used = vec![false; tracks.len()];
    let mut returns = Vec::new();
    for (i, instrument) in line.instruments.iter().enumerate() {
        let mut indices = instrument
            .tracks
            .iter()
            .filter_map(|name| tracks.iter().position(|t| &t.name == name))
            .collect::<Vec<_>>();
        // Only a two-track return is stereo. Extra outputs keep
        // their mixer rows instead of overwriting the next row.
        if indices.len() > 2 {
            indices.truncate(1);
        }
        for &j in &indices {
            used[j] = true;
        }
        returns.push(input(instrument.name.clone(), indices, Some(i)));
    }
    let mut channels = Vec::new();
    for (i, track) in tracks.iter().enumerate() {
        if used[i] {
            continue;
        }
        if let Some(base) = track.name.strip_suffix("-left")
            && let Some(next) = tracks.get(i + 1)
            && !used[i + 1]
            && next.name.strip_suffix("-right") == Some(base)
        {
            used[i + 1] = true;
            channels.push(input(base.to_owned(), vec![i, i + 1], None));
        } else {
            channels.push(input(track.name.clone(), vec![i], None));
        }
    }
    channels.extend(returns);
    channels
}

/// What takes over the label of a row.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Alarm {
    Fault,
    Clip,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Row {
    pub place: grid::Row,
    pub name: String,
    /// Where the sound comes from, with the most useful piece first: the
    /// numbers of the inputs on the mixer and the name of what a synthesizer
    /// plays, or the MIDI channel of a part and the place of its sound.
    pub small: Vec<String>,
    /// The first piece of the small print when it changes what the row means. It is there
    /// even when the name has to give up some of its room.
    pub state: &'static str,
    /// The level, or what is wrong.
    pub value: String,
    pub bright: bool,
    pub alarm: Option<Alarm>,
    /// The tracks of a row of sound.
    pub tracks: Vec<usize>,
    /// The tracks are a song that is split.
    pub backing: bool,
    /// The instrument and the MIDI channels of a row of notes that come from a keyboard.
    pub notes: Option<(String, Channels)>,
    /// The `Sequencer` whose own notes the row has.
    pub sequencer: Option<String>,
    /// What a `Sequencer` plays, before its notes.
    pub plays: Option<Plays>,
    /// What the keyboard does with the row. An older `control` doesn't say it.
    pub mark: Option<Mark>,
}

/// What a `Sequencer` plays, and why nobody hears it.
#[derive(Debug, Clone, PartialEq)]
pub struct Plays {
    pub pattern: String,
    pub why: Option<String>,
    /// Somebody has to do something about it.
    pub fault: bool,
    /// How many rows the words are for. Neighbors that play the same pattern have it
    /// once, and it is 0 in all but the first of them.
    pub rows: usize,
}

impl Row {
    /// The row has the level of a sound. The value of another one is a fault.
    pub fn has_level(&self) -> bool {
        self.notes.is_none() && self.plays.is_none()
    }
}

/// The key of a row and its badge.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Mark {
    pub cap: Option<String>,
    pub lit: bool,
    pub dim: bool,
    pub badges: Badges,
}

/// The rows of the page that is open, to find the one of an input.
struct Marks<'a> {
    rows: &'a [contract::Row],
    solos: bool,
    short: bool,
}

impl<'a> Marks<'a> {
    fn of(line: &'a Line, grid: &Grid) -> Option<Self> {
        let page = line.page.as_ref()?;
        Some(Self {
            rows: &page.rows,
            solos: page.rows.iter().any(|row| row.soloed),
            short: grid.columns > 1,
        })
    }

    /// The row with this input, and the names of its tracks.
    fn row(&self, line: &Line, input: &Input) -> (Option<&'a contract::Row>, Vec<String>) {
        let tracks = input.tracks.iter().filter_map(|i| line.tracks.get(*i));
        let names: Vec<_> = tracks.map(|track| track.name.clone()).collect();
        let mut rows = self.rows.iter();
        let row = rows.find(|row| row.tracks.iter().any(|track| names.contains(track)));
        (row, names)
    }

    /// The mark of an input. A group of inputs has one row above them with the key and the
    /// badges.
    fn mark(&self, line: &Line, input: &Input, child: bool) -> Mark {
        match self.row(line, input).0 {
            Some(row) if child => Mark {
                dim: row.dim || row.muted,
                ..Mark::default()
            },
            Some(row) => self.of_row(row),
            None => Mark::default(),
        }
    }

    fn of_row(&self, row: &contract::Row) -> Mark {
        Mark {
            cap: row.cap.clone(),
            lit: row.lit,
            dim: row.dim || row.muted,
            badges: Badges {
                muted: row.muted,
                soloed: row.soloed,
                solos: self.solos,
                short: self.short,
            },
        }
    }

    /// Where the sound of an input comes from. `control` says it when the row is
    /// only this input.
    fn print(&self, line: &Line, input: &Input) -> String {
        match self.row(line, input) {
            (Some(row), names) if row.tracks == names && !row.print.is_empty() => {
                row.print.join(" · ")
            }
            _ if input.numbers.is_empty() => String::new(),
            _ => format!("in {}", input.numbers),
        }
    }
}

/// The level of some tracks together, or what is wrong with one of them.
pub fn level_of(studio: &Studio, tracks: &[String], now: f64) -> (String, Option<Alarm>) {
    let history = &studio.history;
    let sounds: Vec<_> = tracks
        .iter()
        .filter_map(|name| history.tracks.get(name))
        .collect();
    let session = history.start.is_some();
    let peak = sounds.iter().filter_map(|sound| sound.in_view(now));
    value(
        dead_side(&sounds, now),
        sounds.iter().any(|sound| sound.clips(session, now)),
        peak.reduce(f64::max),
    )
}

/// A fault comes before a clip, and a clip before the level.
fn value(fault: Option<String>, clips: bool, peak: Option<f64>) -> (String, Option<Alarm>) {
    match fault {
        Some(fault) => (fault, Some(Alarm::Fault)),
        None if clips => ("clip".into(), Some(Alarm::Clip)),
        None => (level(peak), None),
    }
}

#[derive(Debug, Clone, PartialEq)]
pub enum Channels {
    Except(Vec<u8>),
    Some(Vec<u8>),
}

impl Channels {
    pub fn contains(&self, channel: u8) -> bool {
        match self {
            Self::Except(channels) => !channels.contains(&channel),
            Self::Some(channels) => channels.contains(&channel),
        }
    }
}

/// The rows of the page, and how many of them each instrument has for the parts that a
/// person plays.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Slots {
    session: bool,
    inputs: Vec<(String, Option<usize>)>,
    /// The input that is a song and has a line for its parts.
    backing: Option<usize>,
    items: Vec<Item>,
}

impl Slots {
    /// A session keeps the rows that it began with, also when somebody
    /// chooses another sound with more parts or fewer. Only an instrument without a row
    /// for a person gets one when somebody plays it.
    pub fn of(line: &Line, old: Option<&Self>) -> Self {
        let inputs = mixer(line);
        let families = Families::of(line, &inputs);
        let slots = |input: &Input| {
            let parts = |i: usize| {
                let parts = families.parts(&line.instruments[i], input).len();
                // An instrument that nothing plays has a row that says what it is, and one
                // that doesn't say its parts has a row for everything that a person plays.
                let whole = line.instruments[i].parts.is_empty();
                parts.max(usize::from(whole || !families.has_sequencer(input)))
            };
            (input.name.clone(), input.instrument.map(parts))
        };
        let mut new = Self {
            session: line.session.is_some(),
            // The sides of a pair with other names have a row each.
            backing: inputs
                .iter()
                .rposition(|input| !sides(line, &input.tracks).is_empty()),
            inputs: inputs.iter().map(slots).collect(),
            items: Vec::new(),
        };
        let names = |slots: &Self| -> Vec<_> {
            let inputs = slots.inputs.iter();
            inputs
                .map(|(name, parts)| (name.clone(), parts.is_some()))
                .collect()
        };
        if let Some(old) = old
            && old.session
            && new.session
            && names(old) == names(&new)
        {
            new.backing = new.backing.or(old.backing);
            // Where only Sequencers played, a person who begins to play needs a row.
            let kept = old.inputs.iter().filter(|(_, parts)| *parts != Some(0));
            for (name, parts) in kept {
                let mut inputs = new.inputs.iter_mut();
                if let Some(input) = inputs.find(|input| input.0 == *name) {
                    input.1 = *parts;
                }
            }
        }
        new.items = families.items(&new.inputs, new.backing);
        new
    }

    pub fn lay(&self, bottom: f32) -> Grid {
        grid::lay(&self.items, bottom)
    }
}

/// The pieces of a small print that there are.
fn pieces<const N: usize>(all: [&str; N]) -> Vec<String> {
    let there = all.into_iter().filter(|piece| !piece.is_empty());
    there.map(Into::into).collect()
}

/// What a row of notes has at its place.
#[derive(Debug)]
struct Part {
    name: String,
    small: Vec<String>,
    channels: Channels,
}

/// The parts in the row of notes at `slot`. `parts` are the ones that a person plays, and
/// `taken` has the channels of the others.
fn part(
    instrument: &Instrument,
    (parts, taken): (&[&contract::Part], &[u8]),
    slot: usize,
    slots: usize,
) -> Part {
    let others = || Channels::Except(taken.to_vec());
    let row = |name: &str, [channel, bank]: [&str; 2], channels| Part {
        name: name.into(),
        small: pieces([channel, bank]),
        channels,
    };
    let empty = row("", ["", ""], Channels::Some(Vec::new()));
    if parts.is_empty() || slots == 1 && !one_of_many(instrument, parts) {
        let bank = instrument.bank.as_deref().unwrap_or_default();
        // Several parts have no channel in common.
        let one = match parts {
            [part] => channel(part.channel),
            _ => String::new(),
        };
        return match (slot, &instrument.selection, parts.first()) {
            (1.., ..) => empty,
            (_, Some(selection), _) => row(selection, [&one, bank], others()),
            (_, None, Some(part)) => row(&part.patch, [&one, &part.bank], others()),
            (_, None, None) => row("notes", ["", ""], others()),
        };
    }
    match parts.get(slot..).unwrap_or_default() {
        [] => empty,
        rest @ [_, _, ..] if slot + 1 == slots => {
            let channels = rest.iter().map(|part| part.channel).collect();
            let name = format!("{} more parts", rest.len());
            row(&name, ["", ""], Channels::Some(channels))
        }
        [part, ..] => {
            let small = [&*channel(part.channel), &part.bank];
            row(&part.patch, small, Channels::Some(vec![part.channel]))
        }
    }
}

/// The channel of a part, as the small print has it.
fn channel(number: u8) -> String {
    match number {
        0 => String::new(),
        number => format!("ch {number}"),
    }
}

/// Whether one part has a row, and others that nobody plays have none. The row then
/// is about that part, and not about the set.
fn one_of_many(instrument: &Instrument, parts: &[&contract::Part]) -> bool {
    parts.len() == 1 && instrument.parts.len() > 1
}

/// The name of the parts of an instrument together. A row of notes that has it
/// already says it first.
fn set<'a>(instrument: &'a Instrument, parts: &[&contract::Part], slots: Option<usize>) -> &'a str {
    let alone = instrument.parts.is_empty() || slots == Some(1) && !one_of_many(instrument, parts);
    let name = instrument.selection.as_deref().filter(|_| !alone);
    name.unwrap_or_default()
}

/// A level with its sign. Nobody plays into an input without one.
fn level(peak: Option<f64>) -> String {
    match peak.filter(|peak| *peak > PLAYED) {
        Some(peak) if peak.round() < 0. => format!("−{}", -peak.round()),
        Some(peak) => peak.round().abs().to_string(),
        None => String::new(),
    }
}

/// The side of a pair that gives nothing while the other one sounds. A side
/// that never sounded can belong to a player that uses only the other one.
fn dead_side(sides: &[&Sound], now: f64) -> Option<String> {
    let &[left, right] = sides else {
        return None;
    };
    [("left", left, right), ("right", right, left)]
        .into_iter()
        .find_map(|(name, side, other)| {
            let since = side.dead_since(now).filter(|_| other.plays(now))?;
            Some(format!("{name} silent {}", elapsed::text(now - since)))
        })
}

pub fn sounds<'a>(studio: &'a Studio, tracks: &[usize]) -> Vec<&'a Sound> {
    let line = studio.line();
    tracks
        .iter()
        .filter_map(|i| studio.history.tracks.get(&line.tracks.get(*i)?.name))
        .collect()
}

/// The sides of the song that these tracks bring in, when the line has one
/// that is split. The only track of a song has both sides.
fn sides(line: &Line, tracks: &[usize]) -> Vec<usize> {
    let Some(backing) = &line.play_along else {
        return Vec::new();
    };
    let side = |i: &usize| {
        let name = &line.tracks.get(*i)?.name;
        backing.tracks.iter().position(|track| track == name)
    };
    match (
        tracks.iter().filter_map(side).collect(),
        backing.tracks.len(),
    ) {
        (sides, 1) if sides == [0] => vec![0, 1],
        (sides, _) => sides,
    }
}

/// The sound that a row draws. A song has what the player hears of it and not
/// what comes in, so its wave lines up with the wave of the player.
pub fn shown<'a>(studio: &'a Studio, tracks: &[usize]) -> Vec<&'a Sound> {
    match &sides(studio.line(), tracks)[..] {
        [] => sounds(studio, tracks),
        sides => {
            let backing = sides.iter().filter_map(|i| studio.history.backing.get(*i));
            backing.collect()
        }
    }
}

/// How long the name of a part stays bright after its last note, in seconds.
const RESTS: f64 = 3.;

/// Everything that the rows are made of.
struct Room<'a> {
    studio: &'a Studio,
    line: &'a Line,
    slots: &'a Slots,
    inputs: Vec<Input>,
    marks: Option<Marks<'a>>,
    now: f64,
}

impl Room<'_> {
    /// Whether somebody hears a note on these channels now, or `None` when the
    /// instrument sends no notes.
    fn sounds(&self, instrument: &str, channels: &Channels) -> Option<bool> {
        let voices = self.studio.history.score.voices(instrument);
        let mut voices = voices
            .filter(|voice| channels.contains(voice.channel))
            .peekable();
        voices.peek()?;
        let mut notes = voices.flat_map(|voice| &voice.notes);
        Some(notes.any(|note| self.is_new(note)))
    }

    /// Whether a `Sequencer` plays a note now, or `None` when nobody listens to it. The
    /// keyboard says nothing about that, also when it plays the same channel.
    fn plays(&self, sequencer: &str) -> Option<bool> {
        let mut heard = self.line.sequencers.iter();
        heard.find(|it| it.name == sequencer)?;
        let voice = self.studio.history.score.sequencer(sequencer)?;
        Some(voice.notes.iter().any(|note| self.is_new(note)))
    }

    fn is_new(&self, note: &Note) -> bool {
        note.end.is_none_or(|end| end > self.now - RESTS)
    }

    /// Some inputs together. Each of them says below it what is wrong with it.
    fn group(&self, place: &grid::Row, row: &contract::Row) -> Row {
        let history = &self.studio.history;
        let sounds = row
            .tracks
            .iter()
            .filter_map(|name| history.tracks.get(name));
        let sounds: Vec<_> = sounds.collect();
        let peaks = sounds.iter().filter_map(|sound| sound.in_view(self.now));
        Row {
            name: row.name.clone(),
            value: level(peaks.reduce(f64::max)),
            bright: sounds.iter().any(|sound| sound.plays(self.now)),
            mark: self.marks.as_ref().map(|marks| marks.of_row(row)),
            ..Row::at(place)
        }
    }

    fn sound(&self, place: &grid::Row, i: usize, families: &Families) -> Row {
        let (studio, line, now) = (self.studio, self.line, self.now);
        let history = &studio.history;
        let input = &self.inputs[i];
        let sounds = sounds(studio, &input.tracks);
        let shown = shown(studio, &input.tracks);
        let peak = shown.iter().filter_map(|s| s.in_view(now)).reduce(f64::max);
        let instrument = input.instrument.map(|i| &line.instruments[i]);
        let slots = self.slots.inputs[i].1;
        let set = instrument.map_or("", |it| set(it, &families.parts(it, input), slots));
        // The first row of its notes says it, when there is one.
        let away = instrument.is_some_and(|it| it.connected == Some(false)) && slots == Some(0);
        let session = history.start.is_some();
        let mute = instrument.is_some() && history.score.no_sound(&input.name, session, now);
        let fault = dead_side(&sounds, now).or(mute.then(|| "no sound".into()));
        let clips = sounds.iter().any(|sound| sound.clips(session, now));
        let (value, alarm) = value(fault, clips, peak);
        let numbers = match &self.marks {
            Some(marks) => marks.print(line, input),
            None => input.numbers.clone(),
        };
        let backing = !sides(line, &input.tracks).is_empty();
        let song = line.play_along.as_ref().filter(|_| backing);
        let direct = song.is_some_and(|song| song.state == PlayAlongState::Direct);
        let state = match (direct, away) {
            (true, _) => "direct",
            (_, true) => "disconnected",
            _ => "",
        };
        let marks = self.marks.as_ref();
        Row {
            name: input.name.clone(),
            small: pieces([state, &numbers, set]),
            state,
            value,
            bright: shown.iter().any(|sound| sound.plays(now)),
            alarm,
            tracks: input.tracks.clone(),
            backing,
            mark: marks.map(|marks| marks.mark(line, input, place.child)),
            ..Row::at(place)
        }
    }

    /// A part that a person plays.
    fn notes(&self, place: &grid::Row, i: usize, slot: usize, families: &Families) -> Row {
        let input = &self.inputs[i];
        let instrument = &self.line.instruments[input.instrument.unwrap_or_default()];
        let parts = families.parts(instrument, input);
        let taken = families.channels(input);
        let slots = self.slots.inputs[i].1.unwrap_or(1);
        let part = part(instrument, (&parts, &taken), slot, slots);
        let away = instrument.connected == Some(false) && slot == 0;
        let marks = self.marks.as_ref();
        Row {
            name: part.name,
            small: part.small,
            value: if away { "disconnected" } else { "" }.into(),
            bright: self.sounds(&input.name, &part.channels) == Some(true),
            notes: Some((input.name.clone(), part.channels)),
            // The key and the badges are at the sound.
            mark: marks.map(|marks| marks.mark(self.line, input, true)),
            ..Row::at(place)
        }
    }

    fn sequencer(&self, place: &grid::Row, i: usize, families: &Families) -> Row {
        let row = families.sequencers[i];
        let number = row.channel.unwrap_or_default();
        let input = families.sound(row).map(|i| &self.inputs[i]);
        let instrument = input.and_then(|input| Some(&self.line.instruments[input.instrument?]));
        let parts = instrument.map_or(&[][..], |it| &it.parts);
        let part = parts.iter().find(|part| part.channel == number);
        let sound = part.map_or("", |part| &part.patch);
        // A person can play the same channel. When two Sequencers share it, one of them has
        // the notes of the person.
        let notes = input
            .filter(|input| input.instrument.is_some() && families.player(input, number) == Some(i))
            .map(|input| (input.name.clone(), Channels::Some(vec![number])));
        let runs = || {
            let page = self.line.page.as_ref();
            page.is_some_and(|page| page.clock.is_some())
        };
        let quiet = row.note.is_some() || row.muted;
        Row {
            name: row.name.clone(),
            small: pieces([sound, &channel(number)]),
            bright: !quiet && self.plays(&row.name).unwrap_or_else(runs),
            notes,
            sequencer: Some(row.name.clone()),
            plays: Some(Plays {
                pattern: row.print.join(" · "),
                why: row.note.clone(),
                fault: !row.dim,
                rows: 1,
            }),
            mark: self.marks.as_ref().map(|marks| Mark {
                dim: false,
                ..marks.of_row(row)
            }),
            ..Row::at(place)
        }
    }
}

impl Row {
    fn at(place: &grid::Row) -> Self {
        Self {
            place: place.clone(),
            name: String::new(),
            small: Vec::new(),
            state: "",
            value: String::new(),
            bright: false,
            alarm: None,
            tracks: Vec::new(),
            backing: false,
            notes: None,
            sequencer: None,
            plays: None,
            mark: None,
        }
    }
}

pub fn rows(studio: &Studio, slots: &Slots, grid: &Grid, now: f64) -> Vec<Row> {
    let line = studio.line();
    let room = Room {
        studio,
        line,
        slots,
        inputs: mixer(line),
        marks: Marks::of(line, grid),
        now,
    };
    let families = Families::of(line, &room.inputs);
    let row = |place: &grid::Row| match place.kind {
        Kind::Sound(i) => room.sound(place, i, &families),
        Kind::Group(i) => room.group(place, &families.rows[i]),
        Kind::Sequencer(i) => room.sequencer(place, i, &families),
        Kind::Notes(i, slot) => room.notes(place, i, slot, &families),
    };
    let mut rows: Vec<_> = grid.rows.iter().map(row).collect();
    families::once(&mut rows);
    rows
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Some seconds, and the peak of each track in them.
    type Span<'a> = (u32, &'a [f64]);
    use crate::stream::Heard;

    #[test]
    fn only_neighbors_and_instrument_returns_are_paired() {
        let line = contract::read(
            r#"{"state":"ready","tracks":[
        {"name":"a-left","number":1},{"name":"a-right","number":2},
        {"name":"b-left"},{"name":"l"},{"name":"b-right"},{"name":"r"}],
        "instruments":[{"name":"organ","tracks":["l","r"]}]}"#,
        )
        .unwrap();
        let mixer = mixer(&line);
        let names: Vec<_> = mixer.iter().map(|r| r.name.as_str()).collect();
        assert_eq!(names, ["a", "b-left", "b-right", "organ"]);
        assert_eq!(mixer[0].numbers, "1·2");
        assert_eq!(mixer[3].tracks, [3, 5]);
    }

    #[test]
    fn a_third_return_keeps_its_own_row() {
        let line = contract::read(
            r#"{"tracks":[{"name":"one"},{"name":"two"},{"name":"three"}],
          "instruments":[{"name":"keys","tracks":["one","two","three"]}]}"#,
        )
        .unwrap();
        let rows = mixer(&line);
        assert_eq!(rows.len(), 3);
        assert!(rows.iter().all(|r| r.tracks.len() == 1));
    }

    /// The name, the level and the brightness of each row, and the row above
    /// the line of the parts.
    fn backing(
        tracks: &[&str],
        of: &[&str],
        own: f64,
        heard: [f64; 2],
    ) -> (Vec<Row>, Option<String>) {
        let mut studio = Studio::default();
        let track = |name: &&str| serde_json::json!({"name": name, "peak": own});
        let line = serde_json::json!({
            "state": "ready", "tracks": tracks.iter().map(track).collect::<Vec<_>>(),
            "playAlong": {"tracks": of, "heard": {"left": heard[0], "right": heard[1]}},
        });
        studio.hear(&Heard::Line(line.to_string()), 1.);
        let slots = Slots::of(studio.line(), None);
        let grid = slots.lay(1080. - grid::FOOT);
        let rows = rows(&studio, &slots, &grid, 1.);
        let above = grid.strip.map(|strip| {
            let mut above = rows.iter().rev();
            let row = above.find(|row| row.place.top < strip.top);
            row.unwrap().name.clone()
        });
        (rows, above)
    }

    #[test]
    fn a_song_has_the_level_that_the_player_hears() {
        let pair = ["phone-left", "phone-right"];
        for (tracks, of, heard, levels, above) in [
            (
                &["mic", "phone-left", "phone-right"][..],
                &pair[..],
                [-10., -90.],
                &["−20", "−10"][..],
                Some("phone"),
            ),
            (
                &["phone-left", "phone-right", "mic"],
                &pair,
                [-90., -90.],
                &["", "−20"],
                Some("phone"),
            ),
            (
                &["tape", "mic"],
                &["tape"],
                [-90., -9.],
                &["−9", "−20"],
                Some("tape"),
            ),
            // The names of these don't say that they are a pair.
            (
                &["one", "two", "mic"],
                &["two", "one"],
                [-9., -30.],
                &["−30", "−9", "−20"],
                Some("two"),
            ),
            (&["mic"], &pair, [-9., -9.], &["−20"], None),
            (&["mic"], &[], [-9., -9.], &["−20"], None),
        ] {
            let (rows, strip) = backing(tracks, of, -20., heard);
            let got: Vec<_> = rows.iter().map(|row| row.value.as_str()).collect();
            assert_eq!(got, levels, "{tracks:?}");
            assert_eq!(strip.as_deref(), above, "{tracks:?}");
            let bright = rows.iter().map(|row| row.bright);
            assert!(
                bright.eq(levels.iter().map(|level| !level.is_empty())),
                "{tracks:?}"
            );
        }
    }

    /// The session saves what comes in, so a clip there is a fault, and a
    /// song that is as loud as it can be is none.
    #[test]
    fn a_song_clips_where_it_comes_in() {
        let pair = ["phone-left", "phone-right"];
        assert_eq!(backing(&pair, &pair, 0., [-9., -9.]).0[0].value, "clip");
        assert_eq!(backing(&pair, &pair, -20., [0., 0.]).0[0].value, "0");
    }

    /// People hear the tracks themselves then, and a session saves them.
    #[test]
    fn a_song_that_is_heard_directly_has_its_own_level_and_says_so() {
        for (state, value, small) in [
            ("playing", "−9", "17·18"),
            ("direct", "−20", "direct · 17·18"),
        ] {
            let mut studio = Studio::default();
            let line = serde_json::json!({
                "state": "recording", "session": {"name": "a", "seconds": 5},
                "tracks": [
                    {"name": "mic", "number": 1, "peak": -30},
                    {"name": "phone-left", "number": 17, "peak": -24},
                    {"name": "phone-right", "number": 18, "peak": -20},
                ],
                "playAlong": {
                    "tracks": ["phone-left", "phone-right"], "state": state,
                    "heard": {"left": -9, "right": -12}, "saved": false,
                },
            });
            studio.hear(&Heard::Line(line.to_string()), 1.);
            let slots = Slots::of(studio.line(), None);
            let rows = rows(&studio, &slots, &slots.lay(1080. - grid::FOOT), 1.);
            assert_eq!(rows[0].small, ["1"], "{state}");
            assert_eq!(
                (rows[1].value.as_str(), rows[1].small.join(" · ").as_str()),
                (value, small)
            );
            let saved = studio
                .history
                .backing
                .each_ref()
                .map(|side| side.detail[0].saved);
            assert_eq!(saved, [state == "direct"; 2], "{state}");
        }
    }

    /// A session has no tracks for a moment, and `control` can learn of a song
    /// while one runs.
    #[test]
    fn a_session_keeps_the_line_of_its_song() {
        let line = |backing: bool| {
            let mut line = serde_json::json!({
                "state": "recording", "session": {"name": "a"}, "tracks": [{"name": "phone"}],
            });
            if backing {
                line["playAlong"] = serde_json::json!({"tracks": ["phone"]});
            }
            contract::read(&line.to_string()).unwrap()
        };
        let place = |slots: &Slots| slots.lay(1080. - grid::FOOT).strip.is_some();
        let with = Slots::of(&line(true), None);
        let without = Slots::of(&line(false), None);
        assert_eq!((place(&with), place(&without)), (true, false));
        assert!(place(&Slots::of(&line(false), Some(&with))));
        assert!(place(&Slots::of(&line(true), Some(&without))));
    }

    fn synthesizer(session: bool, patches: &[&str]) -> Line {
        contract::read(&line_text(session, patches)).unwrap()
    }

    fn line_text(session: bool, patches: &[&str]) -> String {
        let parts: Vec<_> = patches
            .iter()
            .zip(1..)
            .map(|(patch, channel)| serde_json::json!({"patch": patch, "channel": channel}))
            .collect();
        let mut line = serde_json::json!({
            "state": "ready", "tracks": [{"name": "voice"}],
            "instruments": [{"name": "keys", "parts": parts, "selection": "Evening"}],
        });
        if session {
            line["state"] = "recording".into();
            line["session"] = serde_json::json!({"name": "a", "seconds": 5});
        }
        line.to_string()
    }

    fn names(line: &Line, slots: &Slots) -> Vec<String> {
        let count = slots.inputs[1].1.unwrap();
        (0..count)
            .map(|slot| {
                let instrument = &line.instruments[0];
                part(instrument, (&instrument.played(), &[]), slot, count).name
            })
            .collect()
    }

    #[test]
    fn a_session_keeps_its_rows_when_the_parts_change() {
        let began = Slots::of(&synthesizer(true, &["Reed", "Choir", "Felt"]), None);
        let cases = [
            (vec!["Reed", "Choir", "Felt"], ["Reed", "Choir", "Felt"]),
            (vec!["Harp"], ["Harp", "", ""]),
            (vec![], ["Evening", "", ""]),
            (vec!["A", "B", "C", "D"], ["A", "B", "2 more parts"]),
        ];
        for (patches, want) in cases {
            let line = synthesizer(true, &patches);
            let slots = Slots::of(&line, Some(&began));
            assert_eq!(slots, began);
            assert_eq!(names(&line, &slots), want);
        }
    }

    /// `control` names the tracks of a session a moment after its start.
    #[test]
    fn the_rows_stay_when_a_session_starts_and_ends() {
        let mut studio = Studio::default();
        let mut slots = None;
        let organ = |saving: bool| {
            format!(
                r#","tracks":[{{"name":"voice","number":7}},{{"name":"organ","number":12}}],
                "instruments":[{{"name":"organ","tracks":["organ"],"saving":{saving},"selection":"Evening",
                "parts":[{{"channel":1,"patch":"Reed","bank":"PR-A 4"}},
                {{"channel":2,"patch":"Flute","bank":"USER 9"}}]}}]"#
            )
        };
        let (idle, saving) = (organ(false), organ(true));
        let backing = [
            ("ready", "", &*idle),
            ("starting", "a", ""),
            ("recording", "a", ""),
            ("recording", "a", &*saving),
            ("stopping", "a", ""),
            ("ready", "", &*idle),
        ];
        for ((state, name, rest), at) in backing.into_iter().zip(0..) {
            let at = f64::from(at);
            let session = match name {
                "" => String::new(),
                name => format!(r#","session":{{"name":"{name}"}}"#),
            };
            let line = format!(r#"{{"state":"{state}"{session}{rest}}}"#);
            studio.hear(&Heard::Line(line), at);
            let now = Slots::of(studio.line(), slots.as_ref());
            let rows = rows(&studio, &now, &now.lay(1080. - grid::FOOT), at);
            let names: Vec<_> = rows
                .iter()
                .map(|row| (row.name.as_str(), row.small.join(" · ")))
                .collect();
            let want = [
                ("voice", "7"),
                ("organ", "12 · Evening"),
                ("Reed", "ch 1 · PR-A 4"),
                ("Flute", "ch 2 · USER 9"),
            ]
            .map(|(name, small)| (name, small.to_owned()));
            assert_eq!(names, want, "{state} at {at}");
            let tiles = crate::words::Words::of(&studio, at).tiles;
            assert_eq!(tiles, [], "{state} at {at}");
            slots = Some(now);
        }
    }

    #[test]
    fn a_sound_says_where_the_synthesizer_has_it() {
        let place = |instrument: serde_json::Value, slot: usize, slots: usize| {
            let instrument: Instrument = serde_json::from_value(instrument).unwrap();
            let part = part(&instrument, (&instrument.played(), &[]), slot, slots);
            (part.name, part.small.join(" · "))
        };
        let harbor = serde_json::json!({"patch": "Glass Harbor", "channel": 1, "bank": "PR-A 12"});
        let tide = serde_json::json!({"patch": "Low Tide", "channel": 12, "bank": "PR-B 31"});
        let one = serde_json::json!({"selection": "Glass Harbor", "bank": "PR-A 12"});
        let set = serde_json::json!({"selection": "Evening", "parts": [harbor]});
        let three = serde_json::json!({"selection": "Evening", "parts": [harbor, tide, tide]});
        let reed = serde_json::json!({"patch": "Reed", "bank": "PR-A 4"});
        let older = serde_json::json!({"parts": [reed, reed]});
        for (instrument, slot, slots, name, bank) in [
            (&one, 0, 1, "Glass Harbor", "PR-A 12"),
            (&one, 0, 3, "Glass Harbor", "PR-A 12"),
            (&one, 1, 3, "", ""),
            // A set of sounds has no place of its own.
            (&set, 0, 1, "Evening", "ch 1"),
            (&three, 0, 1, "Evening", ""),
            (&three, 0, 3, "Glass Harbor", "ch 1 · PR-A 12"),
            (&three, 1, 3, "Low Tide", "ch 12 · PR-B 31"),
            (&older, 0, 2, "Reed", "PR-A 4"),
            (&three, 1, 2, "2 more parts", ""),
        ] {
            let got = place(instrument.clone(), slot, slots);
            assert_eq!(got, (name.into(), bank.into()), "{slot} of {slots}");
        }
    }

    /// Its row of notes has the name of a single sound already.
    #[test]
    fn the_sound_of_a_synthesizer_names_a_set_of_sounds() {
        let small = |patches: &[&str]| {
            let mut studio = Studio::default();
            studio.hear(&Heard::Line(line_text(false, patches)), 1.);
            let slots = Slots::of(studio.line(), None);
            let rows = rows(&studio, &slots, &slots.lay(1080. - grid::FOOT), 1.);
            rows[1].small.join(" · ")
        };
        assert_eq!(small(&["Reed", "Choir"]), "Evening");
        assert_eq!(small(&["Reed"]), "");
        assert_eq!(small(&[]), "");
    }

    #[test]
    fn a_new_choice_between_sessions_gets_its_own_rows() {
        let old = Slots::of(&synthesizer(false, &["Reed"]), None);
        let line = synthesizer(false, &["A", "B"]);
        assert_eq!(names(&line, &Slots::of(&line, Some(&old))), ["A", "B"]);
        let line = synthesizer(true, &["A", "B"]);
        assert_eq!(names(&line, &Slots::of(&line, Some(&old))), ["A", "B"]);
    }

    /// The rows after these spans, each with its seconds and the peaks of its
    /// tracks.
    fn heard(state: &str, names: &[&str], spans: &[Span]) -> Vec<Row> {
        let mut studio = Studio::default();
        let mut now = 0;
        for (seconds, peaks) in spans {
            for _ in 0..*seconds {
                let tracks: Vec<_> = names
                    .iter()
                    .zip(*peaks)
                    .map(|(name, peak)| serde_json::json!({"name": name, "peak": peak}))
                    .collect();
                let mut line = serde_json::json!({
                    "state": state, "live": true, "now": now * 1000, "tracks": tracks,
                });
                if state == "recording" {
                    line["session"] = serde_json::json!({"name": "a", "seconds": now});
                }
                studio.hear(&Heard::Line(line.to_string()), f64::from(now));
                now += 1;
            }
        }
        let slots = Slots::of(studio.line(), None);
        let grid = slots.lay(1080. - grid::FOOT);
        rows(&studio, &slots, &grid, f64::from(now - 1))
    }

    #[test]
    fn a_side_that_dies_beside_a_living_one_is_a_fault() {
        let pair = ["room-left", "room-right"];
        let cases: [(&str, &[Span], &str); 5] = [
            (
                "dead",
                &[(2, &[-20., -20.]), (15, &[-120., -20.])],
                "left silent 0:14",
            ),
            ("not yet", &[(2, &[-20., -20.]), (8, &[-120., -20.])], "−20"),
            ("never heard", &[(17, &[-120., -20.])], "−20"),
            ("both", &[(2, &[-20., -20.]), (15, &[-120., -120.])], ""),
            (
                "the other one rests",
                &[(2, &[-20., -20.]), (15, &[-120., -55.])],
                "",
            ),
        ];
        for (name, spans, want) in cases {
            assert_eq!(heard("recording", &pair, spans)[0].value, want, "{name}");
        }
    }

    #[test]
    fn an_input_that_goes_quiet_is_dim_and_no_fault() {
        let rows = heard("recording", &["phone"], &[(5, &[-12.]), (30, &[-150.])]);
        assert_eq!((rows[0].bright, rows[0].alarm), (false, None));
        assert_eq!(rows[0].value, "");
    }

    #[test]
    fn a_clip_stays_for_the_session_and_ten_seconds_without_one() {
        for (state, quiet, want) in [
            ("recording", 60, "clip"),
            ("ready", 9, "clip"),
            ("ready", 10, "0"),
        ] {
            let rows = heard(state, &["voice"], &[(1, &[0.]), (quiet, &[-20.])]);
            assert_eq!(rows[0].value, want, "{state} after {quiet} s");
        }
    }

    #[test]
    fn a_level_is_the_highest_in_view() {
        let peaks: &[Span] = &[(1, &[-6.4]), (5, &[-30.])];
        assert_eq!(heard("ready", &["voice"], peaks)[0].value, "−6");
        let later: &[Span] = &[(1, &[-6.4]), (14, &[-30.])];
        assert_eq!(heard("ready", &["voice"], later)[0].value, "−30");
        assert_eq!(level(Some(0.)), "0");
        assert_eq!(level(Some(-40.)), "");
    }
}
