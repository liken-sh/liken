// The themes as the local catalog answers them: the strips of a season, the
// walls behind them, the subgenres of a day, and the catalogs that hold
// no theme.

use super::*;
use crate::catalog::draw::Date;
use crate::catalog::pool::Kind;
use crate::catalog::season::{self, Season};
use crate::catalog::theme::Theme;
use crate::catalog::{Answer, GenreSort, Order, SeasonSort, SubgenreEntry};
use crate::screens::home::{self, Block, Home, Row, Strip};
use crate::screens::{Screen, Step};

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
    LocalCatalog::new(path).with_seasons(seasons())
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
    let mut untold = LocalCatalog::new(&path);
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

// Four films with the row of one subgenre each, and the same four with one
// genre. The later film of each pair is the weaker member, and one film has no
// date.
fn a_subgenre_and_a_genre(path: &Path) {
    let films = [
        ("d", "1994-05-01", 9),
        ("b", "", 20),
        ("c", "2003-02-01", 4),
        ("a", "1994-05-01", 4),
    ];
    for (id, released, score) in films {
        insert_added_movie(path, FILMS, id, released, 0);
        insert_genre(path, FILMS, id, 0, "Crime");
        insert_theme(path, (FILMS, id, "movies"), ("heists", "Heists", 0), score);
    }
}

fn heists(sort: Sort) -> Query {
    Query::Subgenre {
        theme: Theme {
            slug: "heists".into(),
            name: "Heists".into(),
        },
        sort,
    }
}

#[test]
fn the_pool_holds_the_genres_and_no_theme() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    a_subgenre_and_a_genre(&path);

    let names: Vec<String> = source(&path)
        .pool(TODAY)
        .into_iter()
        .map(|candidate| candidate.name)
        .collect();

    assert_eq!(names, ["Crime"]);
}

#[test]
fn a_subgenre_reads_newest_first_the_way_a_genre_does() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_subgenre_and_a_genre(&path);
    let mut source = source(&path);
    let genre = |sort| Query::Genre {
        name: "Crime".into(),
        order: Order::Released,
        sort,
    };

    let newest = source.wall(&heists(Sort::Newest));

    assert_eq!(ids(&newest), ["c", "a", "d", "b"]);
    assert_eq!(newest.slots, source.wall(&genre(GenreSort::Leads)).slots);
    for sort in [
        Sort::Newest,
        Sort::Oldest,
        Sort::Highest,
        Sort::Lowest,
        Sort::Title,
    ] {
        assert_eq!(
            source.wall(&heists(sort)).slots,
            source.wall(&genre(GenreSort::By(sort))).slots,
            "{sort:?}"
        );
    }
}

#[test]
fn the_strip_of_a_subgenre_and_its_wall_are_in_one_order() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_subgenre_and_a_genre(&path);
    let mut source = source(&path);

    let page = home::read(&mut source, TODAY, &[], &[]);

    let strip = page
        .blocks
        .iter()
        .filter_map(Block::strip)
        .find(|strip| strip.heading == "Heists")
        .unwrap();
    let items: Vec<&str> = strip.items.iter().map(|item| item.id.as_str()).collect();
    let Row::Query(query) = &strip.row else {
        panic!("a strip of a subgenre reads a query");
    };
    assert_eq!(items, ["c", "a", "d", "b"]);
    assert_eq!(items, ids(&source.wall(&query.all_titles())));
    assert_eq!(query.sort_word(), Some("Newest"));
}

// One film of a subgenre.
fn insert_member(path: &Path, id: &str, released: &str, theme: (&str, &str)) {
    insert_added_movie(path, FILMS, id, released, 0);
    insert_theme(path, (FILMS, id, "movies"), (theme.0, theme.1, 0), 4);
}

fn posters(entry: &SubgenreEntry) -> Vec<(&str, &str)> {
    entry
        .art
        .iter()
        .map(|(library, art)| (library.as_str(), art.as_str()))
        .collect()
}

#[test]
fn every_subgenre_has_its_count_and_its_newest_posters_in_name_order() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_december(&path);
    insert_member(&path, "old", "1950", ("zz-first", "Alibis"));
    insert_member(&path, "new", "2001", ("zz-first", "Alibis"));
    insert_member(&path, "one", "1960", ("aa-last", "Vaults"));
    insert_series(&path, SHOWS, "caper", "The Caper", "caper");
    insert_theme(
        &path,
        (SHOWS, "caper", "series"),
        ("zz-first", "Alibis", 0),
        4,
    );

    let entries = source(&path).subgenres();

    let shown: Vec<(&str, &str, u64)> = entries
        .iter()
        .map(|entry| (&*entry.theme.slug, &*entry.theme.name, entry.titles))
        .collect();
    assert_eq!(shown, [("zz-first", "Alibis", 3), ("aa-last", "Vaults", 1)]);
    assert_eq!(
        posters(&entries[0]),
        [(SHOWS, "caper.jpg"), (FILMS, "new.jpg"), (FILMS, "old.jpg")]
    );
    assert_eq!(posters(&entries[1]), [(FILMS, "one.jpg")]);
}

