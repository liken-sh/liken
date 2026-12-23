mod scale;

use super::*;
use crate::catalog::Slot;

// The invented library every ranking test builds in.
const LIBRARY: &str = "screening/features";

// One title of the fixture, with the aliases the catalog's aliases table
// would hold for it.
fn titled(
    builder: &mut Builder,
    word: &str,
    id: &str,
    title: &str,
    released: &str,
    aliases: &[&str],
) -> Place {
    let mut strings = vec![(Where::Title, title.to_string())];
    strings.extend(
        aliases
            .iter()
            .map(|alias| (Where::Alias, (*alias).to_string())),
    );
    builder.add(Item {
        slot: Slot {
            library: LIBRARY.into(),
            kind: word.into(),
            id: id.into(),
            title: title.into(),
            released: released.into(),
            ..Slot::default()
        },
        sort_key: title.to_lowercase(),
        kind: Kind::Title,
        strings,
    })
}

fn movie(builder: &mut Builder, id: &str, title: &str, released: &str, aliases: &[&str]) -> Place {
    titled(builder, "movies", id, title, released, aliases)
}

fn series(builder: &mut Builder, id: &str, title: &str, released: &str, aliases: &[&str]) -> Place {
    titled(builder, "series", id, title, released, aliases)
}

// The titles the hits carry, in the read's order.
fn titles(hits: &[Slot]) -> Vec<&str> {
    hits.iter().map(|hit| hit.title.as_str()).collect()
}

// The five items plan 39's proof names: a movie titled with the word, a
// movie that starts with it, a movie with it as a later word, a series
// with it as an alias, and a series whose episode's plot names it.
fn gullwing() -> Index {
    let mut builder = Builder::new();
    movie(
        &mut builder,
        "movie:1",
        "Gullwing",
        "1989",
        &["gullwing-1989"],
    );
    movie(&mut builder, "movie:2", "Gullwing Rising", "2005", &[]);
    movie(&mut builder, "movie:3", "The Gullwing", "2022", &[]);
    series(
        &mut builder,
        "series:1",
        "The Grey Coast",
        "1992",
        &["Gullwing"],
    );
    let nightly = series(&mut builder, "series:2", "Nightly", "1996", &[]);
    builder.episode(
        nightly,
        (1, 3),
        "The Long Fall",
        "A reporter follows Gullwing across the rooftops and files nothing.",
    );
    builder.finish()
}

#[test]
fn a_word_ranks_a_title_over_an_alias_over_a_plot() {
    let hits = gullwing().find("gullwing");
    assert_eq!(
        titles(&hits),
        [
            "Gullwing",
            "The Gullwing",
            "Gullwing Rising",
            "The Grey Coast",
            "Nightly",
        ]
    );
}

#[test]
fn every_word_of_a_query_must_match_the_same_item() {
    let hits = gullwing().find("gullwing 1989");
    assert_eq!(titles(&hits), ["Gullwing"]);
}

#[test]
fn a_query_of_nothing_answers_nothing() {
    let index = gullwing();
    assert!(index.find("").is_empty());
    assert!(index.find("   ").is_empty());
    assert!(index.find("zzz").is_empty());
}

#[test]
fn a_diacritic_folds_away_on_both_sides() {
    let mut builder = Builder::new();
    movie(&mut builder, "movie:4", "Brévelle", "2001", &[]);
    let index = builder.finish();
    assert_eq!(titles(&index.find("brevelle")), ["Brévelle"]);
    assert_eq!(titles(&index.find("BRÉVELLE")), ["Brévelle"]);
}

#[test]
fn a_title_is_found_with_its_apostrophe_or_without_it() {
    let mut builder = Builder::new();
    movie(
        &mut builder,
        "movie:7",
        "Don't Wake the Harbour",
        "1951",
        &[],
    );
    movie(
        &mut builder,
        "movie:8",
        "Don\u{2019}t Wake the Harbour",
        "1950",
        &[],
    );
    movie(&mut builder, "movie:9", "Donkey Dunes", "1949", &[]);
    let index = builder.finish();
    let found = |query| titles(&index.find(query)).join(" | ");
    let both = "Don't Wake the Harbour | Don\u{2019}t Wake the Harbour";
    assert_eq!(found("dont"), both);
    assert_eq!(found("don't"), both);
    assert_eq!(found("don\u{2019}t"), both);
    assert_eq!(found("dont wake the harbour"), both);
    assert_eq!(found("don't wake the harbour"), both);
}

