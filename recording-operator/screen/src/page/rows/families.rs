//! What belongs together on the live view: the sound of an instrument with everything that
//! plays it, and a group of inputs with its microphones.

use super::{
    super::grid::{Item, Kind},
    Input, Row,
};
use crate::contract::{self, Instrument, Line, PageName, Part, RowKind};

/// The rows of the live view of `control`, and the inputs that they are about.
pub struct Families<'a> {
    line: &'a Line,
    inputs: &'a [Input],
    /// All rows of the page. An older `control` sends none.
    pub rows: &'a [contract::Row],
    pub sequencers: Vec<&'a contract::Row>,
}

impl<'a> Families<'a> {
    pub fn of(line: &'a Line, inputs: &'a [Input]) -> Self {
        let page = line.page.as_ref();
        let page = page.filter(|page| page.name == PageName::Main);
        let rows = page.map_or(&[][..], |page| &page.rows);
        let is_sequencer = |row: &&contract::Row| row.kind == RowKind::Sequencer;
        Self {
            line,
            inputs,
            rows,
            sequencers: rows.iter().filter(is_sequencer).collect(),
        }
    }

    fn has(&self, input: &Input, tracks: &[String]) -> bool {
        let own = input.tracks.iter().filter_map(|i| self.line.tracks.get(*i));
        own.into_iter().any(|track| tracks.contains(&track.name))
    }

    /// The input with the sound of a `Sequencer`.
    pub fn sound(&self, sequencer: &contract::Row) -> Option<usize> {
        let mut inputs = self.inputs.iter();
        inputs.position(|input| self.has(input, &sequencer.plays_into))
    }

    /// The `Sequencer`s that play this input, by their places in the list.
    fn players(&self, input: &Input) -> impl Iterator<Item = (usize, &contract::Row)> {
        let all = self.sequencers.iter().copied().enumerate();
        all.filter(move |(_, row)| self.sound(row).is_some_and(|i| self.inputs[i] == *input))
    }

    pub fn has_sequencer(&self, input: &Input) -> bool {
        self.players(input).next().is_some()
    }

    /// The `Sequencer`s of this input that have their channels. One that somebody has to
    /// repair plays nothing, so whatever sounds there is somebody else. One that only
    /// starts keeps its channel, because a row for some seconds would move the others.
    fn holders(&self, input: &Input) -> impl Iterator<Item = (usize, &contract::Row)> {
        let all = self.players(input);
        all.filter(|(_, row)| row.note.is_none() || row.dim)
    }

    /// The channels that a `Sequencer` plays.
    pub fn channels(&self, input: &Input) -> Vec<u8> {
        self.holders(input)
            .filter_map(|(_, row)| row.channel)
            .collect()
    }

    /// The `Sequencer` whose row has the notes of this channel. The words of one that starts
    /// have the place of its notes, a muted one plays none, and one with a pattern plays
    /// more than a click.
    pub fn player(&self, input: &Input, channel: u8) -> Option<usize> {
        let on = self.holders(input);
        let on = on.filter(|(_, row)| row.channel == Some(channel));
        let first = on.min_by_key(|(_, row)| (row.note.is_some(), row.muted, row.print.is_empty()));
        first.map(|(i, _)| i)
    }

