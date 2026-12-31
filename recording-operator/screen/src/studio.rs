//! What the screen knows about the studio: the last line, when it arrived,
//! and what the lines before it said.

use crate::contract::{self, Instrument, Line, PageName, PlayAlong, PlayAlongState, State, Track};
use crate::elapsed::Elapsed;
use crate::history::History;
use crate::song::{self, Song};
use crate::stream::Heard;

/// How long the last line counts, in seconds. `control` repeats its line
/// every second when nothing changes, so a longer silence means that it
/// hangs.
pub const SILENCE: f64 = 5.0;

/// Why the screen shows Unknown.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Doubt {
    /// `control` itself said that it doesn't know.
    Told,
    /// The screen has had no line since it started.
    NothingYet,
    /// The stream ended.
    Lost,
    /// The stream is open, and no line has arrived for [`SILENCE`] seconds.
    Silent,
    /// The last line made no sense.
    Unreadable,
}

/// What the studio is doing, as far as the screen can tell.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Status {
    Ready,
    Starting,
    Recording,
    Interrupted,
    Stopping,
    Unknown(Doubt),
}

#[derive(Debug)]
pub struct Studio {
    /// The last line that made sense. It stays after the stream ends,
    /// because a session that was running then may be running still.
    line: Line,
    heard_at: f64,
    /// Set while the last thing that the stream did wasn't a good line.
    doubt: Option<Doubt>,
    /// The count of the active session. It exists only during Recording,
    /// so the time stands still in every other state.
    elapsed: Option<Elapsed>,
    /// The last inputs and instruments that `control` named, and the song that
    /// came with them.
    inputs: (Vec<Track>, Vec<Instrument>, Option<PlayAlong>),
    /// When the song is heard that comes in now, in seconds of control's clock.
    song_due: Option<f64>,
    pub history: History,
    pub song: Song,
}

/// A line that disagrees with the count of the screen by less than this, in
/// seconds, doesn't change it. A number would go back for a moment.
const DISAGREES: f64 = 0.3;

impl Default for Studio {
    fn default() -> Self {
        Self {
            line: Line::default(),
            heard_at: 0.0,
            doubt: Some(Doubt::NothingYet),
            elapsed: None,
            inputs: Default::default(),
            song_due: None,
            history: History::default(),
            song: Song::default(),
        }
    }
}

impl Studio {
    /// Takes what the stream did at second `at`.
    pub fn hear(&mut self, heard: &Heard, at: f64) {
        match heard {
            Heard::Overview(past) => self.history.merge(past),
            Heard::Wave(piece) => self.song.waves.merge(piece),
            Heard::Line(text) => match contract::read(text) {
                Ok(line) => self.take(line, at),
                Err(error) => {
                    // `control` repeats its line every second, so only the
                    // first one goes to the log.
                    if self.doubt != Some(Doubt::Unreadable) {
                        eprintln!("studio-screen: reading a line of the stream: {error}");
                    }
                    self.doubt = Some(Doubt::Unreadable);
                }
            },
            // The first reason stays until the next good line. The reader
            // tries to connect all the time, and how that fails says nothing
            // about why the lines stopped.
            Heard::End | Heard::Silence if self.doubt.is_some() => {}
            // The reader and this clock both wait 5 seconds, and either can
            // be first.
            Heard::End if at < self.heard_at + SILENCE => {
                eprintln!("studio-screen: `control` closed the connection");
                self.doubt = Some(Doubt::Lost);
            }
            Heard::End | Heard::Silence => {
                eprintln!("studio-screen: `control` has sent nothing for 5 seconds");
                self.doubt = Some(Doubt::Silent);
            }
        }
    }