// The films of one name, newest first in the row a tie puts them in: the
// name itself, then what starts with it, and then what holds it.
#[test]
fn the_title_a_person_typed_comes_first_and_then_the_ones_that_start_with_it() {
    let mut builder = Builder::new();
    let films = [
        ("The Lantern Road", "1950"),
        ("The Lantern Road Part II", "1954"),
        ("The Lantern Road Part III", "1957"),
        ("Beyond the Lantern Road", "1990"),
        ("Lanterns on the Road", "1995"),
    ];
    for (title, released) in films {
        movie(&mut builder, title, title, released, &[]);
    }
    let index = builder.finish();
    let ranked = [
        "The Lantern Road",
        "The Lantern Road Part III",
        "The Lantern Road Part II",
        "Lanterns on the Road",
        "Beyond the Lantern Road",
    ];
    for text in ["the lantern road", "The Lantern  Road!"] {
        assert_eq!(titles(&index.find(text)), ranked, "{text}");
    }
    assert_eq!(titles(&index.find("lantern road"))[..3], ranked[..3]);
    assert_eq!(titles(&index.find("a lantern road"))[..1], ranked[..1]);
}

// "the" is a word of the film's plot and not of its title, and the film is
// still the one the person named.
#[test]
fn a_title_typed_with_an_article_it_does_not_have_is_a_match_on_its_name() {
    let mut builder = Builder::new();
    let place = movie(&mut builder, "movie:1", "Undertow", "1950", &[]);
    builder.fold(place, Where::Plot, "A diver returns to the harbour.");
    let hits = builder.finish().find("the undertow");
    assert_eq!(titles(&hits), ["Undertow"]);
    assert!(!hits[0].aside);
}

// The article is in no text of the first two films. A title that has it is
// what the person typed, so it stands before one that is as good without.
#[test]
fn a_leading_article_is_not_needed_where_other_words_follow() {
    let mut builder = Builder::new();
    for (title, released) in [
        ("Undertow", "1999"),
        ("Undertow Bay", "1998"),
        ("The Undertow", "1950"),
        ("Theory of Tides", "1951"),
    ] {
        movie(&mut builder, title, title, released, &[]);
    }
    let index = builder.finish();
    let cases: [(&str, &[&str]); 5] = [
        (
            "the undertow",
            &["The Undertow", "Undertow", "Undertow Bay"],
        ),
        ("an undertow", &["Undertow", "The Undertow", "Undertow Bay"]),
        ("undertow", &["Undertow", "The Undertow", "Undertow Bay"]),
        ("the", &["Theory of Tides", "The Undertow"]),
        // Only the first word is left out.
        ("undertow the", &["The Undertow"]),
    ];
    for (text, found) in cases {
        assert_eq!(titles(&index.find(text)), found, "{text}");
    }
}

#[test]
fn a_title_spelled_as_typed_comes_before_one_that_only_folds_to_it() {
    let mut builder = Builder::new();
    let films = [
        ("Heron's Rest", "1999"),
        ("Herons Rest", "1950"),
        ("The Night of the Heron's Call", "1998"),
        ("The Night of the Herons", "1951"),
    ];
    for (title, released) in films {
        movie(&mut builder, title, title, released, &[]);
    }
    let index = builder.finish();
    let cases = [
        (
            "herons",
            [
                "Herons Rest",
                "Heron's Rest",
                "The Night of the Herons",
                "The Night of the Heron's Call",
            ],
        ),
        (
            "heron\u{2019}s",
            [
                "Heron's Rest",
                "Herons Rest",
                "The Night of the Heron's Call",
                "The Night of the Herons",
            ],
        ),
    ];
    for (text, ranked) in cases {
        assert_eq!(titles(&index.find(text)), ranked, "{text}");
    }
}