    /// The parts of an instrument that a person plays.
    pub fn parts<'i>(&self, instrument: &'i Instrument, input: &Input) -> Vec<&'i Part> {
        let taken = self.channels(input);
        let mut parts = instrument.played();
        parts.retain(|part| !taken.contains(&part.channel));
        parts
    }

    /// The rows from the top. `slots` has the number of parts that each input has a row for.
    pub fn items(&self, slots: &[(String, Option<usize>)], backing: Option<usize>) -> Vec<Item> {
        let mut items = Vec::new();
        let mut done = vec![false; self.inputs.len()];
        let mut placed = vec![false; self.sequencers.len()];
        for i in 0..self.inputs.len() {
            if done[i] {
                continue;
            }
            let (row, members) = self.group(i);
            let is_group = members.len() > 1;
            if is_group {
                items.push(Item::of(Kind::Group(row)));
            }
            for &member in &members {
                done[member] = true;
                items.push(Item {
                    child: is_group,
                    strip: backing == Some(member),
                    ..Item::of(Kind::Sound(member))
                });
            }
            let mut alone = true;
            for (at, sequencer) in self.sequencers.iter().enumerate() {
                if self.sound(sequencer).is_some_and(|i| members.contains(&i)) {
                    placed[at] = true;
                    alone = false;
                    items.push(Item::below(Kind::Sequencer(at)));
                }
            }
            for &member in &members {
                let parts = slots[member].1.unwrap_or(0);
                items.extend((0..parts).map(|part| Item {
                    tall: parts == 1 && alone,
                    ..Item::below(Kind::Notes(member, part))
                }));
            }
        }
        let others = (0..placed.len()).filter(|at| !placed[*at]);
        items.extend(others.map(|at| Item::of(Kind::Sequencer(at))));
        items
    }

    /// The place of the page's row with this input, and all inputs of that row.
    fn group(&self, i: usize) -> (usize, Vec<usize>) {
        let mut rows = self.rows.iter();
        let row = rows.position(|row| self.has(&self.inputs[i], &row.tracks));
        let Some(row) = row else {
            return (0, vec![i]);
        };
        let has = |(_, input): &(usize, &Input)| self.has(input, &self.rows[row].tracks);
        let members = self.inputs.iter().enumerate().filter(has);
        (row, members.map(|(i, _)| i).collect())
    }
}

