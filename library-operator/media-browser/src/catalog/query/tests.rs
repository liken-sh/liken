// The headings each query draws, the order each wall cycles through,
// and what "see all" opens from each.

use super::*;

#[test]
fn a_library_heading_carries_the_name_half_and_the_count() {
    let query = Query::Library {
        library: "screening/features".into(),
        sort: Sort::default(),
    };
    assert_eq!(query.heading("features", counts(42, 0, 0)), "features · 42");
}

// The counts of one wall, without walking a whole answer for them.
fn counts(items: usize, movies: usize, series: usize) -> Counts {
    Counts {
        items,
        movies,
        series,
    }
}

#[test]
fn a_franchise_is_headed_by_its_name_alone() {
    let query = Query::Franchise {
        library: "screening/franchises".into(),
        id: "franchise:name:the-cycle".into(),
    };
    assert_eq!(query.name("The Cycle"), "The Cycle");
    assert_eq!(query.heading("The Cycle", counts(9, 9, 0)), "The Cycle");
    assert_eq!(query.all_titles(), query);
}

#[test]
fn a_person_and_a_set_are_headed_by_their_name_alone() {
    let person = Query::Person {
        library: "screening/features".into(),
        path: ".contributors/A Player".into(),
    };
    assert_eq!(person.heading("A Player", counts(3, 3, 0)), "A Player");
    let set = Query::Set {
        library: "screening/features".into(),
        id: "set:1".into(),
    };
    assert_eq!(set.heading("The Cycle", counts(3, 3, 0)), "The Cycle");
}

#[test]
fn the_strips_for_the_people_who_died_are_headed_by_the_words_and_the_name() {
    let shared = Query::InMemoriam { today: TODAY };
    assert_eq!(shared.name("ignored"), "In memoriam");
    let theirs = Query::Remembered {
        library: "screening/features".into(),
        path: ".contributors/Ada Example".into(),
    };
    assert_eq!(theirs.name("Ada Example"), "Ada Example");
    assert_eq!(
        theirs.heading("Ada Example", counts(4, 4, 0)),
        "Ada Example"
    );
}

#[test]
fn the_recency_queries_are_headed_by_their_words_and_the_count() {
    let released = Query::Released { fold: Fold::Airing };
    assert_eq!(released.name(""), "Recently released");
    assert_eq!(
        released.heading("", counts(12, 4, 0)),
        "Recently released · 12"
    );
    let added = Query::Added { fold: Fold::Titles };
    assert_eq!(added.name("ignored"), "Recently added");
    assert_eq!(
        added.heading("ignored", counts(3, 3, 0)),
        "Recently added · 3"
    );
}

#[test]
fn a_list_of_the_day_is_headed_by_its_words_and_opens_itself_with_no_sort_button() {
    let today = Date {
        year: 2026,
        month: 9,
        day: 3,
    };
    let disputed = |side| Query::Disputed { side };
    for (query, words) in [
        (Query::Anniversaries { today }, "Anniversaries"),
        (disputed(Side::Viewers), "Better than the critics said"),
        (disputed(Side::Critics), "The critics liked these more"),
    ] {
        assert_eq!(query.name(""), words);
        assert_eq!(
            query.heading("", counts(14, 14, 0)),
            format!("{words} · 14")
        );
        assert_eq!(query.all_titles(), query);
        assert_eq!(query.resorted(), query);
        assert_eq!(query.sort_word(), None);
    }
}

#[test]
fn a_genre_is_headed_by_its_name_and_the_counts_of_both_kinds() {
    let query = Query::Genre {
        name: "Science Fiction".into(),
        order: Order::Released,
        sort: GenreSort::default(),
    };
    assert_eq!(query.name("ignored"), "Science Fiction");
    assert_eq!(
        query.heading("ignored", counts(135, 120, 15)),
        "Science Fiction · 120 movies, 15 series"
    );
    assert_eq!(query.all_titles(), query);
}

#[test]
fn a_genre_of_one_kind_names_that_kind_alone() {
    let query = Query::Genre {
        name: "Science Fiction".into(),
        order: Order::Released,
        sort: GenreSort::default(),
    };
    let cases = [
        (counts(120, 120, 0), "Science Fiction · 120 movies"),
        (counts(15, 0, 15), "Science Fiction · 15 series"),
        (counts(1, 1, 0), "Science Fiction · 1 movie"),
        (counts(1, 0, 1), "Science Fiction · 1 series"),
        (counts(0, 0, 0), "Science Fiction · 0"),
    ];
    for (counts, want) in cases {
        assert_eq!(query.heading("ignored", counts), want, "{counts:?}");
    }
}

#[test]
fn a_search_is_headed_by_the_text_and_the_count() {
    let query = Query::Search {
        text: "gullwing".into(),
    };
    assert_eq!(query.name("ignored"), "gullwing");
    assert_eq!(query.heading("ignored", counts(4, 4, 0)), "gullwing · 4");
    assert_eq!(query.all_titles(), query);
}

