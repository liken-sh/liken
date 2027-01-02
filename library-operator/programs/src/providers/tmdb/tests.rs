use serde_json::{Value, json};

use super::*;
use crate::catalog::fact::Fact;
use crate::facts::testing::Rig;

const KEY_OF_VERSION_3: &str = "0123456789abcdef0123456789ABCDEF";

fn rig(answers: &[(&str, Value)]) -> (Rig, Tmdb) {
    let rig = Rig::new(Kind::Movies).with("TMDB_TOKEN", "a-token");
    for (path, answer) in answers {
        rig.answer(path, answer);
    }
    let work = rig.work();
    let account = work.account(Fact::Identity, &BLOCK).unwrap();
    (rig, Tmdb::new(&work.access, &account))
}

#[test]
fn a_key_of_version_3_goes_into_the_query_and_a_token_into_a_header() {
    assert!(matches!(key_of(KEY_OF_VERSION_3), Key::Query("api_key", _)));
    for token in ["0123456789abcdef", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"] {
        assert!(
            matches!(key_of(token), Key::Header("authorization", "Bearer ", _)),
            "{token}"
        );
    }
}

#[test]
fn a_search_with_a_year_keeps_out_the_remakes() {
    let empty = json!({"results": null});
    let (rig, tmdb) = rig(&[("/3/search/movie", empty.clone()), ("/3/search/tv", empty)]);
    assert!(
        tmdb.search(Kind::Movies, "The Long Survey", 1982)
            .unwrap()
            .is_empty()
    );
    assert!(
        tmdb.search(Kind::Movies, "The Long Survey", 0)
            .unwrap()
            .is_empty()
    );
    assert!(
        tmdb.search(Kind::Series, "Pine Hollow", 1990)
            .unwrap()
            .is_empty()
    );
    assert_eq!(
        rig.requests(),
        [
            "/3/search/movie?query=The+Long+Survey&year=1982",
            "/3/search/movie?query=The+Long+Survey",
            "/3/search/tv?first_air_date_year=1990&query=Pine+Hollow"
        ]
    );
}

#[test]
fn a_movie_and_a_series_have_their_own_names_for_one_thing() {
    let movie = json!({
        "overview": "A keeper watches the ice.", "tagline": "The ice remembers.",
        "genres": [{"name": "Drama"}, {"name": "Thriller"}],
        "production_companies": [{"name": "Harbour Pictures"}],
        "release_date": "2011-05-06", "runtime": 101, "vote_average": 8.4, "vote_count": 1234,
    });
    let series = json!({
        "overview": "A town of nine.", "tagline": null, "genres": [{"name": "Mystery"}],
        "networks": [{"name": "Harbour Broadcasting"}], "created_by": [{"name": "Mira Solberg"}],
        "first_air_date": "2009-09-09", "episode_run_time": [47], "vote_average": 7.7, "vote_count": 88,
    });
    let (_rig, tmdb) = rig(&[("/3/movie/4242", movie), ("/3/tv/99", series)]);
    let movie = tmdb.details(Kind::Movies, 4242).unwrap();
    assert_eq!(
        (movie.premiered(), movie.runtime_minutes()),
        ("2011-05-06", 101)
    );
    assert_eq!(
        (movie.studios(), movie.genres()),
        (
            vec!["Harbour Pictures".to_owned()],
            vec!["Drama".to_owned(), "Thriller".to_owned()]
        )
    );
    assert_eq!(
        (movie.vote_average, movie.vote_count, movie.creators()),
        (8.4, 1234, vec![])
    );
    let series = tmdb.details(Kind::Series, 99).unwrap();
    assert_eq!(
        (
            series.premiered(),
            series.runtime_minutes(),
            series.tagline.as_str()
        ),
        ("2009-09-09", 47, "")
    );
    assert_eq!(
        (series.studios(), series.creators()),
        (
            vec!["Harbour Broadcasting".to_owned()],
            vec!["Mira Solberg".to_owned()]
        )
    );
}

