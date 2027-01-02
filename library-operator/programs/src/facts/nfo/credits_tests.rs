//! The credits of a title in its ledger, in the billing, and in the entries of its people.

use serde_json::json;
use volume::names::Kind;

use super::RUNS;
use crate::catalog::table::Statement;
use crate::cells;
use crate::facts::testing::Rig;

const LEDGER: &str = "Winter Harbour (2011)/.liken/credits.yaml";
const BILLING: &str = "Winter Harbour (2011)/.liken/billing.yaml";
const ADA: &str = ".contributors/ad/ada-ferris";
const ILSE: &str = ".contributors/il/ilse-marr";

/// A film whose credits TMDb gave.
fn credited() -> Rig {
    let rig = Rig::new(Kind::Movies)
        .with("LIBRARY_SOURCES", "tmdb")
        .with("TMDB_TOKEN", "token");
    rig.write(
        "Winter Harbour (2011)/movie.nfo",
        "<movie>\n  <title>Winter Harbour</title>\n  <uniqueid type=\"tmdb\">11</uniqueid>\n</movie>\n",
    );
    rig.walk();
    rig.answer(
        "/3/movie/11/credits",
        &json!({
            "cast": [{"id": 1, "name": "Ada Ferris", "character": "Keeper", "order": 0}],
            "crew": [
                {"id": 2, "name": "Ilse Marr", "job": "Director", "department": "Directing"},
                {"id": 3, "name": "Tom Reeve", "job": "Editor", "department": "Editing"},
            ],
        }),
    );
    rig.run(RUNS, "credits").unwrap();
    rig
}

#[test]
fn the_people_get_entries_and_the_whole_crew_is_in_the_billing() {
    let rig = credited();
    let ledger = rig.read(LEDGER);
    for path in [ADA, ILSE] {
        assert!(
            ledger.contains(&format!("contributor: {path}\n")),
            "{ledger}"
        );
        assert!(rig.has(path));
    }
    assert!(rig.read(BILLING).contains("name: Tom Reeve\n"));
    assert!(!ledger.contains("Tom Reeve"));
    assert_eq!(
        rig.column("SELECT part || ' ' || name FROM credits ORDER BY part"),
        ["actor Ada Ferris", "director Ilse Marr"]
    );
    assert_eq!(rig.results("credits"), ["movie:tmdb:11 found"]);
}

/// The entry of the actor is now that of the director, because somebody found that they are one
/// person.
#[test]
fn a_credit_follows_an_entry_that_was_merged() {
    let rig = credited();
    rig.write(
        &format!("{ADA}/contributor.yaml"),
        &format!("mergedInto: {ILSE}\n"),
    );
    let work = rig.work();
    let merged = Statement::new(
        "INSERT INTO contributor_merges (library, path, merged_into) VALUES (?, ?, ?)",
        cells![work.library.clone(), ADA.to_owned(), ILSE.to_owned()],
    );
    work.catalog.apply(&[merged]).unwrap();
    rig.run(RUNS, "credits").unwrap();
    assert!(!rig.read(LEDGER).contains(ADA));
    assert_eq!(
        rig.column("SELECT DISTINCT contributor FROM credits"),
        [ILSE]
    );
    assert!(rig.lines().iter().any(|line| {
        line.ends_with("moved the credits of 1 of the 1 titles that named a merged entry")
    }));
}
