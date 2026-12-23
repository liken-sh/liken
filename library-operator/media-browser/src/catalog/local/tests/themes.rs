// The themes as the local catalog answers them: the strips of a season, the
// walls behind them, the subgenres in the pool, and the catalogs that hold
// no theme.

use super::*;
use crate::catalog::draw::Date;
use crate::catalog::season::{self, Season};
use crate::catalog::theme::Theme;
use crate::catalog::{Answer, SeasonSort};
use crate::screens::home::{self, Block, Row};

const FILMS: &str = "default/films";
const SHOWS: &str = "default/shows";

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

fn seasons() -> Vec<Season> {
    season::parse(r#"[{"theme":"christmas","name":"Christmas","from":"12-01","to":"12-26"}]"#)
}

// One row of a theme, for an item of this kind.
fn insert_theme(path: &Path, row: (&str, &str, &str), theme: (&str, &str, i64), score: i64) {
    let (library, item, kind) = row;
    let (slug, name, season) = theme;
    Connection::open(path)
        .unwrap()
        .execute(
            "INSERT INTO themes (library, item, theme, kind, name, season, score) \
             VALUES (?, ?, ?, ?, ?, ?, ?)",
            (library, item, slug, kind, name, season, score),
        )
        .unwrap();
}

const CHRISTMAS: (&str, &str, i64) = ("christmas", "Christmas", 1);

// Five films, a series, and four episodes of Christmas, each a point
// stronger than the one before it. Every film has a backdrop.
fn a_december(path: &Path) {
    for number in 0..5 {
        let id = format!("film-{number}");
        insert_added_movie(path, FILMS, &id, "1990", 0);
        insert_theme(path, (FILMS, &id, "movies"), CHRISTMAS, 4 + number);
        insert_file(
            path,
            FILMS,
            &format!("{id}/fanart.jpg"),
            &id,
            "image",
            "backdrop",
        );
    }
    insert_series_page(path, SHOWS, "serial", "2004", "{}");
    insert_theme(path, (SHOWS, "serial", "series"), CHRISTMAS, 20);
    for number in 1..=4 {
        let id = format!("episode-{number}");
        insert_episode(path, SHOWS, &id, "serial", 1, number);
        insert_theme(path, (SHOWS, &id, "episodes"), CHRISTMAS, 4 + number);
    }
}

fn ids(answer: &Answer) -> Vec<&str> {
    answer.slots.iter().map(|slot| slot.id.as_str()).collect()
}

fn source(path: &Path) -> LocalCatalog {
    LocalCatalog::new(path, NO_AGENT).with_seasons(seasons())
}

// The page of one day, as the row and the item count of each strip.
fn strips(source: &mut LocalCatalog, today: Date) -> Vec<(Row, usize)> {
    home::read(source, today, &[], &[])
        .blocks
        .iter()
        .filter_map(Block::strip)
        .map(|strip| (strip.row.clone(), strip.items.len()))
        .collect()
}

#[test]
fn a_season_leads_the_strips_of_the_page_and_the_banner() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);

    let page = home::read(&mut source(&path), TODAY, &[], &[]);

    let headings: Vec<&str> = page
        .blocks
        .iter()
        .filter_map(Block::strip)
        .map(|strip| strip.heading.as_str())
        .collect();
    assert_eq!(
        headings[..4],
        [
            "Christmas",
            "Christmas episodes",
            "Recently released",
            "Recently added"
        ]
    );
    let films = page.blocks.iter().find_map(Block::strip).unwrap();
    assert_eq!(films.items.len(), 6);
    let Block::Banner(banner) = &page.blocks[0] else {
        panic!("the page starts with the banner");
    };
    let leads = &banner.titles[0].item.id;
    let first = films.items.iter().find(|item| item.kind == "movies");
    assert_eq!(leads, &first.unwrap().id);
}

#[test]
fn a_day_out_of_season_draws_no_strip_of_one() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    let march = Date {
        year: 2027,
        month: 3,
        day: 3,
    };

    let seasonal = |strips: Vec<(Row, usize)>| {
        strips
            .into_iter()
            .filter(|(row, _)| {
                matches!(
                    row,
                    Row::Query(Query::Season { .. } | Query::SeasonEpisodes { .. })
                )
            })
            .count()
    };
    assert_eq!(seasonal(strips(&mut source(&path), TODAY)), 2);
    assert_eq!(seasonal(strips(&mut source(&path), march)), 0);
    let mut untold = LocalCatalog::new(&path, NO_AGENT);
    assert_eq!(seasonal(strips(&mut untold, TODAY)), 0);
}

