//! The chords of a long song as people write them over a verse: the row that goes around, once,
//! for each stretch of the song.
//!
//! What it says is always the true sequence. An ellipsis stands for the chords that aren't written:
//! those without room at the end, and in any place those that nobody is sure of.
use crate::contract::{Chart, SongChord};

pub const MORE: &str = "…";

/// Chords that belong together, and the seconds from which to which they go.
#[derive(Debug, Clone, PartialEq)]
pub struct Stretch {
    pub from: f64,
    pub to: f64,
    /// Between two names, or before the first one, `MORE` stands for a place without a sure name.
    pub names: Vec<String>,
    /// More chords follow in it that `names` doesn't have.
    pub more: bool,
}

impl Stretch {
    /// The names of some chords, where an empty one isn't sure.
    fn of(from: f64, to: f64, chords: &[&str]) -> Self {
        let mut names: Vec<_> = chords
            .iter()
            .map(|name| if name.is_empty() { MORE } else { name }.to_string())
            .collect();
        names.dedup_by(|name, before| name == MORE && before == MORE);
        let mut stretch = Self {
            from,
            to,
            names,
            more: false,
        };
        stretch.end();
        stretch
    }

    /// The end has one sign, whatever isn't written there.
    fn end(&mut self) {
        while self.names.pop_if(|name| name == MORE).is_some() {
            self.more = true;
        }
    }
}

/// A chord that somebody pushes comes up to this much before its section, in seconds.
const EARLY: f64 = 0.3;

/// The longest row that goes around.
const LONGEST: usize = 32;

/// The stretches of a song. Each section begins one, and so does the place where another row
/// begins to go around.
pub fn stretches(chart: &Chart) -> Vec<Stretch> {
    let chords = &chart.chords;
    let Some((first, last)) = chords.first().zip(chords.last()) else {
        return Vec::new();
    };
    let places = chart.places.iter().map(|place| place.at);
    let inside = |at: &f64| *at > first.at + EARLY && *at < last.to - EARLY;
    let starts = std::iter::once(first.at).chain(places.filter(inside));
    let starts: Vec<f64> = starts.collect();
    let mut all = Vec::new();
    for (i, from) in starts.iter().enumerate() {
        let to = starts.get(i + 1).copied().unwrap_or(f64::INFINITY);
        // The chord that sounds when a section begins is its first one.
        let begins = |chord: &SongChord| chord.at < to - EARLY && chord.to > from + EARLY;
        let of_section: Vec<_> = chords.iter().filter(|chord| begins(chord)).collect();
        let names: Vec<_> = of_section.iter().map(|chord| chord.name.as_str()).collect();
        let mut at = 0;
        while at < names.len() {
            let (row, count) = next_row(&names[at..], at == 0, &all);
            let end = of_section.get(at + count).map_or(to, |next| next.at);
            let from = if at == 0 { *from } else { of_section[at].at };
            all.push(Stretch::of(from, end.min(last.to), &row));
            at += count;
        }
    }
    all
}

/// The first row, and how many chords it stands for when it goes around. Only a row at the start
/// of a section begins there in any case.
fn next_row<'a>(names: &[&'a str], is_start: bool, known: &[Stretch]) -> (Vec<&'a str>, usize) {
    let begins = |at: usize| repeats(&names[at..]).filter(|(row, _)| !is_turned(row, known));
    if let Some(found) = if is_start { repeats(names) } else { begins(0) } {
        return found;
    }
    // Everything up to the first row that goes around is a stretch of its own.
    let once = (1..names.len()).find(|at| begins(*at).is_some());
    let once = once.unwrap_or(names.len());
    (names[..once].to_vec(), once)
}

/// Whether the song had this row before with another chord as its first one. A chord that leads
/// back to the row would otherwise turn it: G Am F C for Am F C G.
fn is_turned(row: &[&str], known: &[Stretch]) -> bool {
    let turned = |by: usize| [&row[by..], &row[..by]].concat();
    let is_known = |row: &[&str]| known.iter().any(|stretch| stretch.names == row);
    !is_known(row) && (1..row.len()).any(|by| is_known(&turned(by)))
}