#[test]
fn a_title_with_an_apostrophe_on_each_side_of_a_word_is_found_typed_either_way() {
    let mut builder = Builder::new();
    let films = [
        ("Rock 'n' Roll Quay", "1957"),
        ("Rock'n'Roll Harbour", "1956"),
        ("Don't Wake the Harbour", "1951"),
        ("Don the Tinker", "1950"),
        ("L'Isola", "1949"),
    ];
    for (title, released) in films {
        movie(&mut builder, title, title, released, &[]);
    }
    let index = builder.finish();
    let cases: [(&str, &[&str]); 8] = [
        (
            "rock'n'roll",
            &["Rock'n'Roll Harbour", "Rock 'n' Roll Quay"],
        ),
        ("rock'n'roll quay", &["Rock 'n' Roll Quay"]),
        ("rock n roll quay", &["Rock 'n' Roll Quay"]),
        ("dont", &["Don't Wake the Harbour"]),
        ("don't", &["Don't Wake the Harbour"]),
        ("l'isola", &["L'Isola"]),
        ("lisola", &["L'Isola"]),
        ("isola", &["L'Isola"]),
    ];
    for (text, found) in cases {
        assert_eq!(titles(&index.find(text)), found, "{text}");
    }
}

// A title in a script with no spaces is one word of the index, and a text
// from the middle of it is found inside that word.
#[test]
fn a_title_with_no_spaces_is_found_from_its_middle() {
    let mut builder = Builder::new();
    movie(
        &mut builder,
        "movie:1",
        "\u{706f}\u{53f0}\u{5b88}\u{306e}\u{6b4c}",
        "1950",
        &[],
    );
    let index = builder.finish();
    for text in ["\u{5b88}\u{306e}", "\u{6b4c}", "\u{706f}\u{53f0}"] {
        assert_eq!(index.find(text).len(), 1, "{text}");
    }
}

#[test]
fn a_substring_inside_a_word_is_the_last_kind_of_match() {
    let mut builder = Builder::new();
    movie(&mut builder, "movie:5", "Wing of Salt", "2013", &[]);
    movie(&mut builder, "movie:6", "Gullwing", "1989", &[]);
    let index = builder.finish();
    assert_eq!(titles(&index.find("wing")), ["Wing of Salt", "Gullwing"]);
}

#[test]
fn a_person_answers_as_the_slot_their_page_opens_from() {
    let mut builder = Builder::new();
    builder.person(Person {
        library: LIBRARY.into(),
        path: ".contributors/A Player".into(),
        name: "A Player".into(),
        headshot: true,
    });
    builder.person(Person {
        library: LIBRARY.into(),
        path: ".contributors/A Player Unseen".into(),
        name: "A Player Unseen".into(),
        headshot: false,
    });
    let hits = builder.finish().find("player");
    assert_eq!(hits.len(), 2);
    assert_eq!(hits[0].kind, "people");
    assert_eq!(hits[0].library, LIBRARY);
    assert_eq!(hits[0].id, ".contributors/A Player");
    assert_eq!(hits[0].art, ".contributors/A Player/headshot.jpg");
    assert_eq!(hits[1].id, ".contributors/A Player Unseen");
    assert_eq!(hits[1].art, "");
}

#[test]
fn an_episode_answers_as_its_series_once_however_many_of_them_match() {
    let mut builder = Builder::new();
    let place = series(&mut builder, "series:3", "The Serial", "1970", &[]);
    builder.episode(place, (1, 1), "The Coppice", "The coppice at dusk.");
    let hits = builder.finish().find("coppice");
    assert_eq!(titles(&hits), ["The Serial"]);
    assert_eq!(hits[0].id, "series:3");
}

// A series is found by the words of one text: one episode's title and plot,
// or the series' own plot. Its names count with either, so a person can
// name the show and then the episode.
#[test]
fn a_series_is_found_by_the_words_of_one_episode_and_not_of_several() {
    let mut builder = Builder::new();
    let place = builder.add(Item {
        slot: Slot {
            title: "The Ferry".into(),
            ..Slot::default()
        },
        strings: vec![
            (Where::Title, "The Ferry".into()),
            (Where::Plot, "Two sisters run a river crossing.".into()),
        ],
        ..Item::default()
    });
    builder.episode(place, (1, 1), "High Water", "The lantern goes out.");
    builder.episode(
        place,
        (2, 4),
        "The Harvest",
        "A lantern on the harbour wall.",
    );
    let index = builder.finish();
    let cases = [
        // The text, and the second line of the one card it finds.
        ("lantern harbour", Some("S02 · E04 · The Harvest")),
        ("harvest lantern", Some("S02 · E04 · The Harvest")),
        ("lantern", Some("S01 · E01 · High Water")),
        ("ferry harvest", Some("S02 · E04 · The Harvest")),
        ("sisters river", Some("")),
        ("ferry sisters", Some("")),
        ("ferry", Some("")),
        // One word from each of two texts.
        ("water harbour", None),
        ("sisters lantern", None),
    ];
    for (text, line) in cases {
        let hits = index.find(text);
        let line = line.map(str::to_string);
        assert_eq!(hits.first().map(|hit| hit.matched.clone()), line, "{text}");
    }
}

