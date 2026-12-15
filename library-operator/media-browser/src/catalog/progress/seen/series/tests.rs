use super::*;
use crate::catalog::Resume;

const SHOWS: &str = "default/shows";
const OTHER: &str = "default/more-shows";

// One play of one episode of the show in the shows library, as the read
// splits it: the episode it names, the people on it, how far it reached of
// a 1,000-second episode, and when it was last recorded.
fn play(people: &[&str], at: Episode, position: i64, recorded: i64) -> Seen {
    play_in(SHOWS, people, at, position, recorded)
}

fn play_in(library: &str, people: &[&str], at: Episode, position: i64, recorded: i64) -> Seen {
    Seen {
        resume: Resume {
            library: library.to_string(),
            kind: SERIES.to_string(),
            id: "show".to_string(),
            progress: Progress {
                play: format!("play-{recorded}"),
                position,
                duration: 1_000,
                finished: position >= 950,
                recorded,
                season: at.0,
                episode: at.1,
                ..Progress::default()
            },
            ..Resume::default()
        },
        people: people.iter().map(|name| name.to_string()).collect(),
    }
}

// The episodes the catalog holds of the show in the shows library.
fn holding(episodes: &[Episode]) -> HeldEpisodes {
    HashMap::from([(show(SHOWS), episodes.iter().copied().collect())])
}

fn show(library: &str) -> Work {
    (library.to_string(), "show".to_string())
}

fn names(people: &[&str]) -> Vec<String> {
    people.iter().map(|name| name.to_string()).collect()
}

const THREE: [Episode; 3] = [(1, 1), (1, 2), (1, 3)];

// The share the poster draws for this audience, or nothing where the rule
// answers no reach of the show at all.
fn poster(seen: &[Seen], held: &HeldEpisodes, audience: &[&str]) -> Option<f32> {
    let audience = names(audience);
    series(seen, held, &audience)
        .get(&show(SHOWS))
        .and_then(|reach| reach.shared(&audience))
}

#[test]
fn each_episode_counts_the_furthest_play_after_the_latest_clear() {
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["first"], (1, 1), 200, 20),
        play(&["first"], (1, 2), 900, 10),
        play(&["first"], (1, 2), 0, 30),
        play(&["first"], (1, 2), 300, 40),
    ];

    let reach = &series(&seen, &holding(&THREE), &names(&["first"]))[&show(SHOWS)];

    assert_eq!(reach.people[0].1[&(1, 1)], 1.0);
    assert_eq!(reach.people[0].1[&(1, 2)], 0.3);
}

#[test]
fn the_poster_shares_the_least_across_the_room() {
    let seen = [
        play(&["first", "second"], (1, 1), 1_000, 10),
        play(&["first"], (1, 2), 1_000, 20),
        play(&["first"], (1, 3), 1_000, 30),
    ];

    assert_eq!(
        poster(&seen, &holding(&THREE), &["first", "second"]),
        Some(1.0 / 3.0)
    );
    assert_eq!(poster(&seen, &holding(&THREE), &["first"]), Some(1.0));
}

#[test]
fn a_person_with_no_counted_play_leaves_the_room_no_bar() {
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["second"], (1, 9), 1_000, 20),
    ];

    let audience = names(&["first", "second"]);
    let reach = &series(&seen, &holding(&THREE), &audience)[&show(SHOWS)];

    assert_eq!(reach.shared(&audience), None);
    assert_eq!(reach.names(), ["first"]);
}

#[test]
fn a_play_of_an_episode_the_catalog_does_not_hold_does_not_count() {
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["first"], (2, 1), 1_000, 20),
    ];

    assert_eq!(poster(&seen, &holding(&THREE), &["first"]), Some(1.0 / 3.0));
    assert!(series(&seen, &holding(&[(1, 2)]), &names(&["first"])).is_empty());
}

