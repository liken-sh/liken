use std::time::Duration;

use sqlite_client::rusqlite::types::Value;
use sqlite_clienttest::Database;

use super::*;
use crate::catalog::files::*;
use crate::catalog::franchises::*;
use crate::catalog::items::*;
use crate::catalog::people::*;
use crate::catalog::runs::*;
use crate::catalog::table::{Stored, rows_of};
use crate::catalog::titles::*;
use crate::cells;
use crate::ending::EndNow;
use crate::log::Log;

const SCHEMA: &str = include_str!("../../../testdata/databases/catalog.sql");

pub(super) struct Opened {
    database: Database,
    pub(super) catalog: Catalog,
    _volume: tempfile::TempDir,
    _end: EndNow,
}

pub(super) fn opened() -> Opened {
    let (database, volume) = (Database::new(SCHEMA), tempfile::tempdir().unwrap());
    let (ending, end) = Ending::by_hand().unwrap();
    let catalog =
        Catalog::open(database.dir(), Some(&volume.path().join("marks")), &ending).unwrap();
    Opened {
        database,
        catalog,
        _volume: volume,
        _end: end,
    }
}

fn header(id: &str) -> Header {
    Header {
        id: id.to_owned(),
        kind: "movies".to_owned(),
        path: format!("{id} (1982)"),
        title: "The Long Survey & \"Return\"".to_owned(),
        sort_key: "Long Survey".to_owned(),
        slug: "the-long-survey-1982".to_owned(),
        released: "1982-05-01".to_owned(),
        added: 1_700_000_000,
        art: "poster.jpg".to_owned(),
        arts: vec!["poster.jpg".to_owned()],
        duration: 5400,
        nfo_facts: ",overview,".to_owned(),
    }
}

