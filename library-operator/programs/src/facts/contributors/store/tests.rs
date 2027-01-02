use serde_json::json;
use volume::names::Kind;

use super::*;
use crate::facts::testing::Rig;

fn person(name: &str, ids: &[(&str, &str)]) -> CreditedPerson {
    let ids = ids
        .iter()
        .map(|(scheme, id)| ((*scheme).to_owned(), (*id).to_owned()));
    CreditedPerson {
        name: name.to_owned(),
        ids: Ids(ids.collect()),
    }
}

/// A library with one person in its catalog.
fn rig() -> Rig {
    let rig = Rig::new(Kind::Movies)
        .with("LIBRARY_SOURCES", "tmdb")
        .with("TMDB_TOKEN", "k");
    rig.write(
        ".contributors/to/tod-harker/contributor.yaml",
        "name: Tod Harker\nids: {imdb: nm9000158, tmdb: 4031, wikidata: Q999001}\n",
    );
    rig.walk();
    rig
}

fn found_by_imdb(rig: &Rig, imdb: &str, tmdb: i64) {
    rig.answer(
        &format!("/3/find/{imdb}"),
        &json!({"movie_results": [], "person_results": [{"id": tmdb}]}),
    );
}

#[test]
fn the_folder_of_a_person_has_their_name() {
    let id = [("tmdb", "9608")];
    for (name, ids, want) in [
        ("Oren Tally", &id[..], Some(".contributors/or/oren-tally")),
        ("Renée Solberg", &[], Some(".contributors/re/renee-solberg")),
        (
            "Tobias Arden-Wyle, Jr.",
            &[],
            Some(".contributors/to/tobias-arden-wyle-jr"),
        ),
        ("山田 花子", &id, Some(".contributors/tm/tmdb-9608")),
        ("山田 花子", &[], None),
        ("Q", &[], Some(".contributors/q/q")),
        ("J Ro", &[], Some(".contributors/j-/j-ro")),
    ] {
        assert_eq!(
            directory(&slug_of(name, &person(name, ids).ids)).as_deref(),
            want,
            "{name}"
        );
    }
}

#[test]
fn a_credit_finds_its_entry_by_an_id_before_the_name() {
    for (name, ids, want) in [
        (
            "Theodore Harker",
            ("tmdb", "4031"),
            ".contributors/to/tod-harker",
        ),
        (
            "Theodore Harker",
            ("imdb", "nm9000158"),
            ".contributors/to/tod-harker",
        ),
        (
            "Theodore Harker",
            ("wikidata", "Q999001"),
            ".contributors/to/tod-harker",
        ),
        (
            "Theodore Harker",
            ("imdb", "nm9999999"),
            ".contributors/to/tod-harker",
        ),
        (
            "Tod Harker",
            ("imdb", "nm7777777"),
            ".contributors/to/tod-harker-tmdb-992",
        ),
    ] {
        let rig = rig();
        found_by_imdb(&rig, "nm9999999", 4031);
        found_by_imdb(&rig, "nm7777777", 992);
        assert_eq!(path_of(&rig.work(), &person(name, &[ids])), want, "{ids:?}");
    }
}

#[test]
fn a_new_entry_has_the_id_that_was_found() {
    let rig = rig();
    found_by_imdb(&rig, "nm9000031", 9031);
    let work = rig.work();
    for _ in 0..2 {
        assert_eq!(
            path_of(&work, &person("Oren Tally", &[("imdb", "nm9000031")])),
            ".contributors/or/oren-tally"
        );
    }
    let entry = rig.read(".contributors/or/oren-tally/contributor.yaml");
    assert_eq!(
        entry,
        "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031}\n"
    );
    assert_eq!(rig.requests().len(), 1);
}

#[test]
fn a_credit_follows_a_merge() {
    let rig = rig();
    rig.write(
        ".contributors/th/theodore-harker/contributor.yaml",
        "mergedInto: .contributors/to/tod-harker\n",
    );
    let work = rig.work();
    assert_eq!(
        path_of(&work, &person("Theodore Harker", &[])),
        ".contributors/to/tod-harker"
    );
    assert_eq!(
        entry_that_stays(&work, ".contributors/th/theodore-harker").as_deref(),
        Some(".contributors/to/tod-harker")
    );
}

