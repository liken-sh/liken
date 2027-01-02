//! How a ledger and the files of a person change on a volume.

use std::fs;
use std::path::{Path, PathBuf};

use tempfile::{TempDir, tempdir};
use volume::ledger::{AlternateTitle, Attempt, Item, Mark, Probe};
use volume::{
    Billing, Contributor, Error, Ids, Names, Time, Volume, content_hash, read_contributor,
    read_ledger,
};

fn volume() -> Volume {
    Volume::new("movies-enrich")
}

fn at() -> Time {
    Time::parse("2026-09-02T14:00:00Z").unwrap()
}

fn attempt(path: &str, result: &str) -> Attempt {
    Attempt {
        path: path.into(),
        at: at(),
        result: result.into(),
        ..Attempt::default()
    }
}

/// The folder of a title with one ledger.
fn with_ledger(fact: &str, text: &str) -> (TempDir, PathBuf) {
    let dir = tempdir().unwrap();
    let ledger = dir.path().join(format!(".liken/{fact}.yaml"));
    fs::create_dir(dir.path().join(".liken")).unwrap();
    fs::write(&ledger, text).unwrap();
    (dir, ledger)
}

fn names_in(directory: &Path) -> Vec<String> {
    let entries = fs::read_dir(directory).unwrap();
    entries
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .collect()
}

#[test]
fn a_folder_without_a_ledger_has_an_empty_one() {
    let dir = tempdir().unwrap();

    assert_eq!(
        read_ledger(dir.path(), "identity").unwrap(),
        volume::Ledger::default()
    );
}

#[test]
fn an_update_writes_the_ledger_of_a_new_title() {
    let dir = tempdir().unwrap();

    volume()
        .update_ledger(dir.path(), "identity", |ledger| {
            ledger.note_item(Item {
                path: ".".into(),
                id: Ids::from([("tmdb", "1001")]),
                reason: "title and year".into(),
                written: at(),
                ..Item::default()
            });
            ledger.note_attempt(attempt(".", "found"));
        })
        .unwrap();

    let text = fs::read_to_string(dir.path().join(".liken/identity.yaml")).unwrap();
    assert_eq!(
        text,
        "items:\n    - path: .\n      id: {tmdb: 1001}\n      reason: title and year\n      \
         written: 2026-09-02T14:00:00Z\nattempts:\n    - path: .\n      \
         at: 2026-09-02T14:00:00Z\n      result: found\n"
    );
}

#[test]
fn a_later_record_takes_the_place_of_the_one_at_its_path() {
    let dir = tempdir().unwrap();
    for result in ["error", "found"] {
        volume()
            .update_ledger(dir.path(), "overview", |ledger| {
                ledger.note_attempt(attempt("a", result));
                ledger.note_attempt(attempt("b", "found"));
            })
            .unwrap();
    }

    let ledger = read_ledger(dir.path(), "overview").unwrap();

    assert_eq!(
        ledger.attempts,
        [attempt("a", "found"), attempt("b", "found")]
    );
    assert!(ledger.attempted_since("a", at().unix()));
    assert!(!ledger.attempted_since("a", at().unix() + 1));
    assert!(!ledger.attempted_since("c", 0));
}

#[test]
fn a_field_that_this_version_does_not_know_keeps_the_file() {
    let text = "items:\n  - path: .\n    later: {deep: 1}\nnewer: [1]\n";
    let (dir, path) = with_ledger("overview", text);

    let error = volume()
        .update_ledger(dir.path(), "overview", |ledger| ledger.items.clear())
        .unwrap_err();
    let check = volume().check_ledger(dir.path(), "overview");

    assert!(matches!(&error, Error::Unknown { file, fields }
        if file == "overview.yaml" && fields.len() == 2));
    assert!(matches!(check, Err(Error::Unknown { .. })));
    assert_eq!(fs::read_to_string(&path).unwrap(), text);
    assert_eq!(names_in(path.parent().unwrap()), ["overview.yaml"]);
    assert_eq!(read_ledger(dir.path(), "overview").unwrap().items.len(), 1);
}