#[test]
fn the_wall_of_a_season_reads_strongest_first_with_its_counts() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    let picked = Query::Season {
        theme: christmas(),
        sort: SeasonSort::Picked(TODAY),
    };

    let wall = picked.all_titles();
    let answer = source(&path).wall(&wall);

    assert_eq!(
        ids(&answer),
        ["serial", "film-4", "film-3", "film-2", "film-1", "film-0"]
    );
    let counts = Counts::of(answer.slots.iter().map(|slot| slot.kind.as_str()));
    assert_eq!(
        wall.heading(&answer.name, counts),
        "Christmas · 5 movies, 1 series"
    );
    assert_eq!(source(&path).wall(&picked).slots.len(), 6);
}

#[test]
fn an_episode_of_a_season_has_its_series_and_its_still_on_the_strip_and_on_the_wall() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    Connection::open(&path)
        .unwrap()
        .execute("UPDATE episodes SET art = '' WHERE id = 'episode-3'", ())
        .unwrap();
    let strip = Query::SeasonEpisodes {
        theme: christmas(),
        picked: Some(TODAY),
    };

    let mut source = source(&path);
    let mut picked = source.wall(&strip);
    let wall = source.wall(&strip.all_titles());

    assert_eq!(
        ids(&wall),
        ["episode-4", "episode-3", "episode-2", "episode-1"]
    );
    let series = source.series(SHOWS, "serial").unwrap();
    for slot in &wall.slots {
        let place = slot.episode.as_ref().expect("an episode names its series");
        assert_eq!(
            (place.series.as_str(), &place.name),
            ("serial", &series.title)
        );
        assert_eq!(place.season, 1);
    }
    // The episode with no still of its own has the art of its series.
    let art: Vec<&str> = wall.slots.iter().map(|slot| slot.art.as_str()).collect();
    assert_eq!(
        art,
        [
            "episode-4.jpg",
            "serial.jpg",
            "episode-2.jpg",
            "episode-1.jpg"
        ]
    );
    picked.slots.sort_by(|one, other| other.id.cmp(&one.id));
    assert_eq!(picked.slots, wall.slots);
}

#[test]
fn the_pool_holds_a_subgenre_and_never_a_season() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    for number in 0..4 {
        let id = format!("film-{number}");
        insert_theme(&path, (FILMS, &id, "movies"), ("heists", "Heists", 0), 4);
    }

    let mut source = source(&path);
    let names: Vec<String> = source
        .pool(TODAY)
        .into_iter()
        .map(|candidate| candidate.name)
        .collect();

    assert_eq!(names, ["Heists"]);
}

// The strip has the order of the wall behind it, and only the wall's cards
// lead with the rating, because only the wall's button names the order.
#[test]
fn a_subgenre_reads_highest_rated_first_and_its_strip_shows_no_rating() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    let connection = Connection::open(&path).unwrap();
    for (number, rating) in [6.0, 8.0, 7.0, 9.0].into_iter().enumerate() {
        let id = format!("film-{number}");
        insert_theme(&path, (FILMS, &id, "movies"), ("heists", "Heists", 0), 4);
        connection
            .execute("UPDATE movies SET rating = ? WHERE id = ?", (rating, &id))
            .unwrap();
    }

    let mut source = source(&path);
    let query = source.pool(TODAY).remove(0).query;
    let wall = source.wall(&query);
    let page = home::read(&mut source, TODAY, &[], &[]);

    assert_eq!(ids(&wall), ["film-3", "film-1", "film-2", "film-0"]);
    assert!(wall.slots.iter().all(|slot| slot.score.is_some()));
    let strip = page
        .blocks
        .iter()
        .filter_map(Block::strip)
        .find(|strip| strip.heading == "Heists")
        .unwrap();
    assert_eq!(strip.items[0].id, "film-3");
    assert!(strip.items.iter().all(|item| item.score.is_none()));
}

