use super::*;
use crate::catalog::files::{FileItem, StreamRow};
use crate::catalog::items::{MovieBody, MovieRow};
use crate::catalog::people::ContributorIdRow;
use crate::catalog::titles::{GenreRow, TrailerRow};
use crate::facts::testing::Rig;

const FILM: &str = "movie:tmdb:1";
const VIDEO: &str = "One (2001)/One.mkv";
const PERSON: &str = ".contributors/to/tod-harker";

fn film(title: &str) -> MovieRow {
    let header = Header {
        id: FILM.into(),
        kind: "movies".into(),
        path: "One (2001)".into(),
        title: title.into(),
        ..Header::default()
    };
    MovieRow {
        header,
        ..MovieRow::default()
    }
}

fn file(path: &str, category: &'static str, role: &'static str) -> FileRow {
    FileRow {
        path: path.into(),
        category,
        role,
        present: true,
        items: vec![FileItem {
            item: FILM.into(),
            ..FileItem::default()
        }],
        ..FileRow::default()
    }
}

fn trailer(item: &str, key: &str) -> TrailerRow {
    TrailerRow {
        item: item.into(),
        provider: "tmdb".into(),
        key: key.into(),
        ..TrailerRow::default()
    }
}

/// A catalog with the rows of a walk, before a fact wrote the folder.
fn seeded(rig: &Rig) {
    let library = "house/films";
    let mut rows = vec![
        film("The title of the walk").row(library),
        file(VIDEO, files::VIDEO, "primary").row(library),
    ];
    rows.extend(
        [
            trailer(FILM, "gone"),
            trailer(FILM, "kept"),
            trailer("movie:tmdb:2", "other"),
        ]
        .map(|row| row.row(library)),
    );
    rows.push(
        ContributorRow {
            path: PERSON.into(),
            name: "Tod Harker".into(),
            ..ContributorRow::default()
        }
        .row(library),
    );
    rig.work().catalog.write(rows).unwrap();
}

fn written(fact: Fact, rows: &Rows) -> Rig {
    let rig = Rig::new(Kind::Movies);
    seeded(&rig);
    rig.work().write_own_rows(fact, rows).unwrap();
    rig
}

#[test]
fn a_fact_of_the_nfo_file_writes_only_its_own_columns() {
    let mut film = film("The title of the file");
    film.header.nfo_facts = ",overview,".into();
    film.body = MovieBody {
        plot: "A keeper watches the ice.".into(),
        ..MovieBody::default()
    };
    let genres = vec![GenreRow {
        item: FILM.into(),
        rank: 0,
        genre: "Drama".into(),
    }];
    let rig = written(
        Fact::Overview,
        &Rows {
            movies: vec![film],
            genres,
            ..Rows::default()
        },
    );
    let found = rig.column(
        "SELECT title || '|' || nfo_facts || '|' || json_extract(body, '$.plot') FROM movies",
    );
    assert_eq!(
        found,
        ["The title of the walk|,overview,|A keeper watches the ice."]
    );
    assert_eq!(rig.column("SELECT genre FROM genres"), ["Drama"]);
}

#[test]
fn the_probe_writes_what_it_read_of_the_file_and_its_streams() {
    let mut video = file(VIDEO, files::VIDEO, "primary");
    (
        video.video_codec,
        video.width,
        video.probed,
        video.size_bytes,
    ) = ("h264".into(), 1920, 7, 99);
    let streams = vec![StreamRow {
        path: VIDEO.into(),
        kind: "video".into(),
        codec: "h264".into(),
        ..StreamRow::default()
    }];
    let mut film = film("One");
    film.header.duration = 5_400;
    let rig = written(
        Fact::Probe,
        &Rows {
            movies: vec![film],
            files: vec![video],
            streams,
            ..Rows::default()
        },
    );
    let found = rig.column(
        "SELECT video_codec || '|' || width || '|' || probed || '|' || size_bytes FROM files",
    );
    assert_eq!(found, ["h264|1920|7|0"]);
    assert_eq!(
        rig.column("SELECT ordinal || '|' || kind || '|' || codec FROM streams"),
        ["0|video|h264"]
    );
    assert_eq!(rig.column("SELECT duration FROM movies"), ["5400"]);
}

#[test]
fn a_picture_has_a_row_and_is_in_the_lists_of_its_title() {
    let poster = "One (2001)/poster.jpg";
    let mut film = film("One");
    (film.header.art, film.header.arts) = (poster.into(), vec![poster.into()]);
    let files = vec![
        file(poster, files::IMAGE, "poster"),
        file(VIDEO, files::VIDEO, "primary"),
    ];
    let rig = written(
        Fact::Poster,
        &Rows {
            movies: vec![film],
            files,
            ..Rows::default()
        },
    );
    assert_eq!(
        rig.column("SELECT path || '|' || role FROM files WHERE type = 'image'"),
        [format!("{poster}|poster")]
    );
    assert_eq!(
        rig.column("SELECT art || '|' || arts FROM movies"),
        [format!("{poster}|[\"{poster}\"]")]
    );
}

#[test]
fn a_trailer_that_its_provider_dropped_goes() {
    let rows = Rows {
        movies: vec![film("One")],
        trailers: vec![trailer(FILM, "kept")],
        ..Rows::default()
    };
    let rig = written(Fact::Trailer, &rows);
    let found = rig.column("SELECT item || '|' || key FROM trailers ORDER BY item, key");
    assert_eq!(found, ["movie:tmdb:1|kept", "movie:tmdb:2|other"]);
}

#[test]
fn a_fact_about_a_person_writes_the_dates_and_the_ids() {
    let person = ContributorRow {
        path: PERSON.into(),
        born: "1961-03-14".into(),
        ..ContributorRow::default()
    };
    let id = ContributorIdRow {
        path: PERSON.into(),
        scheme: "tmdb".into(),
        id: "4031".into(),
    };
    let rig = written(
        Fact::ContributorIds,
        &Rows {
            contributors: vec![person],
            contributor_ids: vec![id],
            ..Rows::default()
        },
    );
    assert_eq!(
        rig.column("SELECT name || '|' || born || '|' || headshot FROM contributors"),
        ["Tod Harker|1961-03-14|0"]
    );
    assert_eq!(
        rig.column("SELECT scheme || '|' || id FROM contributor_aliases"),
        ["tmdb|4031"]
    );
}

#[test]
fn rows_that_the_catalog_refuses_are_an_error() {
    let rig = Rig::new(Kind::Movies);
    rig.database
        .connect()
        .execute_batch("DROP TABLE movies")
        .unwrap();
    let rows = Rows {
        movies: vec![film("One")],
        ..Rows::default()
    };
    assert!(rig.work().write_own_rows(Fact::Overview, &rows).is_err());
}
