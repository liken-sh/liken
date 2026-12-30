//! The line under the row of a backing track: the parts of the song, each
//! with the key that takes it out and brings it back. It has its place also
//! while the song is silent.
use iced_winit::core::{Rectangle, Size};

use super::{
    Canvas, Sheet,
    grid::{Grid, Strip},
    lane::Lane,
    pen::{self, Side::*},
};
use crate::{
    contract::{Line, PlayAlongPart, PlayAlongState},
    look::{self, amber, mix, muted},
    studio::Studio,
    words::{Sentence, Tone},
};

#[derive(Debug, Clone, PartialEq)]
pub struct Parts {
    place: Strip,
    /// Why nobody hears the song, or not as usual.
    says: Option<Sentence>,
    parts: Vec<PlayAlongPart>,
    /// No key does anything: people hear the whole song as it comes in, or the clock
    /// of the room runs and has the keys.
    rests: bool,
}

/// The time until a song is heard that comes in already.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Wait {
    /// In how many seconds the song is heard, or less than 0 when it is late.
    left: f64,
    whole: f64,
}

/// A song can be this late, in seconds, before the words are less exact.
const LATE: f64 = 1.;

impl Wait {
    /// Nobody knows it with an older `control`, or with one that began to run
    /// after the song did.
    pub fn of(studio: &Studio, now: f64) -> Option<Self> {
        let backing = studio.line().play_along.as_ref()?;
        let due = studio.heard_from()?;
        Some(Self {
            left: due - now,
            whole: backing.delay?.max(1.),
        })
    }

    /// The part of the wait that is over, from 0 to 1.
    pub fn over(&self) -> f32 {
        (1. - self.left / self.whole).clamp(0., 1.) as f32
    }

    fn words(&self) -> String {
        if self.left <= -LATE {
            return "you'll hear it soon".into();
        }
        format!("{WAITS} {}", self.left.ceil().max(1.))
    }
}

/// The words before the number of seconds.
const WAITS: &str = "you'll hear it in";

impl Parts {
    pub fn of(line: &Line, grid: &Grid, wait: Option<Wait>) -> Option<Self> {
        let place = grid.strip?;
        let backing = line.play_along.as_ref();
        let says = backing.and_then(|backing| says(backing, wait));
        // Nobody can choose a part of a song that isn't split, so its place
        // has the reason.
        let parts = backing.filter(|backing| backing.state != PlayAlongState::Failed);
        Some(Self {
            place,
            says,
            parts: parts
                .map(|backing| backing.parts.clone())
                .unwrap_or_default(),
            rests: backing
                .is_some_and(|backing| backing.rests || backing.state == PlayAlongState::Direct),
        })
    }
}

/// What a player has to know about the song. A song that plays as usual and
/// one that is silent need no words, and the row of a direct one has its word.
fn says(backing: &crate::contract::PlayAlong, wait: Option<Wait>) -> Option<Sentence> {
    let quiet = |text: String| Sentence {
        text,
        tone: Tone::Quiet,
    };
    match backing.state {
        PlayAlongState::Loading => Some(quiet("not ready for a song yet".into())),
        PlayAlongState::Starting => Some(quiet(match (wait, backing.delay) {
            (Some(wait), _) => wait.words(),
            (None, Some(delay)) => format!("heard after {} s", delay.max(1.).ceil()),
            (None, None) => "heard in a few seconds".into(),
        })),
        PlayAlongState::Late => Some(quiet("catching up".into())),
        PlayAlongState::Failed => Some(Sentence {
            text: backing.message.clone().unwrap_or_else(|| {
                "Can't play the song. Check the Recorder's PlayAlongReady condition".into()
            }),
            tone: Tone::Warning,
        }),
        PlayAlongState::Silent
        | PlayAlongState::Playing
        | PlayAlongState::Direct
        | PlayAlongState::Other => None,
    }
}

/// The usual distance between two parts.
const STEP: f32 = 232.;

/// The size of a name when there are many parts.
const SMALLEST: f32 = 16.;

/// The width of a key, and of a key with the space after it, for a name of
/// this size.
fn cap(size: f32) -> (f32, f32) {
    (1.16 * size, 1.58 * size)
}

