//! The list of the songs and of the sessions that a person can go on with.

use std::collections::BTreeSet;
use std::sync::Arc;

use recording::{Recording, Song};
use screen_contract::{Header, Page, PageName, Row, RowKind};

use super::opened::fresh_song;
use super::places::playing_time;
use crate::facts::Facts;
use crate::pages::{
    Actions, Open, Pages, TWICE_PRESSED, Word, action, empty_page, explain, hint, text, words,
};
use crate::session::{born_at, is_in_archive, name_of as session_name, recorded_nothing, start_of};
use crate::song::{date, kept_layers, length, seconds};
use crate::time::{Span, Time};

/// How many sessions the list has.
const SHOWN_SESSIONS: usize = 8;

/// One row of the list. The new song has no uid.
#[derive(Clone, Debug, Default)]
pub struct SongChoice {
    pub(super) uid: String,
    at: Time,
    pub(super) song: Option<Arc<Song>>,
    pub(super) session: Option<Arc<Recording>>,
}

/// Returns the sessions that can become a song: they are over, their sound is in the archive,
/// and no song has them. `all` has the ones of one Recorder. A song that began as a session has
/// its name.
pub fn open_sessions(all: &[Arc<Recording>], songs: &[Arc<Song>]) -> Vec<Arc<Recording>> {
    let used: BTreeSet<&str> = songs
        .iter()
        .flat_map(|song| &song.spec.takes)
        .map(|take| &*take.recording.uid)
        .collect();
    let named: BTreeSet<&str> = songs.iter().map(|song| &*song.metadata.name).collect();
    let is_open = |each: &&Arc<Recording>| {
        let held = &each.metadata;
        let free = !used.contains(&*held.uid) && !named.contains(&*held.name);
        each.spec.song.is_empty()
            && !each.active()
            && free
            && is_in_archive(each)
            && !recorded_nothing(each)
    };
    let mut out: Vec<_> = all.iter().filter(is_open).cloned().collect();
    out.sort_by_key(|session| std::cmp::Reverse(born_at(&session.metadata)));
    out.truncate(SHOWN_SESSIONS);
    out
}

/// The name that a person gave a song, or an empty text. This program once wrote the date of a
/// session into the title, and that is no name.
pub(super) fn name_of<'a>(f: &Facts, song: &'a Song) -> &'a str {
    if song.spec.title == f.date(date(song)) {
        ""
    } else {
        &song.spec.title
    }
}

fn layers_words(count: usize) -> String {
    match count {
        0 => "no layers".into(),
        1 => "1 layer".into(),
        _ => format!("{count} layers"),
    }
}

/// What the keys of the list do. `drums` is whether the drums play. They stop for a song, and
/// its square says so, because nobody expects that.
pub(crate) fn songs_word(key: &str, drums: bool) -> Word {
    match key {
        "enter" if drums => Word::two("open", "open, stop drums"),
        "enter" => "open".into(),
        "space" if drums => Word::two("record", "record, stop drums"),
        "space" => "record".into(),
        "↑ ↓" => "choose".into(),
        "up" => "row above".into(),
        "down" => "row below".into(),
        "n" => "name".into(),
        "esc" => "live view".into(),
        "/" => "keys".into(),
        _ => Word::default(),
    }
}

impl SongChoice {
    fn draw(&self, f: &Facts) -> Row {
        if let Some(song) = &self.song {
            let mut row = Row {
                kind: RowKind::Song,
                name: name_of(f, song).to_owned(),
                print: vec![playing_time(seconds(length(song), song)), f.date(self.at)],
                note: text(layers_words(kept_layers(&song.spec).count())),
                ..Row::default()
            };
            if row.name.is_empty() {
                row.name = row.print.pop().unwrap_or_default();
            }
            return row;
        }
        let Some(session) = &self.session else {
            return Row {
                kind: RowKind::New,
                name: "new song".into(),
                ..Row::default()
            };
        };
        let length =
            Span::read(&session.status.length).map(|length| playing_time(length.as_seconds()));
        Row {
            kind: RowKind::Session,
            name: f.date(self.at),
            print: length.into_iter().collect(),
            ..Row::default()
        }
    }
}

impl Pages {
    /// The rows, the newest first after the new song. A song has the changes of this page that
    /// nobody has written yet.
    pub(super) fn choices(&self, f: &Facts) -> Vec<SongChoice> {
        let mut list = vec![SongChoice::default()];
        for song in &f.songs {
            let mut song = Arc::clone(song);
            let uid = song.metadata.uid.clone();
            for closed in self
                .leaving
                .iter()
                .filter(|closed| closed.known && closed.base.metadata.uid == uid)
            {
                for late in &closed.waiting {
                    late.change.apply(&mut Arc::make_mut(&mut song).spec);
                }
            }
            list.push(SongChoice {
                uid,
                at: date(&song),
                song: Some(song),
                session: None,
            });
        }
        list.extend(f.sessions.iter().map(|session| SongChoice {
            uid: session.metadata.uid.clone(),
            at: start_of(session),
            song: None,
            session: Some(Arc::clone(session)),
        }));
        list[1..].sort_by(|one, other| other.at.cmp(&one.at).then_with(|| one.uid.cmp(&other.uid)));
        list
    }