/// One row of every table that a walk or a Job writes, with a value in each column.
fn one_of_each() -> Vec<Row> {
    const LIBRARY: &str = "house/films";
    let text = |text: &str| text.to_owned();
    let body = MovieBody {
        plot: text("A crew maps a coast <for years>."),
        content_rating: text("PG"),
        tagline: text("No map is finished."),
        ratings: [(text("imdb"), 7.25), (text("themoviedb"), 8.0)].into(),
        provider_ids: [(text("tmdb"), text("1001"))].into(),
        ..MovieBody::default()
    };
    let series_body = SeriesBody {
        ratings: body.ratings.clone(),
        content_rating: text("PG"),
        tagline: text("Go."),
        ..Default::default()
    };
    let file = FileRow {
        path: text("a/a.mkv"),
        container: text("mkv"),
        video_codec: text("hevc"),
        audio_codec: text("aac"),
        width: 1920,
        height: 1080,
        size_bytes: 1,
        duration_ms: 2,
        bitrate: 3,
        probed: 4,
        trickplay: text("a/a.trickplay"),
        present: true,
        category: VIDEO,
        role: "primary",
        language: text("en"),
        modified: 5,
        arrived: 6,
        credits_chapter_ms: 7,
        intro_chapter_start_ms: 8,
        intro_chapter_end_ms: 9,
        dialogue: text("[]"),
        events: None,
        faceless_tail_ms: 10,
        items: vec![FileItem {
            item: text("movie:tmdb:1001"),
            part: 1,
            parts: 2,
        }],
    };
    let stream = StreamRow {
        path: text("a/a.mkv"),
        kind: text("video"),
        events: Some(3),
        active_top: Some(4),
        ..Default::default()
    };
    let mark = MarkRow {
        path: text("a/a.mkv"),
        kind: text("credits"),
        start: Some(1),
        confidence: Some(0.7),
        ..Default::default()
    };
    let dialogue = DialogueRow {
        path: text("a/a.mkv"),
        language: text("en"),
        text: text("a/a.srt"),
        source: FROM_SIDECAR,
        modified: 3,
    };
    let person = ContributorRow {
        path: text(".contributors/a/ada"),
        name: text("Ada"),
        headshot: true,
        ..Default::default()
    };
    let id = ContributorIdRow {
        path: person.path.clone(),
        scheme: text("tmdb"),
        id: text("9"),
    };
    let merge = ContributorMergeRow {
        path: text(".contributors/a/ada-2"),
        merged_into: person.path.clone(),
    };
    let credit = CreditRow {
        item: text("movie:tmdb:1001"),
        name: text("Ada"),
        part: text("actor"),
        ..Default::default()
    };
    let theme = ThemeRow {
        item: text("movie:tmdb:1001"),
        theme: text("sea"),
        kind: "movies",
        name: text("At sea"),
        season: true,
        score: 9,
        evidence: vec![ThemePoint {
            signal: "keyword",
            points: 9,
            detail: text("ship"),
        }],
    };
    let trailer = TrailerRow {
        item: text("movie:tmdb:1001"),
        provider: text("tmdb"),
        key: text("k"),
        ..Default::default()
    };
    let attempt = AttemptRow {
        item: text("movie:tmdb:1001"),
        fact: text("poster"),
        at: 5,
        result: text("found"),
        ..Default::default()
    };
    let franchise = FranchiseBody {
        calendar: Some(Calendar {
            unit: text("years"),
            ..Default::default()
        }),
        eras: vec![Era {
            name: text("Dawn"),
            from: -3.0,
            to: 0.5,
        }],
        ..Default::default()
    };
    let member = FranchiseMemberRow {
        franchise: text("franchise:sea"),
        position: 1,
        timed: true,
        time_from: -3.0,
        ..Default::default()
    };
    let part = FranchiseRunRow {
        franchise: text("franchise:sea"),
        position: 1,
        season: 2,
        episode: 3,
    };
    let run = RunRow {
        worker: text(SCAN),
        job: text("films-scan"),
        started: 3,
        ..Default::default()
    };
    let tally = TallyRow {
        worker: text(SCAN),
        metric: text("attempts"),
        value: 2.0,
        ..Default::default()
    };
    let alias = AliasRow {
        alias: text("movie:path:a"),
        item: text("movie:tmdb:1001"),
        source: identity::FROM_FOLDER,
    };

    let mut rows = vec![
        MovieRow {
            header: header("movie:tmdb:1001"),
            body,
            set_id: text("set:a"),
        }
        .row(LIBRARY),
        SetRow {
            header: header("set:a"),
        }
        .row(LIBRARY),
        SeriesRow {
            header: header("series:tvdb:2"),
            body: series_body,
        }
        .row(LIBRARY),
        EpisodeRow {
            header: header("episode:tvdb:2:s01e01"),
            season: 1,
            episode: 1,
            ..Default::default()
        }
        .row(LIBRARY),
        alias.row(LIBRARY),
        file.row(LIBRARY),
        stream.row(LIBRARY),
        mark.row(LIBRARY),
        dialogue.row(LIBRARY),
        person.row(LIBRARY),
        merge.row(LIBRARY),
        credit.row(LIBRARY),
        theme.row(LIBRARY),
        trailer.row(LIBRARY),
        attempt.row(LIBRARY),
        FranchiseRow {
            header: header("franchise:sea"),
            body: franchise,
        }
        .row(LIBRARY),
        member.row(LIBRARY),
        part.row(LIBRARY),
        run.row(LIBRARY),
        tally.row(LIBRARY),
    ];
    rows.extend(file.links(LIBRARY));
    rows.extend(id_rows(LIBRARY, &[id]));
    rows.extend(rows_of(
        LIBRARY,
        &genre_rows("movie:tmdb:1001", &[text("Drama")]),
    ));
    rows
}

#[test]
fn the_same_row_again_changes_nothing_and_another_value_does() {
    let opened = opened();
    let written = opened.catalog.write(one_of_each()).unwrap();
    assert!(written.changed());
    let tables: std::collections::BTreeSet<&str> =
        one_of_each().iter().map(|row| row.table().name).collect();
    assert_eq!(tables.len(), TABLES.len());

    assert!(
        !opened.catalog.write(one_of_each()).unwrap().changed(),
        "the second write changed a row"
    );

    for row in one_of_each() {
        for column in 0..row.table().columns.len() {
            let other = row.with_column(column, Value::Integer(77));
            let name = format!("{}.{}", row.table().name, row.table().columns[column]);
            let changed = opened
                .catalog
                .write(vec![other])
                .map(|written| written.changed());
            // The tables are strict, so a text column takes no number, and then a text is the other value.
            let changed = changed.or_else(|_| {
                opened
                    .catalog
                    .write(vec![row.with_column(column, Value::Text("~".to_owned()))])
                    .map(|written| written.changed())
            });
            assert!(changed.unwrap(), "{name}");
        }
    }
}