#[test]
fn a_certification_is_that_of_the_country() {
    let dates = json!({"results": [
        {"iso_3166_1": "GB", "release_dates": [{"certification": "15"}]},
        {"iso_3166_1": "US", "release_dates": [{"certification": ""}, {"certification": "PG-13"}]},
    ]});
    let (_rig, tmdb) = rig(&[
        ("/3/movie/4242/release_dates", dates),
        (
            "/3/tv/99/content_ratings",
            json!({"results": [{"iso_3166_1": "US", "rating": "TV-14"}]}),
        ),
    ]);
    assert_eq!(
        tmdb.certification(Kind::Movies, 4242, "US").unwrap(),
        "PG-13"
    );
    assert_eq!(tmdb.certification(Kind::Movies, 4242, "FR").unwrap(), "");
    assert_eq!(tmdb.certification(Kind::Series, 99, "US").unwrap(), "TV-14");
}

#[test]
fn the_cast_is_in_the_order_of_the_billing() {
    let (_rig, tmdb) = rig(&[
        (
            "/3/movie/4242/credits",
            json!({"cast": [
                {"id": 2, "name": "Ada Ferris", "character": "Keeper", "order": 1, "profile_path": null},
                {"id": 1, "name": " Nora Vance", "character": "Captain", "order": 0, "profile_path": "/a.jpg"},
            ]}),
        ),
        (
            "/3/tv/99/aggregate_credits",
            json!({"cast": [{"name": "Nora Vance", "order": 0, "roles": [{"character": "Captain"}]}]}),
        ),
    ]);
    let cast = tmdb.credits(Kind::Movies, 4242).unwrap().cast;
    assert_eq!(cast[0].name, "Nora Vance");
    assert_eq!(cast[0].thumb, "https://image.tmdb.org/t/p/original/a.jpg");
    assert_eq!(cast[0].ids, Ids::from([("tmdb", "1")]));
    assert_eq!(
        (cast[1].role.as_str(), cast[1].thumb.as_str()),
        ("Keeper", "")
    );
    let cast = tmdb.credits(Kind::Series, 99).unwrap().cast;
    assert_eq!((cast[0].role.as_str(), cast[0].ids.len()), ("Captain", 0));
}

#[test]
fn the_cast_has_fifty_people_at_the_most() {
    let cast: Vec<Value> = (0..60)
        .rev()
        .map(|order| json!({"name": format!("Actor {order}"), "order": order}))
        .collect();
    let (_rig, tmdb) = rig(&[("/3/movie/4242/credits", json!({"cast": cast}))]);
    let credits = tmdb.credits(Kind::Movies, 4242).unwrap();
    assert_eq!(
        (credits.cast.len(), credits.cast[49].name.as_str()),
        (50, "Actor 49")
    );
    assert_eq!(credits.billing.len(), 60);
}

#[test]
fn the_crew_has_each_person_once() {
    let member = |id: i64, name: &str, job: &str, department: &str| json!({"id": id, "name": name, "job": job, "department": department});
    let movie = json!({"cast": [{"name": "Nora Vance", "order": 0}], "crew": [
        member(11, "Iris Kell", "Director", "Directing"),
        member(12, "Otto Rhee", "Assistant Director", "Directing"),
        member(11, "Iris Kell", "Screenplay", "Writing"),
        member(13, "Petra Lund", "Story", "Writing"),
        member(11, "Iris Kell", "Story", "Writing"),
        member(0, "Rune Aas", "Novel", "Writing"),
        member(0, "Rune Aas", "Screenplay", "Writing"),
        member(15, "", "Director", "Directing"),
        member(14, "Bo Vance", "Director of Photography", "Camera"),
    ]});
    let series = json!({"cast": [], "crew": [
        {"id": 21, "name": "Mira Solberg", "department": "Directing", "jobs": [{"job": "Producer"}, {"job": "Director"}]},
        {"id": 21, "name": "Mira Solberg", "department": "Writing", "jobs": [{"job": "Writer"}]},
        {"id": 22, "name": "Halvard Ness", "department": "Production", "jobs": [{"job": "Executive Producer"}]},
    ]});
    let (_rig, tmdb) = rig(&[
        ("/3/movie/4242/credits", movie),
        ("/3/tv/99/aggregate_credits", series),
    ]);
    let names = |people: &[crate::providers::credited::CreditedPerson]| {
        people
            .iter()
            .map(|person| person.name.clone())
            .collect::<Vec<_>>()
            .join(", ")
    };
    let movie = tmdb.credits(Kind::Movies, 4242).unwrap();
    assert_eq!(names(&movie.directors), "Iris Kell");
    assert_eq!(names(&movie.writers), "Iris Kell, Petra Lund, Rune Aas");
    assert_eq!(movie.directors[0].ids, Ids::from([("tmdb", "11")]));
    assert_eq!(
        (movie.billing.len(), movie.billing[0].job.as_str()),
        (9, "Actor")
    );
    let series = tmdb.credits(Kind::Series, 99).unwrap();
    assert_eq!(
        (names(&series.directors), names(&series.writers)),
        ("Mira Solberg".to_owned(), "Mira Solberg".to_owned())
    );
    assert_eq!(series.billing.len(), 4);
}

