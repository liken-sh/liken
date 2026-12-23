use super::*;

fn library(name: &str) -> Query {
    Query::Library {
        library: name.into(),
        sort: Sort::default(),
    }
}

#[test]
fn the_counts_match_the_entries() {
    let mut catalog = Catalog;
    let libraries = catalog.libraries();
    let movies = catalog.wall(&library("sample/features"));
    let serials = catalog.wall(&library("sample/serials"));
    assert_eq!(movies.slots.len() as u64, libraries[0].items);
    assert_eq!(serials.slots.len() as u64, libraries[1].items);
    assert_eq!(movies.name, "features");
    assert_eq!(serials.name, "serials");
}

#[test]
fn a_library_wall_answers_its_title_and_release_orders() {
    let mut catalog = Catalog;
    let wall = |sort| {
        Catalog
            .wall(&Query::Library {
                library: "sample/serials".into(),
                sort,
            })
            .slots
    };
    let titled = wall(Sort::Title);
    let newest = wall(Sort::Newest);
    let oldest = wall(Sort::Oldest);
    assert_eq!(titled.len(), catalog.libraries()[1].items as usize);
    assert!(
        titled
            .windows(2)
            .all(|pair| pair[0].title.to_lowercase() <= pair[1].title.to_lowercase())
    );
    assert!(
        newest
            .windows(2)
            .all(|pair| pair[0].released >= pair[1].released)
    );
    let mut reversed = oldest.clone();
    reversed.reverse();
    assert_eq!(reversed, newest);
}

// The sample holds the three states a wall in a rating order draws: a title
// with an IMDb score, a title with TMDb's alone, and titles with neither,
// which come last in both directions.
#[test]
fn every_wall_with_a_button_answers_both_rating_orders() {
    let queries: [fn(Sort) -> Query; 3] = [
        |sort| Query::Library {
            library: "sample/features".into(),
            sort,
        },
        |sort| Query::Genre {
            name: "Western".into(),
            order: crate::catalog::Order::Released,
            sort: crate::catalog::GenreSort::By(sort),
        },
        |sort| Query::Studio {
            name: studios::SHARED.into(),
            sort,
        },
    ];
    for query in queries {
        for sort in [Sort::Highest, Sort::Lowest] {
            let slots = Catalog.wall(&query(sort)).slots;
            assert!(slots.len() > 48, "{sort:?} {}", slots.len());
            assert!(slots[0].score.is_some(), "{sort:?}");
            assert_eq!(slots[slots.len() - 1].score, None, "{sort:?}");
            assert!(
                slots
                    .windows(2)
                    .all(|pair| sort.scored(pair[0].score, pair[1].score).is_le()),
                "{sort:?}"
            );
        }
    }
}

#[test]
fn every_slot_of_a_library_wall_names_its_library_and_kind() {
    let mut catalog = Catalog;
    let movies = catalog.wall(&library("sample/features")).slots;
    assert!(
        movies
            .iter()
            .all(|slot| slot.library == "sample/features" && slot.kind == "movies")
    );
    let serials = catalog.wall(&library("sample/serials")).slots;
    assert!(
        serials
            .iter()
            .all(|slot| slot.library == "sample/serials" && slot.kind == "series")
    );
}

#[test]
fn a_persons_wall_is_headed_by_their_name() {
    let mut catalog = Catalog;
    let answer = catalog.wall(&Query::Person {
        library: "sample/features".into(),
        path: ".contributors/Player 0001-1".into(),
    });
    assert_eq!(answer.name, "Player 0001-1");
    assert_eq!(answer.slots.len(), 3);
    assert_eq!(
        catalog.wall(&Query::Person {
            library: "sample/features".into(),
            path: "nonsense".into(),
        }),
        Answer::default()
    );
}