/// The row that goes around at least twice from the start and covers the most. A last round
/// that the section cuts off counts, and one that goes on in another way doesn't. A place
/// without a sure name ends it, because nobody knows whether the row goes on there.
fn repeats<'a>(names: &[&'a str]) -> Option<(Vec<&'a str>, usize)> {
    let sure = names.iter().take_while(|name| !name.is_empty()).count();
    let around = |row: usize| {
        let same = (row..sure).take_while(|at| names[*at] == names[at % row]);
        let mut all = row + same.count();
        if all < names.len() {
            all -= all % row;
        }
        (names[..row].to_vec(), all)
    };
    let rows = (2..=LONGEST.min(sure / 2)).map(around);
    let twice = rows.filter(|(row, covers)| *covers >= 2 * row.len());
    // The shortest one of those that cover the same.
    twice.rev().max_by_key(|(_, covers)| *covers)
}

/// The stretches as far as they have room. `room` is the width between two seconds, and `wide`
/// the width of some names with the ellipsis after them. A stretch without room for its first
/// name is a part of the one before it, and at the start of the song of the one after it. A
/// stretch with another row in it ends with an ellipsis.
pub fn fit(
    stretches: Vec<Stretch>,
    room: impl Fn(f64, f64) -> f32,
    wide: impl Fn(&[String], bool) -> f32,
) -> Vec<Stretch> {
    let has_room = |stretch: &Stretch| {
        let more = stretch.more || stretch.names.len() > 1;
        let first = &stretch.names[..stretch.names.len().min(1)];
        wide(first, more) <= room(stretch.from, stretch.to)
    };
    let mut fitting: Vec<Stretch> = Vec::new();
    for stretch in stretches {
        match fitting.last_mut() {
            Some(before) if !has_room(&stretch) || !has_room(before) => {
                before.to = stretch.to;
                before.more |= stretch.more || stretch.names != before.names;
            }
            _ => fitting.push(stretch),
        }
    }
    for stretch in &mut fitting {
        let room = room(stretch.from, stretch.to);
        while !stretch.names.is_empty() && wide(&stretch.names, stretch.more) > room {
            stretch.names.pop();
            stretch.more = true;
            stretch.end();
        }
    }
    fitting
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A song with a chord in each of these places, a second long, and sections at some of them.
    fn song(names: &str, sections: &[f64]) -> Chart {
        let chords: Vec<_> = names
            .split_whitespace()
            .enumerate()
            .map(|(i, name)| serde_json::json!({"at": i, "to": i + 1, "name": name.trim_matches('?')}))
            .collect();
        let places: Vec<_> = sections
            .iter()
            .map(|at| serde_json::json!({"at": at, "label": "A"}))
            .collect();
        serde_json::from_value(serde_json::json!({
            "from": 0, "to": 100, "position": 0, "place": 0, "places": places,
            "chords": chords, "sampleRate": 48000,
        }))
        .unwrap()
    }

    fn said(stretches: &[Stretch]) -> Vec<String> {
        let one = |stretch: &Stretch| {
            let more = if stretch.more { " …" } else { "" };
            format!("{} {}{more}", stretch.from, stretch.names.join(" ")).replace("  ", " ")
        };
        stretches.iter().map(one).collect()
    }

    #[test]
    fn a_section_has_the_row_that_goes_around_in_it() {
        for (name, names, sections, want) in [
            (
                "a loop",
                "Am F C G Am F C G Am F C G",
                &[][..],
                &["0 Am F C G"][..],
            ),
            (
                "the last round is cut off",
                "Am F C G Am F C G Am F",
                &[],
                &["0 Am F C G"],
            ),
            (
                "a row in a row",
                "Am F Am F C Am F Am F C",
                &[],
                &["0 Am F Am F C"],
            ),
            (
                "another row",
                "Am F Am F Am F C G C G",
                &[],
                &["0 Am F", "6 C G"],
            ),
            (
                "another ending",
                "Am F C G Am F C G Am F Dm E",
                &[],
                &["0 Am F C G", "8 Am F Dm E"],
            ),
            ("a beginning", "E D Am F Am F", &[], &["0 E D", "2 Am F"]),
            ("nothing goes around", "Am F C G", &[], &["0 Am F C G"]),
            ("one chord", "Am", &[], &["0 Am"]),
            (
                "sections",
                "Am F Am F C G C G",
                &[0., 4., 8.],
                &["0 Am F", "4 C G"],
            ),
            (
                "the same row in two",
                "Am F Am F Am F Am F",
                &[4.],
                &["0 Am F", "4 Am F"],
            ),
            (
                "a section inside of a chord",
                "Am F Am F C G C G",
                &[3.5],
                &["0 Am F", "3.5 F", "4 C G"],
            ),
            (
                "a pushed chord",
                "Am F Am F C G C G",
                &[4.2],
                &["0 Am F", "4.2 C G"],
            ),
            (
                "a row that comes back",
                "Am F C G Am F C G D E G Am F C G Am F C G",
                &[],
                &["0 Am F C G", "8 D E G", "11 Am F C G"],
            ),
            (
                "a section that turns the row",
                "Am F Am F F Am F Am",
                &[4.],
                &["0 Am F", "4 F Am"],
            ),
            (
                "a place that isn't sure ends the row",
                "Am F C G Am F C G Am ? C G Am F C G",
                &[],
                &["0 Am F C G", "8 Am … C G Am F C G"],
            ),
            (
                "one in the first round",
                "Am ? C G Am F C G",
                &[],
                &["0 Am … C G Am F C G"],
            ),
            (
                "one in every round",
                "Am ? C G Am ? C G",
                &[],
                &["0 Am … C G Am … C G"],
            ),
            (
                "one before a row",
                "Am F Am F ? C G C G",
                &[],
                &["0 Am F", "4 …", "5 C G"],
            ),
            ("some after each other", "Am ? ? F", &[], &["0 Am … F"]),
            ("one at the start", "? Am F", &[], &["0 … Am F"]),
            ("one at the end", "Am F ? ?", &[], &["0 Am F …"]),
            (
                "a section without names",
                "Am F ? ?",
                &[2.],
                &["0 Am F", "2 …"],
            ),
            ("no chords", "", &[], &[]),
        ] {
            assert_eq!(said(&stretches(&song(names, sections))), want, "{name}");
        }
    }

    #[test]
    fn a_row_without_room_says_that_more_follows() {
        let wide = |names: &[String], more: bool| (names.len() + usize::from(more)) as f32;
        let shown = |names, sections: &[f64], each: f32| {
            let room = |from: f64, to: f64| (to - from) as f32 * each;
            said(&fit(stretches(&song(names, sections)), room, wide))
        };
        let once = "Am F C G E D";
        assert_eq!(shown(once, &[], 1.), ["0 Am F C G E D"]);
        assert_eq!(shown(once, &[], 0.67), ["0 Am F C …"]);
        assert_eq!(shown(once, &[], 0.1), ["0 …"], "not even one has room");
        let twice = "Am F Am F Am F D E";
        assert_eq!(shown(twice, &[], 1.), ["0 Am F", "6 D E"]);
        assert_eq!(shown(twice, &[], 0.5), ["0 Am F …"]);
        // A place that isn't sure and the end of the room have one sign together.
        assert_eq!(shown("Am F ? C G E", &[], 0.5), ["0 Am F …"]);
        // A short beginning takes what follows, and the same row stays the same.
        let sections = "C D Am F Am F Am F Am F";
        assert_eq!(shown(sections, &[2.], 0.9), ["0 C D …"]);
        let same = "Am F Am F Am F Am F Am F Am F";
        assert_eq!(shown(same, &[4.], 0.4), ["0 Am F"]);
    }
}
