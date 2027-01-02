use super::*;
use crate::catalog::Progress;

fn names(people: &[&str]) -> Vec<String> {
    people.iter().map(|name| (*name).to_string()).collect()
}

const KNOWN: [&str; 6] = ["ada", "bo", "cy", "di", "xan", "yve"];

fn room(here: &[&str]) -> Room {
    Room {
        here: names(here),
        known: names(&KNOWN),
    }
}

// Pairs as `recommender>recipient`, each a second after the one before, cut
// to the ones whose recipient is at the screen, as a source reads them.
fn told(room: &Room, pairs: &[&str]) -> Vec<Told> {
    pairs
        .iter()
        .enumerate()
        .map(|(second, pair)| {
            let (recommender, recipient) = pair.split_once('>').unwrap();
            Told {
                recommender: recommender.into(),
                recipient: recipient.into(),
                at: 1 + second as i64,
            }
        })
        .filter(|pair| room.has(&pair.recipient))
        .collect()
}

#[test]
fn a_room_shares_what_everyone_in_it_was_given() {
    let rooms: [&[&str]; 5] = [
        &["ada"],
        &["bo"],
        &["ada", "bo"],
        &["bo", "cy"],
        &["ada", "bo", "cy"],
    ];
    let cases: [(&[&str], [bool; 5]); 6] = [
        (&["ada>bo"], [false, true, true, false, false]),
        (&["xan>ada", "yve>bo"], [true, true, true, false, false]),
        (&["xan>ada"], [true, false, false, false, false]),
        (&["ada>bo", "bo>cy"], [false, true, true, true, true]),
        (&["ada>di", "xan>bo"], [false, true, false, false, false]),
        (&[], [false; 5]),
    ];
    for (pairs, expected) in cases {
        let found = rooms.map(|here| {
            let room = room(here);
            shared(&room, &told(&room, pairs))
        });
        assert_eq!(found, expected, "{pairs:?}");
    }
}

#[test]
fn a_recommender_is_named_once_by_their_first_press_or_their_latest() {
    let room = room(&["ada", "bo"]);
    let told = told(&room, &["yve>ada", "xan>bo", "yve>bo"]);
    assert_eq!(recommenders(&told, true), ["yve", "xan"]);
    assert_eq!(recommenders(&told, false), ["yve", "xan"]);
    assert_eq!(recommenders(&told[..2], false), ["xan", "yve"]);
}

#[test]
fn two_people_of_one_press_stand_by_name() {
    let press = |recommender: &str| Told {
        recommender: recommender.into(),
        recipient: "ada".into(),
        at: 5,
    };
    let told = [press("yve"), press("xan")];
    assert_eq!(recommenders(&told, true), ["xan", "yve"]);
    assert_eq!(recommenders(&told, false), ["xan", "yve"]);
}

fn series(shares: &[f32]) -> SeriesReach {
    SeriesReach {
        people: vec![(
            "ada".into(),
            (1..)
                .zip(shares)
                .map(|(episode, share)| ((1, episode), *share))
                .collect(),
        )],
        held: [(1, 1), (1, 2)].into(),
    }
}

#[test]
fn a_series_is_over_after_one_episode_and_watched_after_all() {
    let cases: [(&[f32], bool, Got); 4] = [
        (&[0.5], false, Got::Share(0.25)),
        (&[1.0], true, Got::Share(0.5)),
        (&[1.0, 1.0], true, Got::Finished),
        (&[0.0], false, Got::Nothing),
    ];
    for (shares, over, got) in cases {
        let reach = series(shares);
        assert_eq!(series_over(Some(&reach), "ada"), over, "{shares:?}");
        assert_eq!(Got::series(Some(&reach), "ada"), got, "{shares:?}");
    }
    assert!(!series_over(Some(&series(&[1.0])), "bo"));
    assert!(!series_over(None, "ada"));
    assert_eq!(Got::series(None, "ada"), Got::Nothing);
}

#[test]
fn a_film_says_how_far_a_person_got() {
    let play = |position: i64, finished: bool| Progress {
        position,
        duration: 100,
        finished,
        ..Progress::default()
    };
    let cases = [
        (play(68, false), Got::Share(0.68)),
        (play(97, true), Got::Finished),
        (play(0, false), Got::Nothing),
    ];
    for (play, expected) in cases {
        let position = play.position;
        let reach = Reach {
            people: vec![("ada".into(), play.played().fraction())],
            finishes: crate::catalog::progress::finish::finish(&[&play])
                .map(|finish| ("ada".to_string(), finish))
                .into_iter()
                .collect(),
        };
        assert_eq!(Got::film(Some(&reach), "ada"), expected, "{position}");
        assert_eq!(Got::film(Some(&reach), "bo"), Got::Nothing);
    }
    assert_eq!(Got::film(None, "ada"), Got::Nothing);
}

fn recommend(name: &str, from: &[&str], to: &[&str]) -> Press {
    Press {
        name: name.into(),
        work: ("test/films".into(), "movie:tmdb:1".into()),
        message: progress::Press {
            act: Act::Recommend {
                kind: Kind::Movie,
                from: names(from),
                to: names(to),
                aliases: BTreeMap::new(),
            },
            player: "den".into(),
            at: 1,
        },
    }
}

fn withdraw(name: &str, rows: Vec<Pair>) -> Press {
    let mut press = recommend(name, &[], &[]);
    press.message.act = Act::Withdraw { rows };
    press
}

fn people(answer: &Recommendations) -> Vec<&str> {
    answer
        .to
        .iter()
        .map(|given| given.person.as_str())
        .collect()
}

#[test]
fn a_held_press_shows_on_the_page_of_its_title_alone() {
    let room = room(&["ada"]);
    let held = [recommend("one", &["ada"], &["cy", "bo", "ada", "gone"])];
    let page =
        |library: &str, id: &str| over(Recommendations::default(), &held, library, id, &room);
    assert_eq!(people(&page("test/films", "movie:tmdb:1")), ["bo", "cy"]);
    assert_eq!(page("test/films", "movie:tmdb:2").to, []);
    assert_eq!(page("test/other", "movie:tmdb:1").to, []);
}

#[test]
fn a_held_withdraw_takes_back_a_row_of_the_store_and_one_of_a_held_press() {
    let room = room(&["ada", "bo"]);
    let stored = Pair {
        recommendation: "old".into(),
        recommender: "ada".into(),
        recipient: "cy".into(),
    };
    let one = recommend("one", &["bo"], &["cy", "di"]);
    let mut rows = one.message.pairs(&one.name);
    let di = rows.pop().unwrap();
    let answer = Recommendations {
        by: names(&["xan"]),
        to: given([stored.clone()]),
    };
    let page = |held: &[Press]| over(answer.clone(), held, "test/films", "movie:tmdb:1", &room);

    assert_eq!(people(&page(std::slice::from_ref(&one))), ["cy", "di"]);
    // The withdraw comes first here, as after a restart of the reader.
    let taken = page(&[withdraw("two", vec![di, stored]), one]);
    assert_eq!(people(&taken), ["cy"]);
    assert_eq!(taken.to[0].pairs, rows);
    assert_eq!(taken.by, ["xan"]);
}
