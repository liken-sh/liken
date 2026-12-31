use super::*;
use crate::facts::Level;
use crate::inputs::InputTrack;
use crate::take::ears::Ears;
use crate::time::Time;

#[test]
fn an_input_that_is_away_for_a_while_can_be_the_take() {
    let level = |name: &str, peak| Level {
        name: name.to_owned(),
        peak,
    };
    let (mut heard, ears) = (Tally::default(), Ears::default());
    for _ in 0..30 {
        let both = [level("guitar", -6.0), level("bass", -40.0)];
        heard.hear(&ears, &both, Span::millis(100), 0);
    }
    for _ in 0..50 {
        heard.hear(&ears, &[level("bass", -40.0)], Span::millis(100), 0);
    }
    let (take, _) = who_played(&[row("guitar"), row("bass")], &heard);
    assert_eq!(take, ["guitar"]);
}

/// The inputs of the room. The overheads are one row.
const TRACKS: [(&str, &[&str]); 5] = [
    ("guitar", &["guitar"]),
    ("bass", &["bass"]),
    ("overhead", &["overhead-left", "overhead-right"]),
    ("vocal", &["vocal"]),
    ("phone", &["phone"]),
];

fn row(name: &str) -> InputRow {
    let (_, tracks) = TRACKS.iter().find(|(known, _)| *known == name).unwrap();
    let track = |name: &&str| InputTrack {
        name: (*name).to_owned(),
        ..InputTrack::default()
    };
    InputRow {
        name: name.to_owned(),
        tracks: tracks.iter().map(track).collect(),
        backing: name == "phone",
        ..InputRow::default()
    }
}

/// Some seconds in which these tracks have this level, and the others are quiet.
type Sound = (f64, &'static [(&'static str, f64)]);

fn line((_, peaks): Sound) -> Vec<Level> {
    let tracks = TRACKS.iter().flat_map(|(_, tracks)| *tracks);
    let peak = |name| peaks.iter().find(|(known, _)| *known == name);
    tracks
        .map(|name| Level {
            name: (*name).to_owned(),
            peak: peak(*name).map_or(-70.0, |(_, peak)| *peak),
        })
        .collect()
}

/// How often the levels come.
const STEP: Span = Span::millis(50);

fn lines(sound: Sound) -> impl Iterator<Item = Vec<Level>> {
    let count = (0..).take_while(move |count| f64::from(*count) * 0.05 < sound.0 - 0.01);
    count.map(move |_| line(sound))
}

/// A take in a room: how the room sounds while the layers play and nobody records, and what the
/// take sounds like. `notes` has the pitch of each track, and `layers` of each layer.
#[derive(Default)]
struct Case {
    song: &'static [Sound],
    take: &'static [Sound],
    notes: &'static [(&'static str, f64)],
    layers: &'static [f64],
}

impl Case {
    fn who(&self) -> (String, String) {
        let (mut ears, mut heard, mut now) = (Ears::default(), Tally::default(), 0);
        let quiet: &[Sound] = &[(5.0, &[])];
        for (sounds, song_plays) in [(quiet, false), (self.song, true)] {
            for line in sounds.iter().flat_map(|sound| lines(*sound)) {
                now += 50_000_000;
                ears.hear(Time::from_nanoseconds(now), &line, song_plays);
            }
        }
        for line in self.take.iter().flat_map(|sound| lines(*sound)) {
            heard.hear(&ears, &line, STEP, 0);
            for (track, hertz) in self.notes {
                heard.hear_note(track, *hertz, self.layers);
            }
        }
        let rows = TRACKS.map(|(name, _)| row(name));
        let (take, also) = who_played(&rows, &heard);
        (take.join(" "), also.join(" "))
    }
}

fn take(take: &'static [Sound]) -> Case {
    Case {
        take,
        ..Case::default()
    }
}