#[test]
fn a_row_is_marked_by_its_key() {
    let mut marks: Vec<String> = one_of_each().iter().filter_map(Row::mark).collect();
    marks.sort();
    let held: Vec<&str> = marks.iter().map(String::as_str).collect();
    assert_eq!(
        held,
        [
            "alias:movie:path:a",
            "attempt:movie:tmdb:1001\u{1f}poster",
            "contributor-alias:tmdb\u{1f}9",
            "contributor-id:.contributors/a/ada\u{1f}tmdb",
            "contributor-merge:.contributors/a/ada-2",
            "contributor:.contributors/a/ada",
            "credit:movie:tmdb:1001\u{1f}0",
            "dialogue:a/a.mkv\u{1f}en",
            "file:a/a.mkv",
            "franchise-member:franchise:sea\u{1f}1",
            "franchise-run:franchise:sea\u{1f}1\u{1f}2\u{1f}3",
            "genre:movie:tmdb:1001\u{1f}0",
            "item:episode:tvdb:2:s01e01",
            "item:franchise:sea",
            "item:movie:tmdb:1001",
            "item:series:tvdb:2",
            "item:set:a",
            "link:a/a.mkv\u{1f}movie:tmdb:1001",
            "theme:movie:tmdb:1001\u{1f}sea",
            "trailer:movie:tmdb:1001\u{1f}tmdb\u{1f}k",
        ]
    );
}

#[test]
fn a_body_has_only_what_the_file_says() {
    let opened = opened();
    opened.catalog.write(one_of_each()).unwrap();
    let bodies: Vec<String> = opened
        .catalog
        .column(
            "SELECT body FROM movies UNION ALL SELECT body FROM episodes",
            &[],
        )
        .unwrap();
    assert_eq!(
        bodies,
        [
            r#"{"plot":"A crew maps a coast \u003cfor years\u003e.","tagline":"No map is finished.","providerIds":{"tmdb":"1001"},"contentRating":"PG","ratings":{"imdb":7.25,"themoviedb":8}}"#,
            "{}"
        ]
    );
    let read: MovieBody = serde_json::from_str(&bodies[0]).unwrap();
    assert_eq!(json(&read), bodies[0]);
}

fn credits(names: &[(i64, &str)]) -> Vec<CreditRow> {
    let credit = |(billing, name): &(i64, &str)| CreditRow {
        item: "movie:tmdb:1".to_owned(),
        billing: *billing,
        name: (*name).to_owned(),
        ..Default::default()
    };
    names.iter().map(credit).collect()
}

#[test]
fn a_set_of_rows_is_replaced_in_place() {
    for (case, second, edits) in [
        ("the same", vec![(0, "ada"), (1, "bram"), (2, "cleo")], 0),
        ("one less in the middle", vec![(0, "ada"), (2, "cleo")], 1),
        ("the last moves up", vec![(0, "ada"), (1, "cleo")], 2),
        (
            "one more",
            vec![(0, "ada"), (1, "bram"), (2, "cleo"), (3, "dora")],
            1,
        ),
        ("none", vec![], 3),
    ] {
        let Opened { catalog, .. } = &opened();
        let first = credits(&[(0, "ada"), (1, "bram"), (2, "cleo")]);
        let other = CreditRow {
            item: "movie:tmdb:2".to_owned(),
            ..Default::default()
        };
        catalog.write(rows_of("films", &first)).unwrap();
        catalog.write(vec![other.row("films")]).unwrap();

        let second = credits(&second);
        let written = catalog
            .apply(&CREDITS.replace("films", "movie:tmdb:1", rows_of("films", &second)))
            .unwrap();

        assert_eq!(written.through - written.from, edits, "{case}");
        let held: Vec<String> = catalog
            .column(
                "SELECT name FROM credits WHERE item = 'movie:tmdb:1' ORDER BY billing",
                &[],
            )
            .unwrap();
        assert_eq!(
            held,
            second
                .iter()
                .map(|credit| credit.name.clone())
                .collect::<Vec<_>>(),
            "{case}"
        );
        assert_eq!(
            catalog
                .count(
                    "SELECT count(*) FROM credits WHERE item = 'movie:tmdb:2'",
                    &[]
                )
                .unwrap(),
            1
        );
    }
}