    /// A session has no tracks until the recorder says what it saves, and
    /// maybe none when it stops. Nothing in the room changed, so the inputs
    /// of the line before stay, without their levels.
    fn keep_inputs(&mut self, line: &mut Line) {
        if !line.tracks.is_empty() {
            self.inputs = (
                line.tracks.clone(),
                line.instruments.clone(),
                line.play_along.clone(),
            );
            return;
        }
        if matches!(line.state, State::Ready | State::Unknown) {
            return;
        }
        let (tracks, instruments, backing) = self.inputs.clone();
        line.play_along = line.play_along.take().or_else(|| {
            backing.map(|backing| PlayAlong {
                heard: None,
                saved: false,
                ..backing
            })
        });
        let quiet = |track: Track| Track {
            name: track.name,
            number: track.number,
            ..Track::default()
        };
        line.tracks = tracks.into_iter().map(quiet).collect();
        if line.instruments.is_empty() {
            // Nobody said yet that the notes of the session aren't saved.
            let quiet = |instrument: Instrument| Instrument {
                saving: true,
                channels: Vec::new(),
                ..instrument
            };
            line.instruments = instruments.into_iter().map(quiet).collect();
        }
    }

    fn take(&mut self, mut line: Line, at: f64) {
        self.keep_inputs(&mut line);
        if self.doubt.is_some() || at >= self.heard_at + SILENCE {
            // The input could have had a signal while nobody was
            // listening. The overview can restore continuous silence.
            for sound in self.history.tracks.values_mut() {
                sound.disconnect();
            }
        }
        let name = |line: &Line| line.session.as_ref().map(|session| session.name.clone());
        self.elapsed = match (line.state, &line.session, self.elapsed) {
            (State::Recording, Some(session), Some(mut elapsed))
                if name(&line) == name(&self.line) =>
            {
                elapsed.hear(session.seconds, at);
                Some(elapsed)
            }
            (State::Recording, Some(session), _) => Some(Elapsed::new(session.seconds, at)),
            _ => None,
        };

        self.history.hear(&line, at, self.elapsed);
        let now = line.now.map_or(at, |ms| ms / 1000.0);
        self.song.hear(&line, now);
        self.expect(&line, now);
        self.line = line;
        self.heard_at = at;
        self.doubt = None;
    }

    /// Keeps the time at which the song is heard. A line without the tracks can
    /// have no seconds, and the wait goes on.
    fn expect(&mut self, line: &Line, now: f64) {
        let backing = line.play_along.as_ref();
        let starts = backing.filter(|backing| backing.state == PlayAlongState::Starting);
        let Some(backing) = starts else {
            self.song_due = None;
            return;
        };
        let Some(left) = backing.left.filter(|_| !line.tracks.is_empty()) else {
            return;
        };
        let due = if left > 0. { now + left } else { now - 1. };
        let agrees = |old: &f64| (old - due).abs() < DISAGREES || left <= 0. && *old <= due;
        self.song_due = self.song_due.filter(agrees).or(Some(due));
    }

    /// When the song is heard that comes in now, in seconds of control's clock.
    pub fn heard_from(&self) -> Option<f64> {
        self.song_due
    }

    pub fn status(&self, at: f64) -> Status {
        if let Some(doubt) = self.doubt {
            return Status::Unknown(doubt);
        }
        if at >= self.heard_at + SILENCE {
            return Status::Unknown(Doubt::Silent);
        }
        match self.line.state {
            State::Ready => Status::Ready,
            State::Starting => Status::Starting,
            State::Recording => Status::Recording,
            State::Interrupted => Status::Interrupted,
            State::Stopping => Status::Stopping,
            State::Unknown => Status::Unknown(Doubt::Told),
        }
    }

    /// The last line that made sense.
    pub fn line(&self) -> &Line {
        &self.line
    }

    /// The length of the active session at second `at`, or `None` without
    /// one. When the screen has lost track, it is the length at the last
    /// line.
    pub fn elapsed(&self, at: f64) -> Option<f64> {
        let session = self.line.session.as_ref()?;
        let until = match self.status(at) {
            Status::Recording => at,
            _ => self.heard_at,
        };
        Some(
            self.elapsed
                .map_or(session.seconds, |elapsed| elapsed.at(until)),
        )
    }