// One set of the fixture, with a sort key that differs from its title.
fn collection(builder: &mut Builder, id: &str, released: &str, sort_key: &str) {
    builder.add(Item {
        slot: Slot {
            library: LIBRARY.into(),
            kind: "sets".into(),
            id: id.into(),
            title: "Drift".into(),
            released: released.into(),
            ..Slot::default()
        },
        sort_key: sort_key.into(),
        kind: Kind::Collection,
        strings: vec![(Where::Title, "Drift".into())],
    });
}

#[test]
fn a_tie_breaks_by_kind_then_by_the_newest_release_then_by_the_sort_key() {
    let mut builder = Builder::new();
    collection(&mut builder, "set:2", "2020", "second drift");
    movie(&mut builder, "movie:7", "Drift", "1999", &[]);
    collection(&mut builder, "set:1", "2020", "first drift");
    movie(&mut builder, "movie:8", "Drift", "2011", &[]);
    let hits = builder.finish().find("drift");
    let named: Vec<&str> = hits.iter().map(|hit| hit.id.as_str()).collect();
    assert_eq!(named, ["movie:8", "movie:7", "set:1", "set:2"]);
}

#[test]
fn an_index_reports_what_it_holds() {
    let size = gullwing().size();
    assert_eq!(size.items, 5);
    assert_eq!(size.entries, 9);
    assert!(size.words >= 12, "the vocabulary holds every folded word");
    assert!(size.bytes > 0);
}

// Two films of one series of releases: the second carries a number only
// in the titles it was released under in other countries.
fn harbours() -> Index {
    let mut builder = Builder::new();
    movie(&mut builder, "movie:10", "Winter Harbour", "2001", &[]);
    builder.add(Item {
        slot: Slot {
            library: LIBRARY.into(),
            kind: "movies".into(),
            id: "movie:11".into(),
            title: "Live Free in Winter Harbour".into(),
            released: "2007".into(),
            ..Slot::default()
        },
        sort_key: "live free in winter harbour".into(),
        kind: Kind::Title,
        strings: vec![
            (Where::Title, "Live Free in Winter Harbour".into()),
            (Where::Alternate, "Winter Harbour 4.0".into()),
            (Where::Alternate, "Harbour Four".into()),
        ],
    });
    builder.finish()
}

// The older film whose own title is one of the newer film's alternates
// comes first, though a tie would put the newer release first.
#[test]
fn a_title_match_outranks_an_alternate_match() {
    let mut builder = Builder::new();
    movie(&mut builder, "movie:12", "Harbour Four", "1990", &[]);
    builder.add(Item {
        slot: Slot {
            library: LIBRARY.into(),
            kind: "movies".into(),
            id: "movie:13".into(),
            title: "Live Free in Winter Harbour".into(),
            released: "2007".into(),
            ..Slot::default()
        },
        sort_key: "live free in winter harbour".into(),
        kind: Kind::Title,
        strings: vec![
            (Where::Title, "Live Free in Winter Harbour".into()),
            (Where::Alternate, "Harbour Four".into()),
        ],
    });
    let hits = builder.finish().find("harbour four");
    assert_eq!(
        titles(&hits),
        ["Harbour Four", "Live Free in Winter Harbour"]
    );
    assert_eq!(hits[0].matched, "");
    assert_eq!(hits[1].matched, "Harbour Four");
}

#[test]
fn a_hit_on_an_alternate_alone_names_the_alternate_it_matched() {
    let hits = harbours().find("winter harbour 4");
    assert_eq!(titles(&hits), ["Live Free in Winter Harbour"]);
    assert_eq!(hits[0].matched, "Winter Harbour 4.0");
}

#[test]
fn the_alternate_that_meets_the_most_words_names_the_hit() {
    let hits = harbours().find("harbour four");
    assert_eq!(hits[0].matched, "Harbour Four");
}

#[test]
fn a_hit_its_own_title_answers_names_no_alternate() {
    let hits = harbours().find("live free");
    assert_eq!(titles(&hits), ["Live Free in Winter Harbour"]);
    assert_eq!(hits[0].matched, "");
}