#[test]
fn an_error_says_what_was_refused() {
    let (dir, _) = with_ledger("color", "items:\n  - newer: 1\n");
    let volume = volume();
    let path = dir.path().join("film.mkv");

    let unknown = volume.update_ledger(dir.path(), "color", |_| {});
    let refused = volume.remove_temporary(&path);
    let other = Error::other("the disk is full");

    assert_eq!(
        unknown.unwrap_err().to_string(),
        "refusing to write color.yaml: it has fields that this version does not know: newer"
    );
    let refused = refused.unwrap_err().to_string();
    assert!(refused.starts_with(&format!("refusing to remove {}", path.display())));
    assert!(!other.not_found());
    assert!(std::error::Error::source(&Error::Raced(path)).is_none());
}

// Somebody can also write a ledger by hand.
#[test]
fn the_values_that_a_field_refuses() {
    for text in [
        "credits: [{order: many}]",
        "credits: [{order: [1]}]",
        "titles: [{original: maybe}]",
        "probes: [{duration: long}]",
        "files: [{at: soon}]",
        "items: [{path: {a: 1}}]",
        "items: [{path: !!binary g!CA}]",
        "items: [{path: *name}]",
        "items: [{<<: {path: a}}]",
        "items: {path: a}",
    ] {
        let read = volume::Ledger::parse(text.as_bytes(), "x");
        assert!(
            matches!(read, Err(Error::Yaml { line: 1, .. })),
            "{text}: {read:?}"
        );
    }
}

#[test]
fn a_ledger_that_is_no_yaml_keeps_its_bytes() {
    let text = "items:\n  - path: a\nitems: [oh: {: no\n";
    let (dir, path) = with_ledger("identity", text);

    read_ledger(dir.path(), "identity").unwrap_err();
    let error = volume()
        .update_ledger(dir.path(), "identity", |_| {})
        .unwrap_err();

    assert!(error.to_string().contains("of identity.yaml: "), "{error}");
    assert_eq!(fs::read_to_string(&path).unwrap(), text);
}

#[test]
fn the_records_of_files_that_are_gone_leave_a_ledger_about_files() {
    let dir = tempdir().unwrap();
    fs::write(dir.path().join("a.mkv"), "video").unwrap();
    let paths = ["a.mkv", "gone.mkv", ".", "", "Extras/gone.mkv"];
    let all = |ledger: &mut volume::Ledger| {
        for path in paths {
            ledger.note_attempt(attempt(path, "found"));
            ledger.note_probe(Probe {
                path: path.into(),
                ..Probe::default()
            });
            ledger.marks.push(Mark {
                path: path.into(),
                ..Mark::default()
            });
        }
    };

    volume().update_ledger(dir.path(), "probe", all).unwrap();
    volume().update_ledger(dir.path(), "overview", all).unwrap();

    let kept = |fact| {
        let ledger = read_ledger(dir.path(), fact).unwrap();
        assert_eq!(ledger.probes.len(), ledger.attempts.len());
        assert_eq!(ledger.marks.len(), ledger.attempts.len());
        let paths = ledger.attempts.into_iter().map(|attempt| attempt.path);
        paths.collect::<Vec<_>>()
    };
    assert_eq!(kept("probe"), ["a.mkv", ".", "", "Extras/gone.mkv"]);
    assert_eq!(kept("overview"), paths);
}

#[test]
fn a_check_leaves_nothing_behind() {
    let dir = tempdir().unwrap();

    volume().check_ledger(dir.path(), "appearances").unwrap();

    assert_eq!(names_in(&dir.path().join(".liken")), Vec::<String>::new());
}

#[test]
fn ids_and_names_grow_like_the_lists_that_they_are() {
    let mut ids: Ids = [("tmdb".to_owned(), "1".to_owned())].into_iter().collect();
    ids.insert("imdb".into(), "tt1".into());
    let mut names = Names::from(vec!["tmdb".to_owned()]);
    names.push("omdb".into());

    assert_eq!(ids, Ids::from([("imdb", "tt1"), ("tmdb", "1")]));
    assert!(!names.is("tmdb") && names.has("tmdb") && names.has("omdb") && !names.has("imdb"));
}

#[test]
fn an_item_of_another_tool_is_not_our_own() {
    let item = |provider: &str, written| Item {
        path: provider.into(),
        provider: Names::one(provider),
        written,
        ..Item::default()
    };
    let mut ledger = volume::Ledger::default();
    ledger.note_item(item("tmdb", at()));
    ledger.note_item(item("existing", at()));
    ledger.note_item(item("omdb", Time::default()));

    assert!(ledger.wrote_item("tmdb"));
    assert!(!ledger.wrote_item("existing"));
    assert!(!ledger.wrote_item("omdb"));
    assert!(!ledger.wrote_item("none"));
}

