use screen_contract::{Page, PageName, Row, RowKind};

use super::digit_cap;
use super::rows::MainRow;
use crate::clock::{Performer, words_of};
use crate::effects::Effect;
use crate::facts::Facts;
use crate::inputs::{InputRow, InputTrack};
use crate::pages::{Actions, Pages, action, empty_page, explain, hint};

/// The keys that mean something on the live view. The letter of a part of a song never takes
/// one of them.
pub(crate) const MAIN_KEYS: [&str; 9] = [
    "space", "enter", "up", "down", "digit", "m", "s", "/", "esc",
];

/// The ones that come before a part of a song too when the Recorder has a clock.
pub(crate) const CLOCK_KEYS: [&str; 5] = ["j", "l", "[", "]", "\\"];

pub(crate) fn is_main_key(name: &str, has_clock: bool) -> bool {
    MAIN_KEYS.contains(&name) || has_clock && CLOCK_KEYS.contains(&name)
}

/// Is false while a session is being recorded, because its page is this one.
fn can_open_songs(f: &Facts) -> bool {
    f.has_layers() && !f.pressing && f.room.active().is_none()
}

impl Pages {
    pub(crate) fn main_actions(&self, f: &Facts) -> Actions {
        let mut actions = Actions::new();
        actions.insert(
            "space",
            action(|p: &mut Self, _, _| p.request(Effect::PressRoom)),
        );
        let rows = f.main_rows();
        if can_open_songs(f) {
            actions.insert("enter", action(|p: &mut Self, f, _| p.open_songs(f)));
        }
        if rows.len() > 1 {
            actions.insert("up", action(|p: &mut Self, f, _| p.light_row(f, false)));
            actions.insert("down", action(|p: &mut Self, f, _| p.light_row(f, true)));
        }
        if !rows.is_empty() {
            let mute = action(|p: &mut Self, f, k| {
                if let Some(row) = p.numbered_row(f, k.row()) {
                    p.mute_main(f, row);
                }
            });
            actions.insert("digit", mute);
        }
        if self.lit_row(&rows).is_some() {
            let mute = action(|p: &mut Self, f, _| {
                let rows = f.main_rows();
                if let Some(lit) = p.lit_row(&rows) {
                    p.mute_main(f, rows[lit]);
                }
            });
            actions.insert("m", mute);
        }
        if f.song.phone.is_mutable() {
            actions.insert("s", action(Self::switch_song));
        }
        self.clock_actions(f, &mut actions);
        if actions.len() > 1 {
            actions.insert("/", action(|p: &mut Self, _, _| p.toggle_help()));
        }
        if self.help {
            actions.insert("esc", action(|p: &mut Self, _, _| p.toggle_help()));
        }
        actions
    }

    /// The place of the lit row, which is the first one until somebody moves. When a selected
    /// Sequencer is gone, none is lit, because M would mute something else.
    fn lit_row(&self, rows: &[MainRow]) -> Option<usize> {
        let is_lit = |row: &MainRow| match row {
            MainRow::Sequencer(sequencer) => {
                !self.sequencer.is_empty() && sequencer.name() == self.sequencer
            }
            MainRow::Input(row) => self.sequencer.is_empty() && row.id() == self.input,
        };
        let first = (self.sequencer.is_empty() && !rows.is_empty()).then_some(0);
        rows.iter().position(is_lit).or(first)
    }

    fn light_row(&mut self, f: &Facts, down: bool) {
        let rows = f.main_rows();
        let next = match self.lit_row(&rows) {
            Some(lit) if down => (lit + 1).min(rows.len() - 1),
            Some(lit) => lit.saturating_sub(1),
            None => 0,
        };
        self.input.clear();
        self.sequencer.clear();
        match rows[next] {
            MainRow::Input(row) => row.id().clone_into(&mut self.input),
            MainRow::Sequencer(sequencer) => sequencer.name().clone_into(&mut self.sequencer),
        }
    }