#[test]
fn a_sets_wall_is_headed_by_its_title_and_holds_its_members() {
    let mut catalog = Catalog;
    let answer = catalog.wall(&Query::Set {
        library: "sample/features".into(),
        id: "set:sample:01".into(),
    });
    assert!(answer.name.starts_with("The Specimen Cycle"));
    assert_eq!(answer.slots.len() as i64, PER_SET);
    assert_eq!(answer.slots[0].id, "movie:sample:0001");
    assert_eq!(answer.slots[0].kind, "movies");
    assert_eq!(
        catalog.wall(&Query::Set {
            library: "sample/features".into(),
            id: "set:sample:77".into(),
        }),
        Answer::default()
    );
}

#[test]
fn the_catalog_is_deterministic() {
    let mut catalog = Catalog;
    assert_eq!(
        catalog.wall(&library("sample/features")),
        catalog.wall(&library("sample/features"))
    );
    assert_eq!(
        catalog.episodes("sample/serials", "series:sample:03"),
        catalog.episodes("sample/serials", "series:sample:03")
    );
}

#[test]
fn every_name_is_invented() {
    let mut catalog = Catalog;
    let movies = catalog.wall(&library("sample/features")).slots;
    assert!(
        movies
            .iter()
            .all(|slot| slot.title.starts_with("Specimen "))
    );
    let serials = catalog.wall(&library("sample/serials")).slots;
    assert!(serials.iter().all(|slot| slot.title.starts_with("Serial ")));
}

#[test]
fn every_serial_has_seasons_with_episodes() {
    let mut catalog = Catalog;
    let details = catalog
        .series("sample/serials", "series:sample:07")
        .expect("the sample holds this serial");
    assert_eq!(details.seasons, 3);
    assert!(!details.backdrop.is_empty());
    assert_eq!(details.cast.len(), 6);

    let episodes = catalog.episodes("sample/serials", "series:sample:07");
    assert_eq!(episodes.len(), 9 + 10 + 6);
    assert_eq!(episodes[0].season, 1);
    assert_eq!(episodes[0].episode, 1);
    assert_eq!(episodes[9].season, 2);
    assert!(!episodes[0].art.is_empty());
    assert!(!episodes[0].plot.is_empty());
    assert_eq!(episodes[0].released, "2000-02-02");
}

#[test]
fn the_home_strips_show_a_standalone_episode_a_folded_series_and_titles() {
    let mut catalog = Catalog;
    for query in [
        Query::Released {
            fold: crate::catalog::Fold::Airing,
        },
        Query::Added {
            fold: crate::catalog::Fold::Airing,
        },
    ] {
        let slots = catalog.wall(&query).slots;
        assert!(slots.len() <= recency::CANDIDATES * recency::PAGES);
        assert!(slots.iter().any(|slot| slot.still()));
        assert!(slots.iter().any(|slot| slot.kind == "series"));
        assert!(slots.iter().any(|slot| slot.kind == "movies"));
        assert_eq!(slots[0].kind, "episodes");
        assert_eq!(slots[0].library, SERIALS_LIBRARY);
        let stills = slots.iter().filter(|slot| slot.still()).count();
        assert_eq!(stills as i64, AIRING_EPISODES);
        assert_eq!(slots[AIRING_EPISODES as usize].kind, "series");
    }
}

#[test]
fn the_newest_airing_episode_is_current_today_and_has_already_arrived() {
    let episodes = Catalog.episodes(SERIALS_LIBRARY, &serial(SERIALS).id);
    let newest = episodes.last().expect("the last serial holds episodes");
    let today = Date::today().seconds();
    assert!(recency::current(&newest.released, today), "{newest:?}");
    assert!(newest.added <= today, "{newest:?}");
}