#[test]
fn specials_count_toward_neither_the_poster_nor_finishing() {
    let held = holding(&[(0, 1), (1, 1), (1, 2)]);
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["first"], (1, 2), 1_000, 20),
    ];

    let reach = &series(&seen, &held, &names(&["first"]))[&show(SHOWS)];

    assert_eq!(reach.shared(&names(&["first"])), Some(1.0));
    assert!(reach.finished("first"));
}

#[test]
fn a_covered_range_counts_the_specials_it_names() {
    let held = holding(&[(0, 1), (1, 1), (1, 2)]);
    let seen = [
        play(&["first"], (0, 1), 1_000, 10),
        play(&["first"], (1, 1), 500, 20),
    ];

    let reach = &series(&seen, &held, &names(&["first"]))[&show(SHOWS)];

    assert_eq!(
        reach.share_over(&names(&["first"]), |(_, episode)| episode == 1),
        Some(0.75)
    );
}

#[test]
fn a_series_in_two_libraries_reaches_each_apart() {
    let mut held = holding(&THREE);
    held.insert(show(OTHER), [(1, 1)].into_iter().collect());
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play_in(OTHER, &["first"], (1, 1), 500, 20),
    ];

    let reach = series(&seen, &held, &names(&["first"]));

    assert_eq!(
        reach[&show(SHOWS)].shared(&names(&["first"])),
        Some(1.0 / 3.0)
    );
    assert_eq!(reach[&show(OTHER)].shared(&names(&["first"])), Some(0.5));
}

#[test]
fn a_series_with_no_counted_episode_held_draws_no_bar_and_is_never_finished() {
    let held = holding(&[(0, 1)]);
    let seen = [play(&["first"], (0, 1), 1_000, 10)];

    let reach = &series(&seen, &held, &names(&["first"]))[&show(SHOWS)];

    assert_eq!(reach.shared(&names(&["first"])), None);
    assert!(!reach.finished("first"));
}

#[test]
fn a_share_of_0_draws_no_bar() {
    let seen = [play(&["first"], (0, 1), 1_000, 10)];

    assert_eq!(poster(&seen, &holding(&[(0, 1), (1, 1)]), &["first"]), None);
}

#[test]
fn a_play_past_the_end_counts_as_the_whole_episode() {
    let mut long = play(&["first"], (1, 1), 1_500, 10);
    long.resume.progress.finished = false;

    assert_eq!(poster(&[long], &holding(&[(1, 1)]), &["first"]), Some(1.0));
}

#[test]
fn a_rewatch_does_not_unfinish_a_series() {
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["first"], (1, 2), 1_000, 20),
        play(&["first"], (1, 1), 100, 30),
    ];

    let reach = &series(&seen, &holding(&[(1, 1), (1, 2)]), &names(&["first"]))[&show(SHOWS)];

    assert!(reach.finished("first"));
    assert!(!reach.finished("second"));
}

#[test]
fn a_series_for_nobody_reaches_the_plays_that_name_nobody() {
    let seen = [
        play(&[], (1, 1), 1_000, 10),
        play(&["first"], (1, 2), 1_000, 20),
    ];

    assert_eq!(poster(&seen, &holding(&THREE), &[]), Some(1.0 / 3.0));
}

#[test]
fn a_film_play_reaches_no_series() {
    let mut film = play(&["first"], (0, 0), 1_000, 10);
    film.resume.kind = "movie".to_string();

    assert!(series(&[film], &holding(&[(0, 0)]), &names(&["first"])).is_empty());
}

#[test]
fn the_series_the_plays_name_are_each_named_once() {
    let seen = [
        play(&["first"], (1, 1), 1_000, 10),
        play(&["first"], (1, 2), 1_000, 20),
        play_in(OTHER, &["first"], (1, 1), 500, 30),
    ];

    assert_eq!(
        named(&seen),
        [show(SHOWS), show(OTHER)].into_iter().collect()
    );
}