    fn mute_main(&mut self, f: &Facts, row: MainRow) {
        match row {
            MainRow::Input(row) => self.mute_row(f, row),
            MainRow::Sequencer(sequencer) => self.mute_sequencer(sequencer),
        }
    }

    /// Mutes every input of a row, or none of them when all are muted.
    pub(crate) fn mute_row(&mut self, f: &Facts, row: &InputRow) {
        match row.unsafe_to_mute() {
            Some(why) => self.complain(f, why),
            None => self.mute(&row.tracks, row.muted_next()),
        }
    }

    /// Asks each Mixer once for all of its inputs. Two tracks can be one input, such as the two
    /// sides of an aux input.
    pub(crate) fn mute(&mut self, tracks: &[InputTrack], muted: bool) {
        let mut commands: Vec<(String, Vec<String>)> = Vec::new();
        for track in tracks {
            let at = commands
                .iter()
                .position(|(mixer, _)| *mixer == track.mixer)
                .unwrap_or(commands.len());
            if at == commands.len() {
                commands.push((track.mixer.clone(), Vec::new()));
            }
            let inputs = &mut commands[at].1;
            if !inputs.contains(&track.input) {
                inputs.push(track.input.clone());
            }
        }
        for (mixer, inputs) in commands {
            self.request(Effect::MuteInputs {
                mixer,
                inputs,
                muted,
            });
        }
    }

    /// There is no page when no key but the space bar does anything and nobody finds chords. The
    /// screen then looks as it did before there were pages.
    pub(crate) fn draw_main(&self, f: &Facts) -> Option<Page> {
        let actions = self.main_actions(f);
        let works = |key: &str| actions.contains_key(key);
        if !works("/") && f.chords.is_none() {
            return None;
        }
        let mut page = empty_page(PageName::Main);
        let rows = f.main_rows();
        let numbers = self.numbered(f);
        let lit = self.lit_row(&rows).map(|lit| rows[lit].id());
        for row in f.all_main_rows() {
            let id = row.id();
            let cap = numbers
                .iter()
                .position(|number| *number == id)
                .and_then(digit_cap);
            let is_lit = lit.as_ref() == Some(&id);
            page.rows.push(match row {
                MainRow::Sequencer(sequencer) => self.sequencer_row(f, sequencer, cap, is_lit),
                MainRow::Input(row) => Row {
                    kind: RowKind::Input,
                    cap: cap.filter(|_| row.is_mutable()),
                    name: row.name.clone(),
                    print: vec![row.print()],
                    tracks: row.names(),
                    muted: row.is_muted(),
                    lit: is_lit,
                    ..Row::default()
                },
            });
        }
        page.clock = self.draw_clock(f);
        page.r#loop = self.draw_loop(f);
        // Beside the chords of a song, everybody reads the tempo of a clock that stands as the
        // one of the song. The keys change it only while the clock runs.
        let is_song = page
            .r#loop
            .as_ref()
            .is_some_and(|chords| chords.name.is_some());
        if f.clock.wanted.is_some() && page.clock.is_none() && !is_song {
            page.tempo = Some(words_of(f.clock.tempo()));
        }
        if self.chords.is_some() {
            self.chord_foot(f, &mut page);
            return Some(page);
        }
        hint(
            &mut page,
            works("enter"),
            "enter",
            &self.main_word(f, "enter").foot,
        );
        if self.is_teaching() {
            self.teaching_foot(f, &mut page, &actions);
        } else {
            self.main_foot(f, &mut page, &actions);
        }
        hint(&mut page, works("/"), "/", "keys");
        if self.help {
            explain(&mut page, f, &actions, &self.main_help(f));
            // A pad never opens a bar, because its chord needs the computer keyboard.
            let help = page.help.iter_mut().flatten();
            for hint in help.filter(|hint| hint.keys == "← →") {
                hint.pad = None;
            }
        }
        Some(page)
    }
}