#[test]
fn who_played_in_a_take() {
    for (name, case, want, also) in [
        ("nobody", take(&[(5.0, &[])]), "", ""),
        (
            "one input",
            take(&[(5.0, &[("guitar", -20.0)])]),
            "guitar",
            "",
        ),
        (
            "two at once, the louder one first",
            take(&[(5.0, &[("guitar", -20.0), ("vocal", -14.0)])]),
            "vocal guitar",
            "",
        ),
        (
            "a guitar that the vocal microphone hears",
            take(&[(5.0, &[("guitar", -14.0), ("vocal", -34.0)])]),
            "guitar",
            "",
        ),
        (
            "a voice that is a little below the guitar",
            take(&[(5.0, &[("guitar", -14.0), ("vocal", -25.0)])]),
            "guitar vocal",
            "",
        ),
        (
            "one loud moment of the guitar in the vocal microphone",
            take(&[
                (5.0, &[("guitar", -20.0), ("vocal", -42.0)]),
                (1.0, &[("guitar", -6.0), ("vocal", -28.0)]),
                (5.0, &[("guitar", -20.0), ("vocal", -42.0)]),
            ]),
            "guitar",
            "",
        ),
        (
            "somebody who sings in the last part of a long take",
            take(&[
                (70.0, &[("guitar", -16.0), ("vocal", -40.0)]),
                (10.0, &[("guitar", -16.0), ("vocal", -22.0)]),
            ]),
            "guitar vocal",
            "",
        ),
        (
            "a few words in a long take",
            take(&[
                (70.0, &[("guitar", -16.0), ("vocal", -40.0)]),
                (4.0, &[("guitar", -16.0), ("vocal", -22.0)]),
            ]),
            "guitar",
            "vocal",
        ),
        (
            "a take with long pauses",
            take(&[(4.0, &[("guitar", -16.0), ("vocal", -22.0)]), (60.0, &[])]),
            "guitar vocal",
            "",
        ),
        (
            "a backing track is louder than everybody, and never a layer",
            take(&[(5.0, &[("phone", -3.0), ("guitar", -20.0), ("vocal", -24.0)])]),
            "guitar vocal",
            "",
        ),
        (
            "only a backing track",
            take(&[(5.0, &[("phone", -3.0)])]),
            "",
            "",
        ),
        (
            "a quiet input",
            take(&[(5.0, &[("bass", -50.0)])]),
            "bass",
            "",
        ),
        (
            "a short knock beside a long take",
            take(&[(0.2, &[("vocal", -10.0)]), (5.0, &[("bass", -20.0)])]),
            "bass",
            "",
        ),
        (
            "a pair",
            take(&[(5.0, &[("overhead-left", -20.0), ("overhead-right", -30.0)])]),
            "overhead",
            "",
        ),
        (
            "loudspeakers in a microphone that stands open",
            Case {
                song: &[(5.0, &[("vocal", -30.0)])],
                ..take(&[(5.0, &[("vocal", -30.0), ("bass", -28.0)])])
            },
            "bass",
            "vocal",
        ),
        (
            "loudspeakers louder than the player, with the notes of a layer",
            Case {
                notes: &[("vocal", 440.0), ("bass", 82.5)],
                layers: &[220.0],
                ..take(&[(5.0, &[("vocal", -20.0), ("bass", -30.0)])])
            },
            "bass",
            "",
        ),
        (
            "somebody doubles a layer note for note",
            Case {
                notes: &[("guitar", 440.0)],
                layers: &[440.0],
                ..take(&[(5.0, &[("guitar", -20.0)])])
            },
            "guitar",
            "",
        ),
    ] {
        assert_eq!(case.who(), (want.to_owned(), also.to_owned()), "{name}");
    }
}

#[test]
fn somebody_who_practises_does_not_make_the_room_loud() {
    let mut ears = Ears::default();
    for (second, peak) in (0..30).zip([-66.0, -20.0, -18.0, -22.0].into_iter().cycle()) {
        let guitar = Level {
            name: "guitar".into(),
            peak,
        };
        ears.hear(
            Time::from_nanoseconds(second * 1_000_000_000),
            &[guitar],
            false,
        );
    }
    assert_eq!((ears.quiet("guitar"), ears.quiet("vocal")), (-66.0, -60.0));
}