// The writer of Go puts a mark before such a text that its own reader then takes
// for a fault, so the text is in quotes here.
#[test]
fn each_text_reads_back_as_it_was() {
    for title in [
        "\n",
        " one\ntwo",
        "\none",
        "\n\n one\n",
        "one\n\n",
        " ",
        "\t",
        "<<",
        "a\r\nb",
        "🎬\n",
    ] {
        let ledger = volume::Ledger {
            alternate_titles: vec![AlternateTitle {
                title: title.into(),
                ..AlternateTitle::default()
            }],
            ..volume::Ledger::default()
        };

        let text = ledger.to_yaml();

        let read = volume::Ledger::parse(text.as_bytes(), "titles");
        assert_eq!(read.unwrap(), ledger, "{title:?} in:\n{text}");
    }
}

#[test]
fn an_id_that_looks_like_another_value_keeps_its_text() {
    for id in [".inf", "-.INF", ".nan", "2024-05-01", "007", "tt1", "12"] {
        let ids = Ids::from([("other", id)]);
        let contributor = Contributor {
            ids,
            ..Contributor::default()
        };

        let read = Contributor::parse(contributor.to_yaml().as_bytes()).unwrap();

        assert_eq!(read, contributor);
    }
}

#[test]
fn an_id_in_quotes_keeps_its_zeros_in_a_ledger() {
    let text = "items:\n    - path: .\n      id: {tmdb: \"007\"}\n";

    let read = volume::Ledger::parse(text.as_bytes(), "identity").unwrap();

    assert_eq!(read.item_at(".").unwrap().id, Ids::from([("tmdb", "007")]));
    assert_eq!(read.to_yaml(), text);
}

#[test]
fn the_file_of_a_person_reads_back() {
    let dir = tempdir().unwrap();
    let path = dir.path().join("contributor.yaml");
    assert!(read_contributor(&path).unwrap().is_none());
    fs::write(&path, "name: Jo Doe\nids: {imdb: nm1}\nmine: 1\n").unwrap();

    let (read, bytes) = read_contributor(&path).unwrap().unwrap();

    assert_eq!(
        (read.name.as_str(), read.ids.get("imdb")),
        ("Jo Doe", Some(&"nm1".to_owned()))
    );
    assert!(matches!(
        Contributor::parse_for_update(&bytes),
        Err(Error::Unknown { .. })
    ));
    assert_eq!(
        content_hash(b"abc"),
        "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
    );
    let billing = Billing::parse(b"billing:\n  - name: Jo Doe\n").unwrap();
    assert_eq!(billing.billing[0].name, "Jo Doe");
}

// Old shares have names in other encodings. An earlier release wrote such a name
// of a file in base 64. The other files of the folder keep their facts.
#[test]
fn a_file_name_that_is_not_utf_8_leaves_the_other_entries_of_its_folder() {
    let ledger = volume::Ledger::parse(
        b"items: [{path: !!binary Y2Fm6S5ta3Y=, duration: 60}, {path: plain.mkv, duration: 61}]",
        "probe",
    )
    .unwrap();

    let paths: Vec<&str> = ledger.items.iter().map(|item| item.path.as_str()).collect();
    assert_eq!(paths, ["caf\u{fffd}.mkv", "plain.mkv"]);
}

// The name of a folder is in no ledger, so a title in a folder with such a name
// has its facts like any other.
#[test]
fn a_folder_name_that_is_not_utf_8_has_a_ledger() {
    use std::os::unix::ffi::OsStrExt;
    let root = tempfile::tempdir().unwrap();
    let folder = root
        .path()
        .join(std::ffi::OsStr::from_bytes(b"Caf\xe9 (1971)"));
    std::fs::create_dir(&folder).unwrap();
    let volume = Volume::new("films-scan-1-nfo");

    volume
        .update_ledger(&folder, "overview", |ledger| {
            ledger.note_attempt(Attempt {
                path: ".".into(),
                result: "found".into(),
                ..Attempt::default()
            });
        })
        .unwrap();

    let ledger = volume::read_ledger(&folder, "overview").unwrap();
    assert_eq!(ledger.attempt_at(".").unwrap().result, "found");
    let held = std::fs::read_dir(folder.join(".liken")).unwrap().count();
    assert_eq!(held, 1, "a temporary file stayed");
}