/// Takes away what the page would say twice: the pattern that neighbors share, and the
/// level of a group beside the only one of its inputs that sounds.
pub fn once(rows: &mut [Row]) {
    let shares = |one: &Row, next: &Row| {
        let (Some(one), Some(next)) = (&one.plays, &next.plays) else {
            return false;
        };
        one.is_like(next)
    };
    for same in rows.chunk_by_mut(|one, next| {
        shares(one, next) && next.place.child && one.place.column == next.place.column
    }) {
        let count = same.len();
        let (first, last) = (&same[0].place, &same[count - 1].place);
        let height = last.top + last.height - first.top;
        for (i, row) in same.iter_mut().enumerate() {
            if let Some(plays) = &mut row.plays {
                plays.rows = if i == 0 { count } else { 0 };
                plays.height = height;
            }
        }
    }
    for family in rows.chunk_by_mut(|_, next| next.place.child) {
        let [group, members @ ..] = family else {
            continue;
        };
        if !matches!(group.place.kind, Kind::Group(_)) {
            continue;
        }
        let levels = members.iter().filter(|row| row.alarm.is_none());
        if levels.filter(|row| !row.value.is_empty()).count() < 2 {
            let usual = members.iter_mut().filter(|row| row.alarm.is_none());
            usual.for_each(|row| row.value.clear());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::super::*;
    use crate::stream::Heard;
    use serde_json::{Value, json};

    fn band() -> Value {
        let text = include_str!("../../../testdata/page-main-clock-band.json");
        serde_json::from_str(text).unwrap()
    }

    fn shown(line: &Value) -> Vec<Row> {
        let mut studio = Studio::default();
        studio.hear(&Heard::Line(line.to_string()), 1.);
        let slots = Slots::of(studio.line(), None);
        let grid = slots.lay(1080. - grid::KEYS);
        rows(
            &studio,
            &slots,
            &grid,
            line["now"].as_f64().unwrap() / 1000.,
        )
    }

    /// The names, with > before a row that is below the one that it belongs to.
    fn names(rows: &[Row]) -> Vec<String> {
        let name = |row: &Row| format!("{}{}", if row.place.child { "> " } else { "" }, row.name);
        rows.iter().map(name).collect()
    }

    fn row<'a>(rows: &'a [Row], name: &str) -> &'a Row {
        rows.iter().find(|row| row.name == name).unwrap()
    }

    #[test]
    fn what_plays_an_instrument_is_below_its_sound() {
        let rows = shown(&band());
        assert_eq!(
            names(&rows),
            [
                "guitar",
                "keyboard",
                "vocal",
                "drum-kit",
                "> center",
                "> left",
                "> kick",
                "phone",
                "sound-module",
                "> drums",
                "> bass",
                "> click",
                "> Warm Piano"
            ]
        );
        assert_eq!(row(&rows, "drums").small, ["Room Kit", "ch 10"]);
        assert_eq!(row(&rows, "Warm Piano").small, ["ch 1", "PR-A 01"]);
    }

    /// The key and the badge are at the group, and its trace would be the one of its
    /// loudest input again.
    #[test]
    fn a_group_has_the_key_and_the_level_of_its_inputs() {
        let mut line = band();
        line["page"]["rows"][3]["muted"] = json!(true);
        let rows = shown(&line);
        let (group, center) = (row(&rows, "drum-kit"), row(&rows, "center"));
        let mark = |row: &Row| row.mark.clone().unwrap();
        assert_eq!((group.value.as_str(), group.tracks.len()), ("−37", 0));
        assert_eq!(
            (mark(group).cap.as_deref(), mark(group).badges.muted),
            (Some("4"), true)
        );
        assert_eq!((mark(center).cap, mark(center).badges.muted), (None, false));
        assert_eq!(center.small, ["in 10"]);
    }

    /// The level of the group is the one of its loudest input.
    #[test]
    fn an_input_has_its_own_level_only_beside_another_one_that_sounds() {
        for (left, center, value) in [(-44., "", ""), (-30., "−37", "−30")] {
            let mut line = band();
            line["tracks"][4]["peak"] = json!(left);
            let rows = shown(&line);
            let values = ["center", "left", "kick"].map(|name| row(&rows, name).value.as_str());
            assert_eq!(values, [center, value, ""], "{left}");
        }
    }

    #[test]
    fn a_fault_stays_at_the_input_that_has_it() {
        let mut line = band();
        line["tracks"][5]["peak"] = json!(0);
        let rows = shown(&line);
        assert_eq!(row(&rows, "kick").alarm, Some(Alarm::Clip));
        assert_eq!(row(&rows, "drum-kit").alarm, None);
    }

    #[test]
    fn neighbors_with_one_pattern_have_it_once() {
        let rows = shown(&band());
        let words = |name| row(&rows, name).plays.as_ref().unwrap();
        assert_eq!(words("drums").pattern, words("bass").pattern);
        assert_eq!(
            ["drums", "bass", "click"].map(|name| words(name).rows),
            [2, 0, 1]
        );
        let mut line = band();
        line["page"]["rows"][7]["print"] = json!(["jazz · ballad"]);
        let rows = shown(&line);
        let words = |name| row(&rows, name).plays.as_ref().unwrap();
        assert_eq!(["drums", "bass"].map(|name| words(name).rows), [1, 1]);
    }

    /// The line of the form is one for both, so they need the same one.
    #[test]
    fn neighbors_with_another_form_have_their_own_words() {
        for (drums, bass, rows) in [
            (json!("signpost"), json!("signpost"), [2, 0]),
            (json!("signpost"), json!("plain"), [1, 1]),
            (json!("signpost"), Value::Null, [1, 1]),
        ] {
            let mut line = band();
            line["page"]["rows"][6]["form"] = drums;
            line["page"]["rows"][7]["form"] = bass;
            let found = shown(&line);
            let plays = ["drums", "bass"].map(|name| row(&found, name).plays.clone().unwrap());
            assert_eq!(plays.clone().map(|plays| plays.rows), rows);
            let place = &row(&found, "drums").place;
            assert_eq!(plays[0].height > 1.5 * place.height, rows[0] == 2);
        }
    }

    /// The two can't be told apart, and a muted one sends nothing.
    #[test]
    fn the_notes_of_a_channel_are_in_one_row() {
        for (muted, want) in [
            ([false, false], ["drums"]),
            ([true, false], ["click"]),
            ([true, true], ["drums"]),
        ] {
            let mut line = band();
            line["page"]["rows"][8]["channel"] = json!(10);
            line["page"]["rows"][6]["muted"] = json!(muted[0]);
            line["page"]["rows"][8]["muted"] = json!(muted[1]);
            let rows = shown(&line);
            let has = |row: &&Row| {
                let notes = row.notes.as_ref();
                notes.is_some_and(|(_, on)| on.contains(10))
            };
            let names: Vec<_> = rows.iter().filter(has).map(|row| &row.name).collect();
            assert_eq!(names, want, "{muted:?}");
        }
    }

    /// The names of the rows whose notes are these, and not hidden by the words of a fault.
    fn heard_in(rows: &[Row], channel: u8) -> Vec<&str> {
        let has = |row: &&Row| {
            let notes = row.notes.as_ref();
            notes.is_some_and(|(_, on)| on.contains(channel))
                && row.plays.as_ref().is_none_or(|plays| plays.why.is_none())
        };
        rows.iter().filter(has).map(|row| &*row.name).collect()
    }

    /// Whoever plays the channel of a `Sequencer` that can't play is another one, or a
    /// person.
    #[test]
    fn a_sequencer_that_cannot_play_gives_its_channel_back() {
        let broken = "doesn't play in 3/4: press ] for another";
        for (why, passes, click, want) in [
            (None, false, 16, &["drums"][..]),
            (Some(broken), false, 16, &["Room Kit"]),
            (Some(broken), false, 10, &["click"]),
            (Some("starting"), true, 16, &[]),
            (Some("starting"), true, 10, &["click"]),
        ] {
            let mut line = band();
            line["page"]["rows"][6]["note"] = json!(why);
            line["page"]["rows"][6]["dim"] = json!(passes);
            line["page"]["rows"][8]["channel"] = json!(click);
            line["page"]["rows"][8]["muted"] = json!(false);
            let rows = shown(&line);
            assert_eq!(heard_in(&rows, 10), want, "{why:?}, click on {click}");
            let person = rows.iter().any(|row| row.name == "Room Kit");
            assert_eq!(person, want == ["Room Kit"], "{why:?}, click on {click}");
        }
    }

    /// A session keeps its rows, but the notes of a person are never without one.
    #[test]
    fn a_session_of_sequencers_gets_a_row_for_a_person() {
        let mut line = band();
        line["state"] = json!("recording");
        line["session"] = json!({"name": "a", "seconds": 5});
        line["instruments"][0]["parts"][0]["idle"] = json!(true);
        let mut studio = Studio::default();
        let mut hear = |line: &Value, old: Option<&Slots>| {
            studio.hear(&Heard::Line(line.to_string()), 1.);
            let slots = Slots::of(studio.line(), old);
            let grid = slots.lay(1080. - grid::KEYS);
            let now = line["now"].as_f64().unwrap() / 1000.;
            (rows(&studio, &slots, &grid, now), slots)
        };
        let (before, slots) = hear(&line, None);
        assert_eq!(
            names(&before)[8..],
            ["sound-module", "> drums", "> bass", "> click"]
        );
        let mut without = line.clone();
        without["page"]["rows"].as_array_mut().unwrap().remove(6);
        let (after, slots) = hear(&without, Some(&slots));
        assert_eq!(
            names(&after)[8..],
            ["sound-module", "> bass", "> click", "> Room Kit"]
        );
        assert_eq!(heard_in(&after, 10), ["Room Kit"]);
        // The row stays when the part rests.
        without["instruments"][0]["parts"][2]["idle"] = json!(true);
        let (rests, _) = hear(&without, Some(&slots));
        assert_eq!(rests.len(), after.len());
    }

    /// The click comes first by its name, and has no pattern.
    #[test]
    fn a_click_leaves_the_notes_of_its_channel_to_the_drums() {
        let text = include_str!("../../../testdata/page-main-clock-parts.json");
        let rows = shown(&serde_json::from_str(text).unwrap());
        let notes = ["click", "drums"].map(|name| row(&rows, name).notes.is_some());
        assert_eq!(notes, [false, true]);
    }

    /// The instrument plays, and the row of a part would have no part.
    #[test]
    fn an_instrument_that_only_sequencers_play_has_no_row_for_a_person() {
        let mut line = band();
        line["instruments"][0]["parts"][0]["idle"] = json!(true);
        line["instruments"][0]["connected"] = json!(false);
        let rows = shown(&line);
        assert_eq!(
            names(&rows)[8..],
            ["sound-module", "> drums", "> bass", "> click"]
        );
        assert_eq!(row(&rows, "sound-module").small[0], "disconnected");
    }

    /// One that says only which sound is chosen, and not which parts it has.
    #[test]
    fn an_instrument_without_parts_has_a_row_for_the_other_channels() {
        let mut line = band();
        line["instruments"][0]["parts"] = json!([]);
        let rows = shown(&line);
        let person = row(&rows, "Harbor Set");
        assert!(person.place.child);
        let (_, channels) = person.notes.as_ref().unwrap();
        assert_eq!(
            [1, 2, 10].map(|on| channels.contains(on)),
            [true, false, false]
        );
    }

    /// The Studio doesn't have it, or a selector chooses it.
    #[test]
    fn a_sequencer_of_an_unknown_instrument_is_a_row_like_the_others() {
        let mut line = band();
        let bass = line["page"]["rows"][7].as_object_mut().unwrap();
        bass.remove("playsInto");
        let rows = shown(&line);
        let names = names(&rows);
        assert_eq!(
            names[8..12],
            ["sound-module", "> drums", "> click", "> Warm Piano"]
        );
        assert_eq!(names[12..], ["> Finger Bass", "bass"]);
        assert!(row(&rows, "bass").notes.is_none());
        assert_eq!(row(&rows, "bass").small, ["ch 2"]);
    }

    /// A person doesn't have to find out by the names who plays.
    #[test]
    fn only_a_sequencer_that_plays_is_bright() {
        let mut line = band();
        let rows = shown(&line);
        let bright = |rows: &[Row]| ["drums", "bass", "click"].map(|name| row(rows, name).bright);
        assert_eq!(bright(&rows), [true, true, false]);
        line["now"] = json!(850_250.5);
        assert_eq!(
            bright(&shown(&line)),
            [false, true, false],
            "a long bass note"
        );
        // Without the notes, a clock that runs is all that is known.
        line["sequencers"] = json!([]);
        assert_eq!(bright(&shown(&line)), [true, true, false]);
        line["page"].as_object_mut().unwrap().remove("clock");
        assert_eq!(bright(&shown(&line)), [false; 3]);
    }

    /// The band without any note of a `Sequencer`, and somebody played its drums from a
    /// keyboard a moment ago.
    fn unheard() -> Value {
        let mut line = band();
        line.as_object_mut().unwrap().remove("sequencers");
        let drums = json!({"channel": 10, "notes": [[36, 96, 820_000.5, 820_040.5]]});
        line["instruments"][0]["channels"] = json!([drums]);
        line
    }

    /// The keyboard says nothing about a `Sequencer`.
    #[test]
    fn the_silence_of_a_keyboard_is_not_the_silence_of_a_sequencer() {
        let bright = |rows: &[Row]| ["drums", "bass", "click"].map(|name| row(rows, name).bright);
        assert_eq!(bright(&shown(&unheard())), [true, true, false]);
    }

    /// The bass rests until somebody plays a chord.
    #[test]
    fn a_sequencer_that_rests_is_dim_while_the_clock_runs() {
        let mut line = unheard();
        let hit = json!([[36, 96, 840_200.5, null]]);
        line["sequencers"] = json!([
            {"name": "drums", "plays": {"channel": 10, "notes": hit}},
            {"name": "bass", "plays": {"channel": 2, "notes": []}},
        ]);
        let bright = |rows: &[Row]| ["drums", "bass"].map(|name| row(rows, name).bright);
        assert_eq!(bright(&shown(&line)), [true, false]);
    }

    /// An older `control` sends no page.
    #[test]
    fn a_line_without_a_page_has_every_input_in_a_row() {
        let mut line = band();
        line.as_object_mut().unwrap().remove("page");
        let names = names(&shown(&line));
        assert_eq!(names[..4], ["guitar", "keyboard", "vocal", "center"]);
        assert_eq!(names[7..9], ["sound-module", "> Warm Piano"]);
    }
}