#[test]
fn an_empty_id_is_no_id() {
    for (answer, want) in [
        (
            json!({"imdb_id": "tt9000011", "tvdb_id": 9}),
            Ids::from([("imdb", "tt9000011"), ("tvdb", "9")]),
        ),
        (json!({"imdb_id": "", "tvdb_id": 0}), Ids::default()),
        (json!({"imdb_id": null, "tvdb_id": null}), Ids::default()),
    ] {
        let (_rig, tmdb) = rig(&[("/3/movie/4242/external_ids", answer)]);
        assert_eq!(tmdb.external_ids(Kind::Movies, 4242).unwrap(), want);
    }
}

#[test]
fn an_id_of_a_person_is_one_part_of_the_path() {
    let (rig, tmdb) = rig(&[]);
    assert!(
        tmdb.title_by_id(Kind::Movies, "imdb", "tt1/../9?a=b")
            .is_err()
    );
    assert_eq!(
        rig.requests(),
        ["/3/find/tt1%2F..%2F9%3Fa=b?external_source=imdb_id"]
    );
}

#[test]
fn the_address_of_a_picture_has_a_size_that_tmdb_has() {
    let settings = json!({"images": {"secure_base_url": "https://pictures.example/t/p/", "poster_sizes": ["w342", "original"]}});
    let (_rig, tmdb) = rig(&[("/3/configuration", settings)]);
    let settings = tmdb.configuration().unwrap();
    for (wanted, want) in [("w342", "w342"), ("w999", "original")] {
        assert_eq!(
            settings.address(&settings.poster_sizes, wanted, "/a.jpg"),
            format!("https://pictures.example/t/p/{want}/a.jpg")
        );
    }
    let (_rig, tmdb) = rig(&[("/3/configuration", json!({}))]);
    assert!(
        tmdb.configuration()
            .unwrap_err()
            .to_string()
            .contains("no image host")
    );
}

#[test]
fn the_videos_are_those_of_the_title() {
    let video = json!({"iso_639_1": "en", "name": "Trailer", "key": "k1", "site": "YouTube", "size": 1080, "type": "Trailer",
        "official": true, "published_at": "2011-01-01T00:00:00.000Z"});
    let (rig, tmdb) = rig(&[
        ("/3/movie/1001/videos", json!({"results": [video.clone()]})),
        ("/3/tv/1001/videos", json!({"results": [video]})),
    ]);
    for kind in [Kind::Movies, Kind::Series] {
        let videos = tmdb.videos(kind, 1001).unwrap();
        assert_eq!(
            (
                videos[0].key.as_str(),
                videos[0].kind.as_str(),
                videos[0].size
            ),
            ("k1", "Trailer", 1080)
        );
    }
    assert_eq!(
        rig.requests(),
        ["/3/movie/1001/videos", "/3/tv/1001/videos"]
    );
}
