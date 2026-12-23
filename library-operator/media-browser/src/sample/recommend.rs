// The invented recommendations. The people come from the browser's own list,
// so a run with `--people` and `--audience` draws every state of the strip,
// the line on a title's page, the mark, and the picker, and a run that knows
// nobody draws none. The sample keeps no press, so a press changes nothing.

use super::{FEATURES, SERIALS_LIBRARY, movie, serial_slot, trailing};
use crate::catalog::{Given, Got, Pair, Recommendations, Room, Slot};

// The titles of the strip, newest first: the film or the serial by its
// number, and how many people recommended it. The last one takes everybody
// who is away, so a long enough list draws the count of the ones that do not
// fit.
const STRIP: [(Title, usize); 6] = [
    (Title::Film(5), 1),
    (Title::Serial(3), 1),
    (Title::Film(9), 2),
    (Title::Film(14), 3),
    (Title::Film(21), 5),
    (Title::Film(26), usize::MAX),
];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Title {
    Film(i64),
    Serial(i64),
}

impl Title {
    fn slot(self) -> Slot {
        match self {
            Self::Film(number) => Slot::of(FEATURES, "movies", movie(number)),
            Self::Serial(number) => serial_slot(SERIALS_LIBRARY, number),
        }
    }

    fn of(id: &str) -> Self {
        match id.starts_with("series:") {
            true => Self::Serial(trailing(id)),
            false => Self::Film(trailing(id)),
        }
    }
}

// The people who recommend to this room: everyone who is away. Where nobody
// is, the first person of a room of two or more recommends to the others.
fn sources(room: &Room) -> Vec<String> {
    let absent = room.absent();
    match (absent.is_empty(), room.here.len()) {
        (_, 0) | (true, 1) => Vec::new(),
        (true, _) => room.here[..1].to_vec(),
        _ => absent,
    }
}

fn taken(mut people: Vec<String>, count: usize) -> Vec<String> {
    people.truncate(count);
    people
}

/// The strip for this room, each title with its recommenders.
pub fn strip(room: &Room) -> Vec<Slot> {
    let people = sources(room);
    if people.is_empty() {
        return Vec::new();
    }
    STRIP
        .iter()
        .map(|(title, count)| Slot {
            recommenders: taken(people.clone(), *count),
            ..title.slot()
        })
        .collect()
}

/// One title's page. The titles of the strip have the same recommenders,
/// the first to recommend first. The room recommended the first film to one
/// person who is away, the first serial to two, and the second film to all.
pub fn page(id: &str, room: &Room) -> Recommendations {
    let title = Title::of(id);
    let by = STRIP
        .iter()
        .find(|(held, _)| *held == title)
        .map(|(_, count)| taken(sources(room), *count))
        .unwrap_or_default()
        .into_iter()
        .rev()
        .collect();
    let count = match title {
        Title::Film(1) => 1,
        Title::Film(2) => usize::MAX,
        Title::Serial(1) => 2,
        _ => 0,
    };
    let to = taken(room.absent(), count)
        .into_iter()
        .map(|person| Given {
            pairs: room
                .here
                .iter()
                .map(|recommender| Pair {
                    recommendation: "recommend-sample".into(),
                    recommender: recommender.clone(),
                    recipient: person.clone(),
                })
                .collect(),
            person,
        })
        .filter(|given| !given.pairs.is_empty())
        .collect();
    Recommendations { by, to }
}

/// How far these people got in any title: the first finished it, the second
/// is part way, and the others have no play of it.
pub fn got(people: &[String]) -> Vec<(String, Got)> {
    people
        .iter()
        .enumerate()
        .map(|(index, person)| {
            let got = match index {
                0 => Got::Finished,
                1 => Got::Share(0.68),
                _ => Got::Nothing,
            };
            (person.clone(), got)
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn names(people: &[&str]) -> Vec<String> {
        people.iter().map(|name| (*name).to_string()).collect()
    }

    fn room(here: &[&str], known: &[&str]) -> Room {
        Room {
            here: names(here),
            known: names(known),
        }
    }

    const HOUSE: [&str; 8] = ["ada", "bo", "cy", "di", "ed", "flo", "gus", "hal"];

    #[test]
    fn the_strip_has_one_recommender_and_more_than_fit() {
        let counts: Vec<usize> = strip(&room(&["ada"], &HOUSE))
            .iter()
            .map(|slot| slot.recommenders.len())
            .collect();
        assert_eq!(counts, [1, 1, 2, 3, 5, 7]);
    }

    #[test]
    fn a_room_with_nobody_away_still_has_a_strip_and_one_person_alone_has_none() {
        let both = strip(&room(&["ada", "bo"], &["ada", "bo"]));
        assert_eq!(both[0].recommenders, ["ada"]);
        assert!(strip(&room(&["ada"], &["ada"])).is_empty());
        assert!(strip(&room(&[], &HOUSE)).is_empty());
    }

    #[test]
    fn a_page_names_the_people_of_the_strip_and_the_ones_the_room_told() {
        let room = room(&["ada"], &HOUSE);
        let page = |id: &str| super::page(id, &room);
        assert_eq!(page("movie:sample:0009").by, ["cy", "bo"]);
        assert_eq!(page("series:sample:03").by, ["bo"]);
        assert_eq!(page("movie:sample:0001").to[0].person, "bo");
        assert_eq!(page("series:sample:01").to.len(), 2);
        assert_eq!(page("movie:sample:0002").to.len(), 7);
        assert_eq!(page("movie:sample:0100"), Recommendations::default());
    }

    #[test]
    fn the_people_who_are_away_got_to_each_state() {
        let got: Vec<Got> = got(&names(&["bo", "cy", "di"]))
            .into_iter()
            .map(|(_, got)| got)
            .collect();
        assert_eq!(got, [Got::Finished, Got::Share(0.68), Got::Nothing]);
    }
}