// A page-by-page reference fixes the exact candidate prefix that enters
// the fold, independent of how a source fetches the bounded rows.
fn paged_reference(fold: crate::catalog::Fold, candidates: &[Candidate]) -> Vec<Slot> {
    let mut read = Vec::new();
    for page in 0..recency::PAGES {
        let candidates: Vec<Candidate> = candidates
            .iter()
            .skip(page * recency::CANDIDATES)
            .take(recency::CANDIDATES)
            .cloned()
            .collect();
        let short = candidates.len() < recency::CANDIDATES;
        read.extend(candidates);
        if short || recency::fold(read.clone(), fold).len() >= recency::FILL {
            break;
        }
    }
    recency::fold(read, fold)
}

#[test]
fn added_and_released_match_the_paged_reference_under_every_fold() {
    let today = recency::date_seconds("2026-09-03").expect("a full date");
    for fold in [
        crate::catalog::Fold::Titles,
        crate::catalog::Fold::Episodes,
        crate::catalog::Fold::Airing,
        crate::catalog::Fold::Shows { today },
    ] {
        let expected = paged_reference(
            fold,
            &recent(|candidate| released_of(candidate).to_string()),
        );
        let actual = Catalog.wall(&Query::Released { fold }).slots;
        assert_eq!(actual, expected, "Released with {fold:?}");

        let expected = paged_reference(fold, &recent(added_of));
        let actual = Catalog.wall(&Query::Added { fold }).slots;
        assert_eq!(actual, expected, "Added with {fold:?}");
    }
}

#[test]
fn released_comes_newest_first_and_added_by_arrival() {
    let mut catalog = Catalog;
    let released = catalog
        .wall(&Query::Released {
            fold: crate::catalog::Fold::Episodes,
        })
        .slots;
    assert!(
        released
            .windows(2)
            .all(|pair| pair[0].released >= pair[1].released)
    );
    let added = catalog
        .wall(&Query::Added {
            fold: crate::catalog::Fold::Titles,
        })
        .slots;
    assert!(added.iter().all(|slot| !slot.still()));
    assert_ne!(
        released[0].id,
        added.last().expect("the strip holds slots").id
    );
}

#[test]
fn every_library_draws_as_a_mosaic_of_its_newest_added_posters() {
    let mut catalog = Catalog;
    let libraries = catalog.libraries();
    assert!(libraries.iter().all(|entry| entry.art.len() == TILES));
    let added = catalog.wall(&Query::Added {
        fold: crate::catalog::Fold::Titles,
    });
    let newest = added
        .slots
        .iter()
        .find(|slot| slot.library == FEATURES)
        .expect("the added strip holds a movie");
    assert_eq!(libraries[0].art[0], newest.art);
    assert_eq!(libraries[1].art[0], serial(SERIALS).art);
}

#[test]
fn a_serial_carries_a_page_with_a_backdrop_and_a_trailer() {
    let mut catalog = Catalog;
    let details = catalog
        .series("sample/serials", "series:sample:01")
        .expect("the sample holds this serial");
    assert_eq!(details.title, "Serial 01");
    assert!(!details.backdrop.is_empty());
    assert!(!details.trailer.is_empty());
    assert_eq!(details.cast.len(), 6);
}

#[test]
fn a_serial_the_sample_never_invented_has_no_page() {
    let mut catalog = Catalog;
    assert_eq!(catalog.series("sample/serials", "series:sample:99"), None);
    assert!(catalog.episodes("sample/serials", "nonsense").is_empty());
}

#[test]
fn the_sample_reports_no_changes_and_answers_no_reader() {
    assert_eq!(Catalog.changed(), Change::None);
    assert!(Catalog.reader().is_none());
}

// The sample resolves one invented file per movie, so a run with no
// catalog enters the loading state.
#[test]
fn a_select_on_a_sample_movie_resolves_its_invented_file() {
    let mut catalog = Catalog;
    let items = catalog.play(
        "sample/features",
        &Selection::Movie {
            id: "movie:sample:0001".into(),
        },
    );
    assert_eq!(items.len(), 1);
    assert_eq!(
        items[0].path,
        "Specimen 0001/Specimen 0001 [Bluray-1080p].mkv"
    );
    assert_eq!(items[0].slug, "specimen-0001");
    assert_eq!(items[0].presentation.title, "Specimen 0001");
    assert_eq!(
        items[0].presentation.year.to_string(),
        catalog
            .movie("sample/features", "movie:sample:0001")
            .expect("the sample holds this movie")
            .released
    );
}