// The scan can write the row of a theme before the title that it names.
#[test]
fn a_subgenre_with_no_title_yet_is_not_in_the_row() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    insert_theme(&path, (FILMS, "late", "movies"), ("heists", "Heists", 0), 4);

    assert!(source(&path).subgenres().is_empty());
}

#[test]
fn a_poster_is_on_the_tile_of_one_subgenre_only() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    insert_member(&path, "both", "2001", ("alibis", "Alibis"));
    insert_theme(&path, (FILMS, "both", "movies"), ("vaults", "Vaults", 0), 4);
    insert_member(&path, "one", "1960", ("vaults", "Vaults"));

    let entries = source(&path).subgenres();

    assert_eq!(posters(&entries[0]), [(FILMS, "both.jpg")]);
    assert_eq!(posters(&entries[1]), [(FILMS, "one.jpg")]);
}

#[test]
fn a_tile_has_the_four_newest_posters_and_counts_a_film_without_one() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    for year in 1980..2000 {
        insert_member(
            &path,
            &format!("of-{year}"),
            &year.to_string(),
            ("vaults", "Vaults"),
        );
    }
    insert_member(&path, "bare", "2020", ("vaults", "Vaults"));
    Connection::open(&path)
        .unwrap()
        .execute("UPDATE movies SET art = '' WHERE id = 'bare'", ())
        .unwrap();

    let entries = source(&path).subgenres();

    assert_eq!(entries[0].titles, 21);
    assert_eq!(
        posters(&entries[0]),
        [
            (FILMS, "of-1999.jpg"),
            (FILMS, "of-1998.jpg"),
            (FILMS, "of-1997.jpg"),
            (FILMS, "of-1996.jpg"),
        ]
    );
}

// A subgenre of one film is too small for a strip of the day.
#[test]
fn the_page_has_every_subgenre_between_the_genres_and_the_franchises() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_subgenre_and_a_genre(&path);
    insert_member(&path, "one", "1960", ("vaults", "Vaults"));
    let mut source = source(&path);

    let page = home::read(&mut source, TODAY, &[], &[]);

    let strips: Vec<&Strip> = page.blocks.iter().filter_map(Block::strip).collect();
    let [.., genres, strip, franchises] = &strips[..] else {
        panic!("the page ends with three rows");
    };
    assert_eq!(
        (&genres.row, &strip.row, &franchises.row),
        (&Row::Genres, &Row::Subgenres, &Row::Franchises)
    );
    let items: Vec<(&str, &str)> = strip
        .items
        .iter()
        .map(|item| (item.caption.as_str(), item.under.as_str()))
        .collect();
    assert_eq!(strip.heading, "Subgenres");
    assert_eq!(items, [("Heists", "4 titles"), ("Vaults", "1 title")]);
    assert!(strip.last.is_none());
}

#[test]
fn a_select_on_a_subgenre_opens_its_wall() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_subgenre_and_a_genre(&path);
    let mut source = source(&path);
    let mut home = Home::open(&mut source, &[], &[]);
    home.focus = home
        .blocks
        .iter()
        .position(|block| {
            block
                .strip()
                .is_some_and(|strip| strip.row == Row::Subgenres)
        })
        .unwrap();

    assert!(!home.prefetches());
    let Step::Open(Screen::Wall(wall)) = home.key("enter", &mut source) else {
        panic!("a subgenre opens a wall");
    };
    assert_eq!(wall.slots.query, heists(Sort::Newest));
    assert_eq!(wall.heading, "Heists · 4 movies");
}

// The kinds of the strips a day has, down the page, with the empty ones left
// out.
fn kinds(source: &mut LocalCatalog, today: Date) -> Vec<Kind> {
    strips(source, today)
        .into_iter()
        .filter(|(_, items)| *items > 0)
        .filter_map(|(row, _)| match row {
            Row::Query(query) => Kind::of(&query),
            _ => None,
        })
        .collect()
}

#[test]
fn the_page_puts_the_other_strips_of_the_day_between_its_four_subgenres() {
    let dir = TempDir::new().unwrap();
    let path = fixture(&dir);
    a_subgenre_and_a_genre(&path);
    for id in ["a", "b", "c", "d"] {
        for slug in ["road", "spies", "courtroom", "time-travel"] {
            insert_theme(&path, (FILMS, id, "movies"), (slug, slug, 0), 4);
        }
        insert_genre(&path, FILMS, id, 1, "Drama");
        insert_genre(&path, FILMS, id, 2, "Mystery");
    }
    let mut source = source(&path);

    for day in 1..=28 {
        let today = Date { day, ..TODAY };
        assert_eq!(
            kinds(&mut source, today),
            [
                Kind::Subgenre,
                Kind::Genre,
                Kind::Subgenre,
                Kind::Genre,
                Kind::Subgenre,
                Kind::Genre,
                Kind::Subgenre,
            ]
        );
    }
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
    let mut source = LocalCatalog::new(&path).with_seasons(seasons);

    let page = home::read(&mut source, TODAY, &[], &[]);

    let first = page.blocks.iter().find_map(Block::strip).unwrap();
    assert_eq!((first.heading.as_str(), first.items.len()), ("Winter", 5));
    assert!(source.pool(TODAY).is_empty());
}