#[test]
fn a_search_with_no_text_or_no_hits_says_so_in_words() {
    let cases = [
        ("", counts(0, 0, 0), "Search"),
        ("zqxj", counts(0, 0, 0), "No titles match"),
        ("zqxj", counts(1, 1, 0), "zqxj · 1"),
    ];

    for (text, counts, want) in cases {
        let query = Query::Search { text: text.into() };
        assert_eq!(query.heading("ignored", counts), want, "{text:?}");
    }
}

#[test]
fn a_wall_counts_its_items_by_kind() {
    let counted = Counts::of(["movies", "series", "movies", "episodes"]);
    assert_eq!(counted, counts(4, 2, 1));
    assert_eq!(Counts::of([]), Counts::default());
}

#[test]
fn a_library_cycles_its_five_orders_and_back() {
    let mut query = Query::Library {
        library: "screening/features".into(),
        sort: Sort::default(),
    };
    let mut words = Vec::new();
    for _ in 0..6 {
        words.push(query.sort_word().expect("a library draws a button"));
        query = query.resorted();
    }
    assert_eq!(
        words,
        ["Title", "Newest", "Oldest", "Highest", "Lowest", "Title"]
    );
    assert_eq!(
        query,
        Query::Library {
            library: "screening/features".into(),
            sort: Sort::Newest,
        }
    );
}

#[test]
fn a_genre_cycles_its_six_orders_and_back() {
    let mut query = Query::Genre {
        name: "Western".into(),
        order: Order::Released,
        sort: GenreSort::default(),
    };
    let mut words = Vec::new();
    for _ in 0..7 {
        words.push(query.sort_word().expect("a genre draws a button"));
        query = query.resorted();
    }
    assert_eq!(
        words,
        [
            "Genre", "Newest", "Oldest", "Highest", "Lowest", "Title", "Genre"
        ]
    );
    assert_eq!(
        query,
        Query::Genre {
            name: "Western".into(),
            order: Order::Released,
            sort: GenreSort::By(Sort::Newest),
        }
    );
}

#[test]
fn a_studio_is_headed_by_its_name_and_the_counts_of_both_kinds() {
    let query = Query::studio("Gullwing Pictures");
    assert_eq!(query.name("ignored"), "Gullwing Pictures");
    assert_eq!(
        query.heading("ignored", counts(9, 7, 2)),
        "Gullwing Pictures · 7 movies, 2 series"
    );
    assert_eq!(query.all_titles(), query);
}

// A studio's wall opens newest first, because a studio's titles read as
// its history, and its button cycles the five orders a library's does.
#[test]
fn a_studio_opens_newest_first_and_cycles_the_library_orders() {
    let mut query = Query::studio("Gullwing Pictures");
    let mut words = Vec::new();
    for _ in 0..6 {
        words.push(query.sort_word().expect("a studio draws a button"));
        query = query.resorted();
    }
    assert_eq!(
        words,
        ["Newest", "Oldest", "Highest", "Lowest", "Title", "Newest"]
    );
    assert_eq!(
        query,
        Query::Studio {
            name: "Gullwing Pictures".into(),
            sort: Sort::Oldest,
        }
    );
}

#[test]
fn every_other_query_draws_no_button_and_never_resorts() {
    for query in [
        Query::Person {
            library: "screening/features".into(),
            path: ".contributors/A Player".into(),
        },
        Query::Set {
            library: "screening/features".into(),
            id: "set:1".into(),
        },
        Query::Franchise {
            library: "screening/franchises".into(),
            id: "franchise:name:the-cycle".into(),
        },
        Query::Released { fold: Fold::Titles },
        Query::Added { fold: Fold::Titles },
        Query::Search {
            text: "gullwing".into(),
        },
    ] {
        assert_eq!(query.sort_word(), None, "{query:?}");
        assert_eq!(query.resorted(), query, "{query:?}");
    }
}

#[test]
fn a_library_names_itself_without_the_count() {
    let query = Query::Library {
        library: "screening/features".into(),
        sort: Sort::default(),
    };
    assert_eq!(query.name(""), "features");
}

#[test]
fn see_all_opens_a_recency_query_with_every_episode_folded() {
    assert_eq!(
        Query::Released { fold: Fold::Airing }.all_titles(),
        Query::Released { fold: Fold::Titles }
    );
    assert_eq!(
        Query::Added {
            fold: Fold::Episodes,
        }
        .all_titles(),
        Query::Added { fold: Fold::Titles }
    );
    let library = Query::Library {
        library: "screening/features".into(),
        sort: Sort::default(),
    };
    assert_eq!(library.all_titles(), library);
}

#[test]
fn an_episode_slot_is_a_still_and_every_other_slot_a_poster() {
    let episode = Slot {
        episode: Some(InSeries {
            series: "series:1".into(),
            name: "The Serial".into(),
            season: 3,
            episode: 4,
        }),
        ..Slot::default()
    };
    assert!(episode.still());
    assert!(!Slot::default().still());
}

#[test]
fn a_slot_whose_id_is_its_series_is_the_whole_show_folded() {
    let mut slot = Slot {
        id: "episode:1".into(),
        episode: Some(InSeries {
            series: "series:1".into(),
            name: "The Serial".into(),
            season: 3,
            episode: 4,
        }),
        ..Slot::default()
    };
    assert!(!slot.folded());
    slot.id = "series:1".into();
    assert!(slot.folded());
    assert!(!Slot::default().folded());
}