// The file is invented for the movies alone, so every other choice
// resolves nothing and starts nothing.
#[test]
fn a_select_the_sample_invented_no_film_for_resolves_nothing() {
    let mut catalog = Catalog;
    for selection in [
        Selection::Movie {
            id: "movie:sample:9999".into(),
        },
        Selection::Trailer {
            id: "movie:sample:0001".into(),
        },
        Selection::Episode {
            series: "series:sample:01".into(),
            season: 1,
            episode: 1,
        },
    ] {
        assert!(catalog.play("sample/features", &selection).is_empty());
    }
}

#[test]
fn a_movie_carries_a_page_with_a_backdrop_and_a_trailer() {
    let mut catalog = Catalog;
    let details = catalog
        .movie("sample/features", "movie:sample:0001")
        .expect("the sample holds this movie");
    assert_eq!(details.title, "Specimen 0001");
    assert!(!details.backdrop.is_empty());
    assert!(!details.trailer.is_empty());
    assert_eq!(details.cast.len(), 6);
    assert!(details.duration > 0);
}

#[test]
fn a_movie_the_sample_never_invented_has_no_page() {
    let mut catalog = Catalog;
    assert_eq!(catalog.movie("sample/features", "movie:sample:9999"), None);
    assert_eq!(catalog.movie("sample/features", "nonsense"), None);
}

#[test]
fn the_first_movies_fall_into_sets_and_the_rest_into_none() {
    let mut catalog = Catalog;
    let first = catalog
        .movie("sample/features", "movie:sample:0001")
        .expect("the sample holds this movie");
    assert_eq!(first.set_id, "set:sample:01");
    let later = catalog
        .movie(
            "sample/features",
            &format!("movie:sample:{:04}", IN_SETS + 1),
        )
        .expect("the sample holds this movie");
    assert!(later.set_id.is_empty());
}

#[test]
fn a_set_holds_its_own_members_in_order() {
    let mut catalog = Catalog;
    let set = catalog
        .set("sample/features", "set:sample:01")
        .expect("the sample holds this set");
    let ids: Vec<&str> = set
        .members
        .iter()
        .map(|member| member.id.as_str())
        .collect();
    assert_eq!(
        ids,
        [
            "movie:sample:0001",
            "movie:sample:0002",
            "movie:sample:0003"
        ]
    );
    assert_eq!(set.members.len() as i64, PER_SET);
    assert!(set.title.starts_with("The Specimen Cycle"));
}

#[test]
fn a_set_the_sample_never_invented_is_empty() {
    assert_eq!(Catalog.set("sample/features", "set:sample:77"), None);
}

#[test]
fn no_art_answers_none() {
    assert_eq!(
        NoArt.covered("sample/features", "posters/x.jpg", 10, 15),
        None
    );
}

#[test]
fn the_sample_catalog_holds_no_progress() {
    let mut catalog = Catalog;
    let people = ["first".to_string()];

    assert!(catalog.continue_watching(&people).is_empty());
    assert!(
        catalog
            .plays_of("sample/features", "movie:sample:1", &people)
            .is_empty()
    );
    assert!(
        catalog
            .episode_progress("sample/serials", "series:sample:1", &people)
            .is_empty()
    );
}

#[test]
fn the_sample_catalog_names_no_work() {
    let mut catalog = Catalog;

    assert_eq!(
        catalog.identity(
            "sample/features",
            &Selection::Movie {
                id: "movie:sample:1".into()
            }
        ),
        crate::catalog::Identity::default()
    );
}