#[test]
fn a_trailer_is_named_by_its_provider_and_its_key() {
    let Opened { catalog, .. } = &opened();
    let trailer = |provider: &str, key: &str| TrailerRow {
        item: "movie:tmdb:1".to_owned(),
        provider: provider.to_owned(),
        key: key.to_owned(),
        ..Default::default()
    };
    catalog
        .write(rows_of(
            "films",
            &[trailer("tmdb", "a"), trailer("peertube", "b")],
        ))
        .unwrap();
    let second = rows_of("films", &[trailer("tmdb", "a"), trailer("tmdb", "b")]);
    let written = catalog
        .apply(&TRAILERS.replace("films", "movie:tmdb:1", second))
        .unwrap();
    assert_eq!(written.through - written.from, 2);
}

#[test]
fn the_sets_of_a_file_go_with_its_rows() {
    let Opened { catalog, .. } = &opened();
    let video = |path: &str| FileRow {
        path: path.to_owned(),
        category: VIDEO,
        ..Default::default()
    };
    let stream = |path: &str, ordinal| StreamRow {
        path: path.to_owned(),
        ordinal,
        ..Default::default()
    };
    let mark = |path: &str, ordinal| MarkRow {
        path: path.to_owned(),
        ordinal,
        ..Default::default()
    };
    let text = |path: &str, language: &str| DialogueRow {
        path: path.to_owned(),
        language: language.to_owned(),
        ..Default::default()
    };
    let files = [video("a"), video("b")];
    let write = |streams: &[StreamRow], marks: &[MarkRow], texts: &[DialogueRow]| {
        catalog.apply(&replace_streams("films", streams)).unwrap();
        catalog
            .apply(&replace_marks("films", &files, marks))
            .unwrap();
        catalog
            .apply(&replace_dialogue("films", &files, texts))
            .unwrap();
    };
    write(
        &[stream("a", 0), stream("a", 1), stream("b", 0)],
        &[mark("a", 0), mark("b", 0)],
        &[text("a", "en"), text("b", "en")],
    );
    // A file with no stream in the list keeps those it had, because no probe has read it.
    write(&[stream("a", 0)], &[mark("a", 0)], &[text("a", "de")]);

    let held = |sql: &str| catalog.column::<String>(sql, &[]).unwrap();
    assert_eq!(
        held("SELECT path || ordinal FROM streams ORDER BY 1"),
        ["a0", "b0"]
    );
    assert_eq!(held("SELECT path || ordinal FROM marks ORDER BY 1"), ["a0"]);
    assert_eq!(
        held("SELECT path || language FROM dialogue ORDER BY 1"),
        ["ade"]
    );
}

/// The estimates and the places that a model found have ordinals below 0, and no walk reads them.
#[test]
fn a_walk_keeps_the_marks_that_others_made() {
    let Opened { catalog, .. } = &opened();
    let files = [FileRow {
        path: "a".to_owned(),
        category: VIDEO,
        ..Default::default()
    }];
    let mark = |ordinal| MarkRow {
        path: "a".to_owned(),
        ordinal,
        ..Default::default()
    };
    let made_by_others = [-3, -2, -1].map(|ordinal| mark(ordinal).row("films"));
    catalog.write(made_by_others.to_vec()).unwrap();
    let held = || {
        let ordinals = "SELECT ordinal FROM marks ORDER BY ordinal";
        catalog.column::<i64>(ordinals, &[]).unwrap()
    };

    for (marks, wanted) in [
        (vec![mark(0), mark(1)], vec![-3, -2, -1, 0, 1]),
        (vec![mark(0)], vec![-3, -2, -1, 0]),
        (vec![], vec![-3, -2, -1]),
    ] {
        let walked = replace_marks("films", &files, &marks);
        catalog.apply(&walked).unwrap();
        assert_eq!(held(), wanted);
    }
}