/// The size of the parts in this room, the distance between them, and their
/// names. A name loses its middle only when the smallest size is too large.
fn spread(parts: &[PlayAlongPart], usual: f32, room: f32) -> (f32, f32, Vec<String>) {
    let names = || parts.iter().map(|part| part.name.clone());
    let widest = |size: f32| {
        let widths = names().map(|name| pen::width(&name, size));
        cap(size).1 + widths.fold(0., f32::max)
    };
    let mut size = usual;
    loop {
        let widest = widest(size);
        let gaps = parts.len().saturating_sub(1).max(1) as f32;
        let step = ((room - widest) / gaps).min(STEP);
        if step >= widest + size / 2. || parts.len() < 2 && widest <= room {
            return (size, step, names().collect());
        }
        if size <= SMALLEST {
            break;
        }
        size = (size - 2.).max(SMALLEST);
    }
    let step = room / parts.len().max(1) as f32;
    let room = (step - cap(size).1 - size / 2.).max(0.);
    let short = names().map(|name| pen::cut(&name, size, room));
    (size, step, short.collect())
}

impl Sheet<'_> {
    /// Takes the lines of the time axis away behind a text.
    fn clear(&self, f: &mut Canvas, place: &Strip, x: f32, width: f32) {
        let (top, height) = (place.top + 2., place.height - 4.);
        self.rect(f, x - 4., top, width + 8., height, self.ground);
    }

    /// How much of the wait for the song is over, as a bar after its words. It
    /// begins after the widest number, so it stays where it is.
    pub fn waited(&self, f: &mut Canvas) {
        let (Some(Parts { place, .. }), Some(part)) = (&self.p.fixed.parts, self.p.waited) else {
            return;
        };
        let lane = Lane::of(&self.layout, &self.p.fixed.grid, place.column, self.p.now);
        let words = pen::width(&format!("{WAITS} 00"), place.text);
        let left = lane.left + words + 0.6 * place.text;
        let width = lane.number - left;
        let high = 0.14 * place.text;
        let y = place.top + place.height / 2. + 0.1 * place.text;
        let color = |strength| mix(muted(), self.ground, strength);
        self.rect(f, left, y, width, high, color(0.25));
        self.rect(f, left, y, width * part, high, color(0.75));
    }

    pub fn parts(&self, f: &mut Canvas) {
        let fixed = &self.p.fixed;
        let Some(line) = &fixed.parts else {
            return;
        };
        let Parts {
            place, says, parts, ..
        } = line;
        let lane = Lane::of(&self.layout, &fixed.grid, place.column, self.p.now);
        let usual = place.text;
        let base = |size: f32| place.top + place.height / 2. + 0.39 * size;
        if let Some(says) = says {
            let (end, color) = match says.tone {
                Tone::Warning => (lane.to, amber()),
                _ => (lane.number, muted()),
            };
            let room = Size::new(end - lane.left, look::leading(usual) + 0.1);
            let size = pen::fit(&says.text, &[usual, 0.8 * usual], room);
            let text = pen::start(&says.text, size, room);
            self.clear(f, place, lane.left, pen::width(&text, size));
            self.text(f, (lane.left, base(usual)), text, size, color, Left);
        }
        let (size, step, names) = spread(parts, usual, lane.to - lane.from);
        let base = base(size);
        let u = self.layout.unit;
        for (i, (part, name)) in parts.iter().zip(names).enumerate() {
            let x = lane.from + i as f32 * step;
            let (ink, edge) = match part.out || line.rests {
                true => (look::OUT, look::OUT),
                false => (look::text(), muted()),
            };
            let (wide, after) = cap(size);
            let key = Rectangle {
                x: x * u,
                y: (base - 0.82 * size) * u,
                width: wide * u,
                height: 1.07 * size * u,
            };
            // The name stays in its place without the key.
            if !part.key.is_empty() && !line.rests {
                self.cap(f, key, (5., 1.8), edge, self.ground);
                let letter = (x + wide / 2., base);
                self.text(f, letter, &part.key, 0.74 * size, ink, Center);
            }
            let width = pen::width(&name, size);
            self.clear(f, place, x + after, width);
            self.text(f, (x + after, base), name, size, ink, Left);
            if part.out {
                self.rect(f, x + after, base - 0.32 * size, width, 2., ink);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{
        super::{Layout, grid},
        *,
    };
    use crate::contract::PlayAlong;

    #[test]
    fn only_a_song_that_is_not_heard_as_usual_has_words() {
        for (state, delay, want) in [
            (
                PlayAlongState::Loading,
                None,
                Some("not ready for a song yet"),
            ),
            (PlayAlongState::Silent, Some(6.5), None),
            (PlayAlongState::Starting, Some(6.5), Some("heard after 7 s")),
            (PlayAlongState::Starting, Some(0.), Some("heard after 1 s")),
            (
                PlayAlongState::Starting,
                None,
                Some("heard in a few seconds"),
            ),
            (PlayAlongState::Playing, Some(6.5), None),
            (PlayAlongState::Late, Some(12.), Some("catching up")),
            (PlayAlongState::Direct, None, None),
            (PlayAlongState::Other, None, None),
        ] {
            let backing = PlayAlong {
                state,
                delay,
                message: Some("No".into()),
                ..PlayAlong::default()
            };
            let got = says(&backing, None);
            let tone = got.as_ref().map(|says| says.tone);
            assert_eq!(tone, want.map(|_| Tone::Quiet), "{state:?}");
            assert_eq!(got.map(|says| says.text).as_deref(), want, "{state:?}");
        }
    }

    #[test]
    fn the_seconds_until_a_song_is_heard_go_down_to_one() {
        let backing = PlayAlong {
            state: PlayAlongState::Starting,
            delay: Some(8.),
            ..PlayAlong::default()
        };
        for (left, words, over) in [
            (8., "you'll hear it in 8", 0.),
            (6.1, "you'll hear it in 7", 0.2375),
            (6., "you'll hear it in 6", 0.25),
            (0.4, "you'll hear it in 1", 0.95),
            (-0.4, "you'll hear it in 1", 1.),
            (-1., "you'll hear it soon", 1.),
        ] {
            let wait = Wait { left, whole: 8. };
            assert_eq!(says(&backing, Some(wait)).unwrap().text, words);
            assert!((wait.over() - over).abs() < 1e-4, "{left}");
        }
    }

    #[test]
    fn a_failure_has_its_message_or_says_where_the_reason_is() {
        let says = |message: Option<&str>| {
            let backing = PlayAlong {
                state: PlayAlongState::Failed,
                message: message.map(Into::into),
                ..PlayAlong::default()
            };
            says(&backing, None).unwrap()
        };
        let model = says(Some("The model has no weights"));
        assert_eq!(model.text, "The model has no weights");
        assert_eq!(model.tone, Tone::Warning);
        assert!(says(None).text.contains("PlayAlongReady"));
    }

    fn named(names: &[&str]) -> Vec<PlayAlongPart> {
        let part = |name: &&str| PlayAlongPart {
            name: name.to_string(),
            ..PlayAlongPart::default()
        };
        names.iter().map(part).collect()
    }

    const SIX: [&str; 6] = ["vocals", "guitar", "drums", "bass", "piano", "other"];

    /// The labels and the traces of one column of rows and of two, and the size of
    /// the text under them.
    fn strips() -> [(f32, f32, f32); 2] {
        [4, 32].map(|inputs| {
            let grid = grid::lay(
                &(0..inputs)
                    .map(|i| grid::Item {
                        strip: i == 0,
                        ..grid::Item::of(grid::Kind::Sound(i))
                    })
                    .collect::<Vec<_>>(),
                1080. - grid::KEYS,
            );
            let layout = Layout::new(Size::new(1920., 1080.));
            let lane = Lane::of(&layout, &grid, 0, 0.);
            let text = grid.strip.unwrap().text;
            (lane.number - lane.left, lane.to - lane.from, text)
        })
    }

    /// The words have the room of the levels, and each part its own. A name loses
    /// its middle only when it has no room at the smallest size.
    #[test]
    fn the_words_and_the_parts_fit_beside_each_other() {
        liken_iced::font::load();
        let long = ["backing vocals", "electric guitar", "percussion"].repeat(4);
        let [(label, wide, usual), (low_label, narrow, low)] = strips();
        for (names, usual, room, is_usual, whole) in [
            (&SIX[..], usual, wide, true, true),
            (&SIX[..], low, narrow, false, true),
            (&SIX[..1], usual, wide, true, true),
            (&[], usual, wide, true, true),
            (&[SIX, SIX].concat()[..], usual, wide, false, true),
            (&long[..], low, narrow, false, false),
        ] {
            let parts = named(names);
            let (got, step, shown) = spread(&parts, usual, room);
            assert!((SMALLEST..=usual).contains(&got), "{got} for {names:?}");
            assert_eq!(got == usual, is_usual, "{got} for {names:?}");
            assert_eq!(shown == names, whole, "{shown:?} at {got}");
            assert!(whole || got == SMALLEST, "{names:?}");
            assert!(step <= STEP);
            assert_eq!(shown.len(), names.len());
            for (i, name) in shown.iter().enumerate() {
                let end = cap(got).1 + pen::width(name, got);
                let last = i + 1 == shown.len();
                assert!(last || end < step, "{name} in {names:?}");
                assert!(i as f32 * step + end <= room + 0.1, "{name} in {names:?}");
            }
        }
        for text in ["not ready for a song yet", "heard in a few seconds"] {
            assert!(pen::width(text, usual) < label, "{text}");
            assert!(pen::width(text, low) < low_label, "{text}");
        }
    }

    #[test]
    fn six_parts_are_as_far_apart_as_usual() {
        liken_iced::font::load();
        let [(_, room, usual), _] = strips();
        assert_eq!(spread(&named(&SIX), usual, room).1, STEP);
    }
}