#[test]
fn a_slot_of_a_title_carries_its_library_and_kind_and_no_parts() {
    let slot = Slot::of(
        "screening/features",
        "movies",
        Title {
            id: "movie:1".into(),
            title: "Specimen 0001".into(),
            released: "1987".into(),
            art: "1.jpg".into(),
            duration: 5_820,
            rating: "PG-13".into(),
            tagline: "One of a kind.".into(),
        },
    );
    assert_eq!(slot.library, "screening/features");
    assert_eq!(slot.kind, "movies");
    assert_eq!(slot.id, "movie:1");
    assert_eq!(slot.title, "Specimen 0001");
    assert_eq!(slot.duration, 5_820);
    assert_eq!(slot.rating, "PG-13");
    assert_eq!(slot.parts, "");
    assert_eq!(slot.new, 0);
    assert_eq!(slot.seasons, 0);
    assert!(!slot.still());
}

#[test]
fn a_title_with_no_score_comes_last_in_both_rating_orders() {
    let score = |value| crate::catalog::Score::of(value);
    let mut scores = [score(6.1), None, score(8.4), score(2.9)];

    scores.sort_by(|one, other| Sort::Highest.scored(*one, *other));
    assert_eq!(scores, [score(8.4), score(6.1), score(2.9), None]);

    scores.sort_by(|one, other| Sort::Lowest.scored(*one, *other));
    assert_eq!(scores, [score(2.9), score(6.1), score(8.4), None]);
}

#[test]
fn an_order_by_anything_but_the_rating_reads_no_score() {
    let (one, other) = (crate::catalog::Score::of(6.1), None);
    for sort in [Sort::Title, Sort::Newest, Sort::Oldest] {
        assert!(!sort.rates() && !GenreSort::By(sort).rates(), "{sort:?}");
        assert!(sort.scored(one, other).is_eq(), "{sort:?}");
    }
    assert!(!GenreSort::Leads.rates());
    assert!(GenreSort::By(Sort::Lowest).rates());
}

// A day in December, which a season's strips are picked for.
const TODAY: Date = Date {
    year: 2026,
    month: 12,
    day: 22,
};

fn christmas() -> Theme {
    Theme {
        slug: "christmas".into(),
        name: "Christmas".into(),
    }
}

// The wall opens strongest first and never in the day's pick, and its
// button cycles back to the order it opened in.
#[test]
fn a_season_opens_strongest_first_and_cycles_back_to_it() {
    let strip = Query::Season {
        theme: christmas(),
        sort: SeasonSort::Picked(TODAY),
    };
    let opened = strip.all_titles();
    assert_eq!(
        opened,
        Query::Season {
            theme: christmas(),
            sort: SeasonSort::Strongest,
        }
    );
    let mut query = opened.clone();
    let mut words = Vec::new();
    for _ in 0..6 {
        words.push(query.sort_word().expect("a season draws a button"));
        query = query.resorted();
    }
    assert_eq!(
        words,
        ["Season", "Newest", "Oldest", "Highest", "Lowest", "Title"]
    );
    assert_eq!(query, opened);
    assert_eq!(
        opened.heading("ignored", counts(52, 51, 1)),
        "Christmas · 51 movies, 1 series"
    );
}

#[test]
fn the_episodes_of_a_season_open_a_wall_with_no_button() {
    let strip = Query::SeasonEpisodes {
        theme: christmas(),
        picked: Some(TODAY),
    };
    let opened = strip.all_titles();
    assert_eq!(
        opened,
        Query::SeasonEpisodes {
            theme: christmas(),
            picked: None,
        }
    );
    assert_eq!(opened.sort_word(), None);
    assert_eq!(opened.resorted(), opened);
    assert_eq!(opened.name("ignored"), "Christmas episodes");
}

#[test]
fn a_subgenre_opens_its_own_wall_and_cycles_the_library_orders() {
    let heists = |sort| Query::Subgenre {
        theme: Theme {
            slug: "heists".into(),
            name: "Heists".into(),
        },
        sort,
    };
    let strip = heists(Sort::Newest);
    assert_eq!(strip.all_titles(), strip);
    assert_eq!(strip.sort_word(), Some("Newest"));
    assert_eq!(strip.resorted(), heists(Sort::Oldest));
    assert_eq!(
        strip.heading("ignored", counts(18, 18, 0)),
        "Heists · 18 movies"
    );
}

// The page draws the strip under its name and the wall under the name and the
// count, and a room's list has no order of its own to cycle through.
#[test]
fn the_recommendations_are_headed_by_their_name() {
    let query = Query::Recommended {
        room: Room::default(),
    };
    assert_eq!(query.name("ignored"), "Recommended to you");
    assert_eq!(query.heading("", counts(2, 1, 1)), "Recommended to you · 2");
    assert_eq!(query.sort_word(), None);
    assert_eq!(query.all_titles(), query);
    assert_eq!(crate::catalog::pool::Kind::of(&query), None);
}