#[test]
fn an_id_of_two_people_leads_to_the_shorter_path() {
    let id = |path: &str| ContributorIdRow {
        path: path.to_owned(),
        scheme: "tmdb".to_owned(),
        id: "9".to_owned(),
    };
    let leads_to = |writes: &[&str], gone: Option<&str>| {
        let Opened { catalog, .. } = &opened();
        for path in writes {
            catalog.write(id_rows("films", &[id(path)])).unwrap();
        }
        if let Some(path) = gone {
            let delete = Statement::new(
                CONTRIBUTOR_IDS.delete(1),
                cells!["films".to_owned(), path.to_owned()],
            );
            catalog.apply(&[delete]).unwrap();
            catalog
                .write(id_rows("films", &[id("ada-tmdb-9")]))
                .unwrap();
        }
        catalog
            .column::<String>("SELECT path FROM contributor_aliases", &[])
            .unwrap()
    };
    assert_eq!(leads_to(&["ada", "ada-tmdb-9"], None), ["ada"]);
    assert_eq!(leads_to(&["ada-tmdb-9", "ada"], None), ["ada"]);
    assert_eq!(leads_to(&["ada"], Some("ada")), ["ada-tmdb-9"]);
}

#[test]
fn a_row_can_go_in_only_where_there_is_none() {
    let Opened { catalog, .. } = &opened();
    let person = |name: &str| ContributorRow {
        path: "ada".to_owned(),
        name: name.to_owned(),
        ..Default::default()
    };
    for name in ["Ada", "Somebody"] {
        let Statement { params, .. } = person(name).row("films").into();
        catalog
            .apply(&[Statement::new(CONTRIBUTORS.insert_new(), params)])
            .unwrap();
    }
    assert_eq!(
        catalog
            .column::<String>("SELECT name FROM contributors", &[])
            .unwrap(),
        ["Ada"]
    );
}

#[test]
fn a_job_that_began_in_another_copy_fails() {
    let opened = opened();
    let second = Duration::from_secs(1);
    opened.catalog.same_copy().unwrap();
    opened.catalog.catch_up(second).unwrap();
    opened.catalog.same_copy().unwrap();

    opened.database.agent().change_site();
    let error = opened.catalog.same_copy().unwrap_err();
    assert!(error.contains("has to start again"), "{error}");
    // Another container of the same Job finds the note of the first one.
    assert!(opened.catalog.catch_up(second).is_err());
}

#[test]
fn a_finished_run_comes_after_the_rows_are_safe() {
    let opened = opened();
    let (log, lines) = Log::in_memory();
    let run = RunRow {
        worker: SCAN.to_owned(),
        job: "films-scan".to_owned(),
        finished: 9,
        ..Default::default()
    };
    let hand_off = |within| handoff::hand_off(&opened.catalog, "films", &run, &log, within);
    let finished = || {
        opened
            .catalog
            .count("SELECT count(*) FROM runs", &[])
            .unwrap()
    };

    opened.database.agent().hold();
    let error = hand_off(Duration::from_millis(30)).unwrap_err();
    assert!(
        error.starts_with(
            "the rows of the scan run of films-scan are not safe on other nodes after 0s"
        ),
        "{error}"
    );
    assert_eq!(finished(), 0);

    opened.database.agent().release();
    hand_off(Duration::from_secs(5)).unwrap();
    assert_eq!((finished(), lines.take().len()), (1, 0));
}

#[test]
fn a_mark_moves_only_forward() {
    let opened = opened();
    let marks = opened.catalog.marks().unwrap();
    let held = || {
        opened
            .catalog
            .column::<i64>("SELECT epoch FROM seen ORDER BY id", &[])
            .unwrap()
    };
    let hour = 3_600_000_000_000;
    marks.mark(&["a".to_owned(), "b".to_owned()], 5).unwrap();
    marks.mark(&["a".to_owned()], 3).unwrap();
    marks.mark(&["b".to_owned()], 7).unwrap();
    marks.mark(&["c".to_owned()], hour).unwrap();
    assert_eq!(held(), [5, 7, hour]);
    marks.begin(7).unwrap();
    assert_eq!(held(), [5, 7]);
    marks.end(6).unwrap();
    assert_eq!(held(), [7]);
}
