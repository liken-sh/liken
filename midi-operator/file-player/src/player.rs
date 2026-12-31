use std::rc::Rc;
use std::sync::Arc;

use clock::{Notes, Part, Song as Place, Time, log};

use crate::shelf::Ready;
use crate::song::{DRUM_CHANNEL, Note, Song};

/// Gives the player its song.
pub trait Songs {
    /// What can play now.
    fn ready(&self) -> Option<Arc<Ready>>;
    /// Asks for a file by its number. It waits for nothing.
    fn choose(&self, number: usize);
}

/// Plays one song at a time on a clock.
pub struct Player {
    songs: Rc<dyn Songs>,
    drums: bool,             // It plays on the channel of the drums.
    song: Option<Arc<Song>>, // nothing until the first file is read

    notes: std::ops::Range<usize>, // what's left of this bar
    ends: [u64; 128], // the tick at which each note ends, or 0 for one that doesn't sound
    on: usize,        // how many notes sound

    unswept: bool, // A note began since the last All Notes Off.
    delayed: bool, // It was due in an earlier bar.

    announced: Announcement,
}

/// What the log says that plays: the song, and the meter of the clock.
type Announcement = (Option<Arc<Song>>, i64, i64);

impl Player {
    /// The channel counts from 1 to 16.
    pub fn new(songs: Rc<dyn Songs>, channel: u8) -> Self {
        Self {
            songs,
            drums: channel == DRUM_CHANNEL + 1,
            song: None,
            notes: 0..0,
            ends: [0; 128],
            on: 0,
            unswept: false,
            delayed: false,
            announced: (None, 0, 0),
        }
    }

    /// The first note that is left.
    fn next(&self) -> Option<&Note> {
        self.song
            .as_ref()
            .filter(|_| !self.notes.is_empty())
            .map(|song| &song.notes[self.notes.start])
    }

    /// The next note, when it belongs to the last tick.
    fn owed(&self, place: &Place) -> Option<&Note> {
        self.next()
            .filter(|note| i64::from(note.tick) < place.position)
    }

    /// The song, when it has the meter of the clock.
    fn fitting(&self, place: &Place) -> Option<&Arc<Song>> {
        self.song
            .as_ref()
            .filter(|song| song.beats == place.beats && song.unit == place.unit)
    }

    /// Plays the next note.
    fn strike(&mut self, place: &Place, notes: &mut Notes) {
        let Some(&note) = self.next() else { return };
        self.notes.start += 1;
        self.end(note.key, notes);
        notes.begin(note.key, note.velocity);
        self.ends[usize::from(note.key)] = place.ticks + note.length as u64;
        self.on += 1;
        self.unswept = true;
    }

    /// Ends a note if it sounds.
    fn end(&mut self, key: u8, notes: &mut Notes) {
        if std::mem::take(&mut self.ends[usize::from(key)]) != 0 {
            notes.end(key);
            self.on -= 1;
        }
    }

    fn end_all(&mut self, notes: &mut Notes) {
        (0..128).for_each(|key| self.end(key, notes));
    }

    /// Sends All Notes Off in the rest after the last note of a bar, as the bass does. A
    /// synthesizer that plays one note at a time, with legato, would otherwise be silent
    /// after one end that got lost on the way. A drum sounds anew each time.
    fn sweep(&mut self, notes: &mut Notes) {
        if self.unswept && !self.drums && self.on == 0 && (self.delayed || self.notes.is_empty()) {
            notes.end_all();
            (self.unswept, self.delayed) = (false, false);
        }
    }

    /// Logs what plays, once for each change.
    fn announce(&mut self, place: &Place) {
        let (song, beats, unit) = &self.announced;
        if is_same(song.as_ref(), self.song.as_ref())
            && (*beats, *unit) == (place.beats, place.unit)
        {
            return;
        }
        self.announced = (self.song.clone(), place.beats, place.unit);
        let Some(song) = &self.song else {
            log::info("Silent until there is a MIDI file to play", &[]);
            return;
        };
        let line = if self.fitting(place).is_none() {
            "Silent, because the file has another meter than the clock"
        } else if song.remark.is_empty() {
            "Playing"
        } else {
            &song.remark
        };
        let channels: Vec<String> = song.channels.iter().map(ToString::to_string).collect();
        log::info(
            line,
            &[
                ("file", &song.path),
                ("bars", &song.bars()),
                ("channelsOfTheFile", &format!("[{}]", channels.join(" "))),
                ("fileMeter", &format!("{}/{}", song.beats, song.unit)),
                ("clockMeter", &format!("{}/{}", place.beats, place.unit)),
            ],
        );
    }
}

fn is_same(a: Option<&Arc<Song>>, b: Option<&Arc<Song>>) -> bool {
    match (a, b) {
        (Some(a), Some(b)) => Arc::ptr_eq(a, b),
        (a, b) => a.is_none() && b.is_none(),
    }
}

/// Returns the bar of the song that plays now, from 0. It comes from the clock alone, so
/// two Sequencers with one file are always at the same place, also when one began late. A
/// chord loop decides it for a file that is no longer than the loop. A longer one would go
/// back to its beginning with the loop.
fn bar_of(song: &Song, place: &Place) -> usize {
    let bars = song.bars() as i64;
    let bar = match place.loop_bar() {
        Some(bar) if bars <= bar.length => bar.pattern_bar(bars),
        _ => (place.bar_number - 1) % bars,
    };
    bar as usize
}

impl Part for Player {
    fn quarter_notes_per_minute(&self) -> i64 {
        self.song
            .as_ref()
            .map_or(120, |song| song.quarter_notes_per_minute)
    }

    fn due(&self, place: &Place) -> Option<Time> {
        self.owed(place).map(|note| place.at(note.after.into()))
    }

    fn wake(&mut self, place: &Place, notes: &mut Notes) {
        while self.due(place).is_some_and(|due| due <= place.now) {
            self.strike(place, notes);
        }
        notes.send();
    }

    fn overdue(&mut self, place: &Place, notes: &mut Notes) {
        while self.owed(place).is_some() {
            self.strike(place, notes);
        }
    }

    fn bar(&mut self, place: &Place, notes: &mut Notes) {
        let next = self
            .songs
            .ready()
            .and_then(|ready| ready.song(place.beats, place.unit));
        if !is_same(next.as_ref(), self.song.as_ref()) {
            self.end_all(notes); // A long note of the last song isn't in this one.
            self.song = next;
        }
        self.delayed = self.unswept;
        self.notes = match self.fitting(place) {
            Some(song) if place.bar_number >= 1 => song.bar(bar_of(song, place)),
            _ => 0..0,
        };
    }

    fn tick(&mut self, place: &Place, notes: &mut Notes) {
        while self
            .next()
            .is_some_and(|note| i64::from(note.tick) == place.position && note.after == 0)
        {
            self.strike(place, notes);
        }
        // The ends come after the notes, because nobody hears a late one.
        for key in 0..128 {
            if self.ends[usize::from(key)] <= place.ticks {
                self.end(key, notes);
            }
        }
        self.sweep(notes);
        notes.send();
        if place.position == 0 {
            self.announce(place);
        }
    }

    fn stop(&mut self, _place: &Place, notes: &mut Notes) {
        self.notes = 0..0;
        self.end_all(notes);
        self.sweep(notes);
        notes.send();
    }

    fn program(&mut self, number: usize) {
        self.songs.choose(number);
    }
}