    /// The next second at which the picture changes if the stream stays
    /// quiet.
    pub fn next_change(&self, at: f64) -> Option<f64> {
        if let Status::Unknown(doubt) = self.status(at)
            && doubt != Doubt::Told
        {
            return None;
        }
        let silence = self.heard_at + SILENCE;
        if self.counts() || self.fills(at) {
            return Some(at);
        }
        if self.names_its_header() {
            // Between the takes nothing moves for minutes, and a song that runs
            // moves by less than a pixel in most frames.
            if self.history.moves(at) {
                return Some(at);
            }
            let song = song::open(&self.line).and_then(|page| page.chart.as_ref());
            let runs = song.filter(|chart| chart.runs);
            let next = runs.map(|chart| at + self.song.next_step(chart, self.history.now(at)));
            return Some(next.map_or(silence, |next| next.min(silence)));
        }
        // The traces scroll at the harness frame rate.
        if self.history.scrolling(at)
            && (matches!(
                self.line.state,
                State::Recording | State::Interrupted | State::Starting | State::Stopping
            ) || self.line.state == State::Ready
                && self.history.moves(at)
                && (!self.line.dark || self.line.message.is_some()))
        {
            return Some(at);
        }
        let clock = self.elapsed.and_then(|elapsed| elapsed.next_change(at));
        clock
            .into_iter()
            .chain(Some(silence))
            .min_by(f64::total_cmp)
    }

    /// The line below the chord of now grows until the next one.
    pub fn fills(&self, at: f64) -> bool {
        let page = self.line.page.as_ref();
        let chords = page.and_then(|page| page.r#loop.as_ref());
        let over = chords.and_then(|chords| chords.over(self.history.now(at)));
        !self.line.dark && over.is_some_and(|over| over < 1.)
    }

    /// The page counts the seconds until a song is heard.
    fn counts(&self) -> bool {
        self.song_due.is_some() && !self.line.dark && !self.names_its_header()
    }

    /// The page is one of the songs, and nothing is wrong with the session. Then
    /// the traces of the inputs aren't on it.
    fn names_its_header(&self) -> bool {
        let states = [State::Ready, State::Starting, State::Recording];
        let page = self.line.page.as_ref();
        page.is_some_and(|page| page.name != PageName::Main) && states.contains(&self.line.state)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const READY: &str = r#"{"state":"ready"}"#;

    fn recording(seconds: f64, peak: f64) -> String {
        format!(
            r#"{{"state":"recording","session":{{"name":"a","seconds":{seconds}}},
                "tracks":[{{"name":"kick","peak":{peak}}}]}}"#
        )
    }

    /// A studio that heard each text as a line at its second.
    fn studio(lines: &[(f64, &str)]) -> Studio {
        let mut studio = Studio::default();
        for (at, text) in lines {
            studio.hear(&Heard::Line(text.to_string()), *at);
        }
        studio
    }

    /// Somebody can type a password into the field of a name by mistake, so the
    /// log gets nothing that the line says.
    #[test]
    fn the_log_quotes_nothing_of_a_line_that_the_screen_cant_read() {
        for line in [
            r#"{"state":"ready","session":"hunter2"}"#,
            r#"{"state":"ready","tracks":[{"name":"kick","peak":"hunter2"}]}"#,
            r#"{"state":"ready","page":{"rows":[{"name":"hunter2"#,
            r#"hunter2"#,
        ] {
            let error = contract::read(line).unwrap_err();
            assert!(!error.contains("hunter2"), "{error}");
        }
    }

    #[test]
    fn a_screen_without_a_line_is_unknown() {
        let mut studio = Studio::default();
        assert_eq!(studio.status(0.0), Status::Unknown(Doubt::NothingYet));
        studio.hear(&Heard::End, 1.0);
        assert_eq!(studio.status(1.0), Status::Unknown(Doubt::NothingYet));
        assert_eq!(studio.next_change(1.0), None);
    }