// An agent on an older schema has no themes table. The page reads as it did
// before there were themes, and the connection stays open.
#[test]
fn a_catalog_with_no_themes_table_draws_the_rest_of_the_page() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    Connection::open(&path)
        .unwrap()
        .execute_batch("DROP TABLE themes")
        .unwrap();

    let mut source = source(&path);
    let page = home::read(&mut source, TODAY, &[], &[]);

    assert!(source.themes().is_empty());
    assert!(source.connection.is_some());
    let added = page
        .blocks
        .iter()
        .filter_map(Block::strip)
        .find(|strip| strip.heading == "Recently added")
        .unwrap();
    assert!(!added.items.is_empty());
}

// The same holds for the column of the rating, which the reads of a theme
// sort by.
#[test]
fn a_catalog_with_no_rating_column_still_draws_the_season() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    Connection::open(&path)
        .unwrap()
        .execute_batch(
            "DROP INDEX movies_library_rating; DROP INDEX series_library_rating; \
             ALTER TABLE movies DROP COLUMN rating; ALTER TABLE series DROP COLUMN rating;",
        )
        .unwrap();

    let drawn = strips(&mut source(&path), TODAY);

    assert!(matches!(drawn[0], (Row::Query(Query::Season { .. }), 6)));
}

// The reader thread reads the page through a source of its own.
#[test]
fn the_source_of_the_reader_thread_knows_the_seasons() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    let mut source = source(&path);

    let mut reader = source.reader().unwrap();
    let page = home::read(&mut *reader, TODAY, &[], &[]);

    let first = page.blocks.iter().find_map(Block::strip).unwrap();
    assert_eq!(first.heading, "Christmas");
}

// Four episodes with a backdrop behind their series, and one film that came
// out this month: the strip of the episodes is first on the page, and the
// banner starts with the film.
#[test]
fn the_episodes_of_a_season_give_the_banner_no_title() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    insert_series_page(&path, SHOWS, "serial", "2004", "{}");
    insert_file(
        &path,
        SHOWS,
        "serial/fanart.jpg",
        "serial",
        "image",
        "backdrop",
    );
    for number in 1..=4 {
        let id = format!("episode-{number}");
        insert_episode(&path, SHOWS, &id, "serial", 1, number);
        insert_theme(&path, (SHOWS, &id, "episodes"), CHRISTMAS, 4);
    }
    insert_added_movie(&path, FILMS, "film", "2026-12-10", 0);
    insert_file(&path, FILMS, "film/fanart.jpg", "film", "image", "backdrop");

    let page = home::read(&mut source(&path), TODAY, &[], &[]);

    let strips: Vec<&str> = page
        .blocks
        .iter()
        .filter_map(Block::strip)
        .filter(|strip| !strip.items.is_empty())
        .map(|strip| strip.heading.as_str())
        .collect();
    assert_eq!(strips[0], "Christmas episodes");
    let Block::Banner(banner) = &page.blocks[0] else {
        panic!("the page starts with the banner");
    };
    assert_eq!(banner.titles[0].item.id, "film");
}

// The rows of a theme can come in before the titles they name. The season
// they belong to has no strip to show yet, and the longer one does.
#[test]
fn a_season_whose_titles_are_not_in_yet_gives_way_to_the_next() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    for number in 0..5 {
        let id = format!("film-{number}");
        insert_added_movie(&path, FILMS, &id, "1990", 0);
        insert_theme(&path, (FILMS, &id, "movies"), ("winter", "Winter", 1), 4);
        let late = format!("late-{number}");
        insert_theme(&path, (FILMS, &late, "movies"), CHRISTMAS, 4);
        insert_theme(&path, (FILMS, &late, "movies"), ("heists", "Heists", 0), 4);
        insert_theme(&path, (SHOWS, &late, "episodes"), CHRISTMAS, 4);
    }
    let seasons = season::parse(
        r#"[{"theme":"christmas","name":"Christmas","from":"12-01","to":"12-26"},
            {"theme":"winter","name":"Winter","from":"12-01","to":"02-28"}]"#,
    );
    let mut source = LocalCatalog::new(&path, NO_AGENT).with_seasons(seasons);

    let page = home::read(&mut source, TODAY, &[], &[]);

    let first = page.blocks.iter().find_map(Block::strip).unwrap();
    assert_eq!((first.heading.as_str(), first.items.len()), ("Winter", 5));
    assert!(source.pool(TODAY).is_empty());
}