    /// Lights the newest one from today, because somebody most likely goes on with it.
    pub(crate) fn open_songs(&mut self, f: &Facts) {
        self.open = Open::Songs;
        let newest = self
            .choices(f)
            .into_iter()
            .nth(1)
            .filter(|newest| f.date(newest.at) == f.date(f.now));
        self.choice = newest.map(|newest| newest.uid).unwrap_or_default();
    }

    pub(super) fn chosen(&self, list: &[SongChoice]) -> usize {
        list.iter()
            .position(|choice| choice.uid == self.choice)
            .unwrap_or(0)
    }

    pub(crate) fn songs_actions(&self, f: &Facts) -> Actions {
        let choose = |down: bool| {
            action(move |p: &mut Self, f, _| {
                let list = p.choices(f);
                let at = p.chosen(&list);
                let next = if down {
                    (at + 1).min(list.len() - 1)
                } else {
                    at.saturating_sub(1)
                };
                p.choice.clone_from(&list[next].uid);
            })
        };
        let mut actions = Actions::new();
        actions.insert("up", choose(false));
        actions.insert("down", choose(true));
        actions.insert("/", action(|p: &mut Self, _, _| p.toggle_help()));
        actions.insert("enter", action(|p: &mut Self, f, _| p.open_choice(f)));
        let leave = action(|p: &mut Self, _, _| {
            if p.help {
                p.toggle_help();
            } else {
                p.open = Open::LiveView;
            }
        });
        actions.insert("esc", leave);
        let list = self.choices(f);
        let chosen = &list[self.chosen(&list)];
        if !chosen.uid.is_empty() {
            let (uid, name) = (
                chosen.uid.clone(),
                chosen
                    .song
                    .as_ref()
                    .map_or("", |song| name_of(f, song))
                    .to_owned(),
            );
            actions.insert(
                "n",
                action(move |p: &mut Self, f, _| p.open_field(f, uid, name)),
            );
        }
        if f.room.is_free() {
            let record = action(|p: &mut Self, f, _| {
                p.open_choice(f);
                p.deaf_until = f.now + TWICE_PRESSED;
                p.record(f, "");
            });
            actions.insert("space", record);
        }
        actions
    }

    fn open_choice(&mut self, f: &Facts) {
        let list = self.choices(f);
        let chosen = &list[self.chosen(&list)];
        if let Some(song) = &chosen.song {
            self.open_song(f, Arc::clone(song));
        } else if let Some(session) = &chosen.session {
            self.open_session(f, session);
        } else {
            let name = f
                .recorder
                .as_ref()
                .map(|recorder| session_name(recorder, f.now))
                .unwrap_or_default();
            self.open_song(f, Arc::new(fresh_song(f, &name)));
        }
    }

    pub(crate) fn draw_songs(&self, f: &Facts) -> Page {
        let actions = self.songs_actions(f);
        let list = self.choices(f);
        let lit = self.chosen(&list);
        let mut page = empty_page(PageName::Songs);
        for (index, choice) in list.iter().enumerate() {
            let mut row = choice.draw(f);
            row.lit = index == lit;
            if !choice.uid.is_empty() {
                self.draw_typing(&mut row, &choice.uid);
            }
            page.rows.push(row);
        }
        if let Some(field) = &self.field {
            field.draw_page(&mut page);
            return page;
        }
        let does = if lit == 0 {
            "record a new song"
        } else {
            "record a new layer"
        };
        let action = actions.contains_key("space").then(|| does.to_owned());
        page.header = Some(Header {
            state: "Songs".into(),
            action,
            ..Header::default()
        });
        for key in ["enter", "↑ ↓", "n", "esc", "/"] {
            let works = key == "↑ ↓" || actions.contains_key(key);
            hint(&mut page, works, key, &songs_word(key, false).foot);
        }
        if self.help {
            let words = [
                words("enter", "enter", "open the selected song or session"),
                words("space", "space", "open it and record a new layer"),
                words("up", "↑ ↓", "select another"),
                words("n", "n", "name the selected song or session"),
                words("esc", "esc", "back to the live view"),
            ];
            explain(&mut page, f, &actions, &words);
        }
        page
    }
}