    #[test]
    fn a_line_sets_the_status() {
        let cases = [
            ("ready", Status::Ready),
            ("starting", Status::Starting),
            ("recording", Status::Recording),
            ("interrupted", Status::Interrupted),
            ("stopping", Status::Stopping),
            ("unknown", Status::Unknown(Doubt::Told)),
            ("rehearsing", Status::Unknown(Doubt::Told)),
        ];
        for (word, want) in cases {
            let session = if word == "recording" {
                r#","session":{"name":"a"}"#
            } else {
                ""
            };
            let studio = studio(&[(0.0, &format!(r#"{{"state":"{word}"{session}}}"#))]);
            assert_eq!(studio.status(1.0), want, "{word}");
        }
    }

    #[test]
    fn five_seconds_of_silence_are_unknown() {
        let studio = studio(&[(10.0, READY)]);
        assert_eq!(studio.status(14.9), Status::Ready);
        assert_eq!(studio.next_change(10.0), Some(15.0));
        assert_eq!(studio.status(15.0), Status::Unknown(Doubt::Silent));
        assert_eq!(studio.next_change(15.0), None);
    }

    #[test]
    fn the_end_of_the_stream_is_unknown_until_the_next_line() {
        let mut studio = studio(&[(0.0, READY)]);
        studio.hear(&Heard::End, 1.0);
        assert_eq!(studio.status(1.0), Status::Unknown(Doubt::Lost));
        studio.hear(&Heard::Line(READY.into()), 1.5);
        assert_eq!(studio.status(1.5), Status::Ready);
    }

    #[test]
    fn the_first_reason_for_a_doubt_stays() {
        let cases = [
            ([(5.1, Heard::End), (5.6, Heard::End)], Doubt::Silent),
            ([(4.9, Heard::Silence), (5.4, Heard::End)], Doubt::Silent),
            ([(1.0, Heard::End), (6.5, Heard::Silence)], Doubt::Lost),
            (
                [(1.0, Heard::Line("ready".into())), (1.1, Heard::End)],
                Doubt::Unreadable,
            ),
        ];
        for (events, want) in cases {
            let mut studio = studio(&[(0.0, READY)]);
            for (at, heard) in &events {
                studio.hear(heard, *at);
            }
            assert_eq!(studio.status(7.0), Status::Unknown(want), "{events:?}");
        }
    }

    /// A recorder that hangs leaves `control` with an old length.
    #[test]
    fn a_length_that_never_changes_stops_the_time() {
        let mut studio = Studio::default();
        for second in 0..60 {
            let line = Heard::Line(recording(83.0, -10.0));
            studio.hear(&line, f64::from(second));
        }
        assert_eq!(studio.elapsed(59.5), Some(88.0));
    }

    #[test]
    fn a_line_that_makes_no_sense_is_unknown_and_keeps_the_session() {
        let studio = studio(&[(0.0, &recording(83.0, -10.0)), (1.0, "ready")]);
        assert_eq!(studio.status(1.0), Status::Unknown(Doubt::Unreadable));
        assert_eq!(studio.elapsed(60.0), Some(83.0));
    }

    #[test]
    fn the_time_counts_while_recording_and_stops_when_the_stream_does() {
        let mut studio = studio(&[
            (0.0, &recording(83.0, -10.0)),
            (2.0, &recording(85.0, -10.0)),
        ]);
        assert_eq!(studio.elapsed(3.0), Some(86.0));
        studio.hear(&Heard::End, 3.0);
        assert_eq!(studio.elapsed(60.0), Some(85.0));
    }

    #[test]
    fn the_time_stands_still_in_a_session_that_is_not_recording() {
        let line = r#"{"state":"stopping","session":{"name":"a","seconds":83.4}}"#;
        assert_eq!(studio(&[(0.0, line)]).elapsed(2.0), Some(83.4));
        assert_eq!(studio(&[(0.0, READY)]).elapsed(2.0), None);
    }

    #[test]
    fn a_new_session_starts_its_time_and_forgets_a_clip() {
        let next = recording(0.5, -30.0).replace(r#""a""#, r#""b""#);
        let studio = studio(&[(0.0, &recording(83.0, 0.0)), (0.5, &next)]);

        assert_eq!(studio.elapsed(0.5), Some(0.5));
        let kick = &studio.history.tracks["kick"];
        assert!(kick.clips(true, 9.9), "the page still shows it");
        assert!(!kick.clips(true, 10.0));
        assert_eq!(kick.in_view(13.5), Some(-30.0));
    }

    #[test]
    fn a_silent_recording_changes_with_the_digits() {
        let studio = studio(&[(0.0, &recording(83.25, -90.0))]);
        assert_eq!(studio.next_change(0.0), Some(0.75));
    }
}