#[test]
fn two_merges_in_a_circle_end() {
    let rig = rig();
    rig.write(
        ".contributors/on/one/contributor.yaml",
        "mergedInto: .contributors/tw/two\n",
    );
    rig.write(
        ".contributors/tw/two/contributor.yaml",
        "mergedInto: .contributors/on/one\n",
    );
    assert_eq!(entry_that_stays(&rig.work(), ".contributors/on/one"), None);
}

#[test]
fn an_id_whose_entry_left_the_volume_falls_back_to_the_name() {
    let rig = rig();
    std::fs::remove_dir_all(rig.root().join(".contributors/to/tod-harker")).unwrap();
    let path = path_of(&rig.work(), &person("Theodore Harker", &[("tmdb", "4031")]));
    assert_eq!(path, ".contributors/th/theodore-harker");
}

#[test]
fn a_second_person_with_a_name_has_an_id_in_the_path() {
    let rig = rig();
    let work = rig.work();
    let other = person("Tod Harker", &[("tmdb", "992")]);
    assert_eq!(
        path_of(&work, &other),
        ".contributors/to/tod-harker-tmdb-992"
    );
    rig.write(
        ".contributors/to/tod-harker-tmdb-992/contributor.yaml",
        "name: Tod Harker\nids: {tmdb: 1}\n",
    );
    std::fs::remove_dir_all(rig.root().join(".contributors/to/tod-harker")).unwrap();
    rig.write(
        ".contributors/to/tod-harker/contributor.yaml",
        "name: Tod Harker\nids: {tmdb: 4031}\n",
    );
    assert_eq!(
        path_of(&work, &person("Tod Harker", &[("tmdb", "993")])),
        ".contributors/to/tod-harker-tmdb-993"
    );
}

#[test]
fn an_entry_without_an_id_is_the_same_person() {
    let rig = rig();
    let entry = "name: Oren Tally\n";
    rig.write(".contributors/or/oren-tally/contributor.yaml", entry);
    let path = path_of(&rig.work(), &person("Oren Tally", &[("tmdb", "9031")]));
    assert_eq!(path, ".contributors/or/oren-tally");
    assert_eq!(
        rig.read(".contributors/or/oren-tally/contributor.yaml"),
        entry
    );
}

#[test]
fn a_request_that_fails_falls_back_to_the_name() {
    let rig = rig();
    rig.answer_with("/3/find/nm9000031", 500, b"down");
    let path = path_of(&rig.work(), &person("Oren Tally", &[("imdb", "nm9000031")]));
    let entry = rig.read(&format!("{path}/contributor.yaml"));
    assert_eq!(entry, "name: Oren Tally\nids: {imdb: nm9000031}\n");
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("could not find the TMDb id of nm9000031"),
        "{lines}"
    );
}

#[test]
fn a_store_that_takes_no_write_leaves_the_credit_without_an_entry() {
    let rig = Rig::new(Kind::Movies);
    rig.write(".contributors", "a file where the folder has to be");
    assert!(path_of(&rig.work(), &person("山田 花子", &[])).is_empty());
    path_of(&rig.work(), &person("Oren Tally", &[]));
    let lines = rig.lines().join("\n");
    assert!(
        lines.contains("could not write the entry of the person"),
        "{lines}"
    );
}

#[test]
fn the_name_of_an_id_comes_from_the_entry() {
    let rig = rig();
    let work = rig.work();
    assert_eq!(
        name_of(&work, "imdb", "nm9000158").as_deref(),
        Some("Tod Harker")
    );
    assert_eq!(name_of(&work, "imdb", "nm1"), None);
}

#[test]
fn every_recorded_name_has_the_same_folder() {
    let ids = Ids::from([("imdb", "nm9000031"), ("tmdb", "9031")]);
    for recorded in crate::facts::recorded::names().titles {
        let folder = |ids: &Ids| directory(&slug_of(&recorded.text, ids)).unwrap_or_default();
        let want = (recorded.folder.clone(), recorded.folder_with_an_id.clone());
        assert_eq!(
            (folder(&Ids::default()), folder(&ids)),
            want,
            "{:?}",
            recorded.text
        );
    }
}
