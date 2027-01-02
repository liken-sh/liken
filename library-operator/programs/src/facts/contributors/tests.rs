use std::time::Duration;

use serde_json::{Value, json};
use volume::names::Kind;
use volume::{content_hash, read_ledger};

use super::*;
use crate::facts::testing::Rig;

const DAY: Duration = Duration::from_secs(24 * 60 * 60);

const OREN: &str = ".contributors/or/oren-tally";
const PERSON: &str = "/3/person/9031";
const IDS: &str = "/3/person/9031/external_ids";
const PICTURE: &str = "picture";

fn rig() -> Rig {
    Rig::new(Kind::Movies).with("TMDB_TOKEN", "k")
}

fn entry(rig: &Rig, path: &str, content: &str) {
    rig.write(&format!("{path}/{}", store::FILE), content);
}

/// The entry that a credit made, and a TMDb that knows the person.
fn with_oren(content: &str) -> Rig {
    let rig = rig();
    entry(&rig, OREN, content);
    rig.walk();
    rig.answer(PERSON, &person("1961-03-14", "", "An actor.", "/tally.jpg"));
    rig.answer(
        IDS,
        &json!({"imdb_id": "nm9000031", "wikidata_id": "Q9000031"}),
    );
    rig.answer_with("/t/p/h632/tally.jpg", 200, PICTURE.as_bytes());
    rig
}

fn person(birthday: &str, deathday: &str, biography: &str, profile: &str) -> Value {
    json!({"id": 9031, "name": "Oren Tally", "biography": biography, "birthday": birthday, "deathday": deathday,
        "profile_path": profile})
}

fn ledger(rig: &Rig, path: &str, fact: &str) -> volume::Ledger {
    read_ledger(&rig.root().join(path), fact).unwrap()
}

fn result_of(rig: &Rig, path: &str, fact: &str) -> Option<String> {
    ledger(rig, path, fact)
        .attempt_at(SELF)
        .map(|attempt| attempt.result.clone())
}

fn held(rig: &Rig, path: &str) -> String {
    rig.read(&format!("{path}/{}", store::FILE))
}

#[test]
fn the_ids_and_the_dates_go_into_the_entry() {
    let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
    rig.run(RUNS, "contributor.ids").unwrap();
    let want = "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031, wikidata: Q9000031}\nborn: \"1961-03-14\"\n";
    assert_eq!(held(&rig, OREN), want);
    let ledger = ledger(&rig, OREN, "contributor.ids");
    assert_eq!(
        ledger.item_at(SELF).unwrap().wrote,
        content_hash(want.as_bytes())
    );
    assert_eq!(ledger.attempt_at(SELF).unwrap().result, result::FOUND);
    assert_eq!(rig.column("SELECT born FROM contributors"), ["1961-03-14"]);
    assert_eq!(
        rig.column("SELECT scheme || id FROM contributor_ids ORDER BY 1"),
        ["imdbnm9000031", "tmdb9031", "wikidataQ9000031"]
    );
    assert_eq!(rig.requests(), [PERSON, IDS]);
}

// The write keeps the fields that the file is known to have, and no others.
#[test]
fn an_entry_with_a_field_of_a_person_gets_its_ids_too() {
    let rig = with_oren("# by hand\nname: Oren Tally\nids: {tmdb: 9031}\nnickname: none\n");
    rig.run(RUNS, "contributor.ids").unwrap();
    assert_eq!(
        held(&rig, OREN),
        "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031, wikidata: Q9000031}\nborn: \"1961-03-14\"\n"
    );
}

#[test]
fn a_death_has_the_day_on_which_it_was_found() {
    let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
    rig.answer(PERSON, &person("1925-05-31", "2020-01-30", "", ""));
    rig.answer(IDS, &json!({"tvrage_id": 4021}));
    rig.run(RUNS, "contributor.ids").unwrap();
    let want = "name: Oren Tally\nids: {tmdb: 9031, tvrage: 4021}\nborn: \"1925-05-31\"\ndied: \"2020-01-30\"\n\
                diedFound: \"2026-12-01\"\n";
    assert_eq!(held(&rig, OREN), want);
}

#[test]
fn an_entry_that_a_person_edited_stays() {
    let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
    rig.run(RUNS, "contributor.ids").unwrap();
    rig.requests();
    let edited = "name: Oren Tally\nids: {tmdb: 9031}\n";
    entry(&rig, OREN, edited);
    rig.walk();
    rig.clock.pass(200 * DAY);
    rig.run(RUNS, "contributor.ids").unwrap();
    assert_eq!(held(&rig, OREN), edited);
    assert!(rig.requests().is_empty());
    assert_eq!(
        result_of(&rig, OREN, "contributor.ids").as_deref(),
        Some(result::FIGHT)
    );
}

#[test]
fn an_entry_with_only_an_id_of_imdb_finds_the_other() {
    for (people, want) in [
        (json!([{"id": 9031, "name": "Oren Tally"}]), result::FOUND),
        (json!([]), result::NOTHING),
    ] {
        let rig = with_oren("name: Oren Tally\nids: {imdb: nm9000031}\n");
        rig.answer(
            "/3/find/nm9000031",
            &json!({"movie_results": [], "person_results": people}),
        );
        rig.run(RUNS, "contributor.ids").unwrap();
        assert_eq!(
            result_of(&rig, OREN, "contributor.ids").as_deref(),
            Some(want)
        );
        assert_eq!(
            held(&rig, OREN).contains("tmdb: 9031"),
            want == result::FOUND
        );
    }
    let rig = with_oren("name: Oren Tally\nids: {imdb: nm9000031}\n");
    rig.answer_with("/3/find/nm9000031", 401, b"no");
    rig.run(RUNS, "contributor.ids").unwrap();
    assert_eq!(
        result_of(&rig, OREN, "contributor.ids").as_deref(),
        Some(result::ERROR)
    );
}

const FILES: [(&str, &str, &str); 2] = [
    ("contributor.biography", store::BIOGRAPHY, "An actor.\n"),
    ("contributor.headshot", store::HEADSHOT, PICTURE),
];

#[test]
fn a_file_goes_beside_the_entry_where_there_is_none() {
    for (fact, file, want) in FILES {
        let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
        rig.run(RUNS, fact).unwrap();
        assert_eq!(rig.read(&format!("{OREN}/{file}")), want);
        let ledger = ledger(&rig, OREN, fact);
        assert!(ledger.item_at(SELF).unwrap().provider.is("tmdb"));
        assert_eq!(ledger.attempt_at(SELF).unwrap().result, result::FOUND);
        assert!(
            rig.work()
                .gap(Fact::ContributorBiography)
                .unwrap()
                .is_empty()
                == (fact == "contributor.biography")
        );
    }
}

#[test]
fn a_file_that_somebody_deleted_is_made_again() {
    for (fact, file, want) in FILES {
        let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
        rig.run(RUNS, fact).unwrap();
        rig.walk_everything();
        rig.requests();
        rig.run(RUNS, fact).unwrap();
        assert!(rig.requests().is_empty(), "{fact}");

        let path = format!("{OREN}/{file}");
        std::fs::remove_file(rig.root().join(&path)).unwrap();
        rig.walk_everything();
        rig.run(RUNS, fact).unwrap();

        assert_eq!(rig.read(&path), want);
    }
}

#[test]
fn a_file_that_a_person_kept_stays() {
    for (fact, file, _) in FILES {
        let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
        // The catalog doesn't know of it yet.
        rig.write(&format!("{OREN}/{file}"), "the file of a person");
        rig.run(RUNS, fact).unwrap();
        assert_eq!(rig.read(&format!("{OREN}/{file}")), "the file of a person");
        assert!(rig.requests().is_empty());
        assert!(
            ledger(&rig, OREN, fact)
                .item_at(SELF)
                .unwrap()
                .provider
                .is(EXISTING)
        );
    }
}

#[test]
fn an_attempt_that_wrote_nothing_says_why() {
    let (ids, biography, headshot) = (
        "contributor.ids",
        "contributor.biography",
        "contributor.headshot",
    );
    for (fact, refused, status, want) in [
        (ids, PERSON, 401, result::ERROR),
        (ids, IDS, 500, result::ERROR),
        (ids, PERSON, 404, result::NOTHING),
        (ids, IDS, 404, result::NOTHING),
        (biography, PERSON, 500, result::ERROR),
        (biography, PERSON, 404, result::NOTHING),
        (headshot, PERSON, 500, result::ERROR),
        (headshot, PERSON, 404, result::NOTHING),
        (headshot, "/t/p/h632/tally.jpg", 500, result::ERROR),
    ] {
        let before = "name: Oren Tally\nids: {tmdb: 9031}\n";
        let rig = with_oren(before);
        rig.answer_with(refused, status, b"no");
        rig.run(RUNS, fact).unwrap();
        assert_eq!(
            result_of(&rig, OREN, fact).as_deref(),
            Some(want),
            "{fact} {refused} {status}"
        );
        assert_eq!(held(&rig, OREN), before);
    }
}

#[test]
fn a_person_of_whom_tmdb_knows_nothing_is_a_miss() {
    for fact in [
        "contributor.ids",
        "contributor.biography",
        "contributor.headshot",
    ] {
        let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
        rig.answer(PERSON, &json!({"id": 9031, "birthday": null, "deathday": null, "biography": " ", "profile_path": null}));
        rig.answer(IDS, &json!({"imdb_id": null}));
        rig.run(RUNS, fact).unwrap();
        assert_eq!(
            result_of(&rig, OREN, fact).as_deref(),
            Some(result::NOTHING),
            "{fact}"
        );
        rig.clock.pass(20 * DAY);
        rig.requests();
        rig.run(RUNS, fact).unwrap();
        assert!(rig.requests().is_empty(), "{fact}");
    }
}

#[test]
fn a_file_that_cannot_be_read_asks_nobody() {
    for (path, content) in [
        ("contributor.yaml", "name: [Oren Tally\n"),
        (".liken/contributor.ids.yaml", "items: ["),
    ] {
        let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
        rig.write(&format!("{OREN}/{path}"), content);
        rig.run(RUNS, "contributor.ids").unwrap();
        assert!(rig.requests().is_empty(), "{path}");
        let lines = rig.lines().join("\n");
        assert!(lines.contains("could not read"), "{lines}");
    }
}

#[test]
fn a_fact_about_people_needs_a_key() {
    let rig = Rig::new(Kind::Movies);
    for fact in [
        "contributor.ids",
        "contributor.biography",
        "contributor.headshot",
    ] {
        let failure = rig.run(RUNS, fact).unwrap_err();
        assert_eq!(
            failure,
            format!("TMDB_TOKEN is empty, and the {fact} fact cannot ask a provider without it")
        );
    }
}

#[test]
fn a_job_for_one_folder_leaves_the_people() {
    let rig = with_oren("name: Oren Tally\nids: {tmdb: 9031}\n");
    rig.write("The Signal (2014)/The Signal (2014).mkv", "video");
    let rig = rig.with("SCAN_PATHS", "[\"The Signal (2014)\"]");
    let work = rig.work();
    assert!(!work.in_scope(OREN));
    rig.run_with(&work, RUNS, "contributor.biography").unwrap();
    assert!(rig.requests().is_empty());
}

// --- The merge, which runs after the ids.

const OTHER: &str = ".contributors/or/oren-tally-imdb-nm9000031";

fn two_entries_of_one_person() -> Rig {
    let rig = rig();
    entry(&rig, OREN, "name: Oren Tally\nids: {tmdb: 9031}\n");
    entry(
        &rig,
        OTHER,
        "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031}\nborn: \"1961-03-14\"\n",
    );
    rig.write(&format!("{OTHER}/{}", store::BIOGRAPHY), "An actor.\n");
    rig.write(&format!("{OTHER}/{}", store::HEADSHOT), PICTURE);
    rig.walk();
    rig
}

fn merge(rig: &Rig) {
    merge::run(&rig.work()).unwrap();
}

#[test]
fn two_entries_with_one_id_become_one() {
    let rig = two_entries_of_one_person();
    merge(&rig);
    let want = "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031}\nborn: \"1961-03-14\"\n";
    assert_eq!(held(&rig, OREN), want);
    assert_eq!(
        rig.read(&format!("{OREN}/{}", store::BIOGRAPHY)),
        "An actor.\n"
    );
    assert_eq!(rig.read(&format!("{OREN}/{}", store::HEADSHOT)), PICTURE);
    assert!(!rig.has(OTHER));
    assert_eq!(
        rig.column("SELECT path || ' ' || born || ' ' || biography FROM contributors"),
        [format!("{OREN} 1961-03-14 1")]
    );
    assert_eq!(
        rig.column("SELECT path || ' ' || scheme FROM contributor_ids ORDER BY scheme"),
        [format!("{OREN} imdb"), format!("{OREN} tmdb")]
    );
    // The fact about the ids doesn't take the merge for an edit by a person.
    assert!(!ids::edited(&rig.root().join(OREN), want.as_bytes()).unwrap());
}

#[test]
fn a_removed_entry_that_a_credit_names_keeps_a_record() {
    let rig = two_entries_of_one_person();
    let credit = "INSERT INTO credits (library, item, contributor, name) VALUES ('house/films', 'movie:tmdb:1001', ?1, 'Oren Tally')";
    rig.database.connect().execute(credit, [OTHER]).unwrap();
    merge(&rig);
    let record = format!("mergedInto: {OREN}\n");
    assert_eq!(held(&rig, OTHER), record);
    let item = ledger(&rig, OTHER, "contributor.ids")
        .item_at(SELF)
        .unwrap()
        .clone();
    assert_eq!(item.wrote, content_hash(record.as_bytes()));
    assert_eq!(
        rig.column("SELECT path || ' ' || merged_into FROM contributor_merges"),
        [format!("{OTHER} {OREN}")]
    );

    rig.database
        .connect()
        .execute("DELETE FROM credits", [])
        .unwrap();
    merge(&rig);
    assert!(!rig.has(OTHER));
    assert!(rig.column("SELECT path FROM contributor_merges").is_empty());
    assert!(rig.has(OREN));
}

#[test]
fn the_entry_with_the_most_ids_stays_where_none_has_the_plain_name() {
    let rig = rig();
    entry(
        &rig,
        ".contributors/or/oren-tally-tmdb-9031",
        "name: Oren Tally\nids: {tmdb: 9031}\n",
    );
    entry(
        &rig,
        OTHER,
        "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031}\n",
    );
    rig.walk();
    merge(&rig);
    assert_eq!(rig.column("SELECT path FROM contributors"), [OTHER]);
}

#[test]
fn a_group_that_may_not_be_one_person_waits() {
    let talley = ".contributors/or/oren-talley";
    let conflict = format!("{talley} holds tmdb 992 and {OREN} holds tmdb 9031");
    for (other, edited, want, reason) in [
        (
            "ids: {tmdb: 9031}",
            true,
            result::HELD,
            format!("a person edited {OREN}/contributor.yaml"),
        ),
        (
            "ids: {imdb: nm9000031, tmdb: 992}",
            false,
            result::CONFLICT,
            conflict,
        ),
    ] {
        let rig = rig();
        let before = "name: Oren Tally\nids: {imdb: nm9000031, tmdb: 9031}\n";
        entry(&rig, OREN, before);
        entry(&rig, talley, &format!("name: Oren Talley\n{other}\n"));
        rig.walk();
        if edited {
            rig.write(
                &format!("{OREN}/.liken/contributor.ids.yaml"),
                "items:\n  - path: .\n    wrote: another-hash\n",
            );
        }
        merge(&rig);
        assert_eq!(held(&rig, OREN), before);
        for path in [OREN, talley] {
            assert_eq!(
                result_of(&rig, path, "contributor.merge").as_deref(),
                Some(want)
            );
            assert_eq!(
                ledger(&rig, path, "contributor.merge")
                    .item_at(SELF)
                    .unwrap()
                    .reason,
                reason
            );
        }
        let lines = rig.lines().join("\n");
        assert!(!lines.contains("oren"), "{lines}");
    }
}

#[test]
fn a_group_that_cannot_be_read_is_left() {
    for (file, want) in [
        ("contributor.yaml", "could not read entry"),
        (".liken/contributor.ids.yaml", "could not read the ledger"),
    ] {
        let rig = two_entries_of_one_person();
        rig.write(&format!("{OTHER}/{file}"), "items: [");
        merge(&rig);
        let lines = rig.lines().join("\n");
        assert!(lines.contains(want), "{lines}");
        assert!(rig.has(OTHER));
    }
}

#[test]
fn the_ids_end_with_the_merge() {
    let rig = two_entries_of_one_person();
    rig.answer(PERSON, &person("1961-03-14", "", "", ""));
    rig.answer(IDS, &json!({"imdb_id": "nm9000031"}));
    rig.run(RUNS, "contributor.ids").unwrap();
    assert!(!rig.has(OTHER));
}

// --- The recent deaths.

const ADA: &str = ".contributors/ad/ada-example";
const ADA_ENTRY: &str =
    "name: Ada Example\nids: {imdb: nm9000001, tmdb: 9001}\nborn: \"1930-04-02\"\n";

fn dead(people: &[(&str, &str, &str)]) -> Value {
    // Somebody whom the library doesn't have is in every answer.
    let stranger =
        json!({"died": {"value": "2026-11-20T00:00:00Z"}, "imdb": {"value": "nm9999999"}});
    let row = |(scheme, id, died): &(&str, &str, &str)| json!({"died": {"value": format!("{died}T00:00:00Z")}, *scheme: {"value": id}});
    let rows: Vec<Value> = people.iter().map(row).chain([stranger]).collect();
    json!({"results": {"bindings": rows}})
}

fn ada_answer(deathday: Value) -> Value {
    json!({"id": 9001, "name": "Ada Example", "birthday": "1930-04-02", "deathday": deathday})
}

fn with_ada(dates: &str, people: &[(&str, &str, &str)]) -> Rig {
    let rig = rig().with("LIBRARY_SOURCES", "tmdb,wikidata");
    entry(&rig, ADA, &format!("{ADA_ENTRY}{dates}"));
    rig.answer("/sparql", &dead(people));
    rig.answer("/3/person/9001", &ada_answer(Value::Null));
    rig.answer(
        "/3/person/9001/external_ids",
        &json!({"imdb_id": "nm9000001"}),
    );
    rig
}

/// What one Job does: the walk, and then the two facts. It returns how often each provider was asked.
fn one_job(rig: &Rig) -> (usize, usize) {
    rig.walk();
    rig.run(RUNS, "contributor.deaths").unwrap();
    rig.run(RUNS, "contributor.ids").unwrap();
    let requests = rig.requests();
    let of = |path: &str| {
        requests
            .iter()
            .filter(|request| request.split('?').next() == Some(path))
            .count()
    };
    (of("/sparql"), of("/3/person/9001"))
}

fn listed(rig: &Rig) -> usize {
    ledger(rig, ".contributors", "contributor.deaths")
        .deaths
        .len()
}

#[test]
fn wikidata_is_asked_once_a_day_and_about_nobody() {
    let rig = with_ada("", &[]);
    rig.walk();
    rig.run(RUNS, "contributor.deaths").unwrap();
    let query = rig.requests().remove(0);
    assert!(
        query.contains("2026-11-01T00") && query.contains("2026-12-02T00"),
        "{query}"
    );
    assert!(
        !query.contains("9001") && !query.contains("Example"),
        "{query}"
    );
    let asked: usize = (0..71)
        .map(|_| {
            rig.clock.pass(Duration::from_secs(3_600));
            one_job(&rig).0
        })
        .sum();
    assert_eq!(asked, 2);
}

#[test]
fn a_death_is_written_when_tmdb_has_it() {
    for id in [("imdb", "nm9000001"), ("tmdb", "9001")] {
        let rig = with_ada("", &[(id.0, id.1, "2026-11-28")]);
        assert_eq!(one_job(&rig), (1, 1));
        assert_eq!(held(&rig, ADA), ADA_ENTRY);
        rig.clock.pass(DAY + Duration::from_secs(60));
        rig.answer("/3/person/9001", &ada_answer(json!("2026-11-27")));
        one_job(&rig);
        assert_eq!(
            held(&rig, ADA),
            format!("{ADA_ENTRY}died: \"2026-11-27\"\ndiedFound: \"2026-12-02\"\n")
        );
        assert_eq!(
            rig.column("SELECT died || ' ' || died_found FROM contributors"),
            ["2026-11-27 2026-12-02"]
        );
    }
}

#[test]
fn a_death_that_tmdb_never_has_leaves_the_list() {
    let rig = with_ada("", &[("imdb", "nm9000001", "2026-12-01")]);
    let mut asked = 0;
    for _ in 0..31 {
        asked += one_job(&rig).1;
        rig.clock.pass(DAY + Duration::from_secs(60));
    }
    assert_eq!((asked, listed(&rig)), (31, 1));
    rig.answer("/sparql", &dead(&[]));
    assert_eq!(one_job(&rig).1, 0);
    assert_eq!((listed(&rig), held(&rig, ADA).as_str()), (0, ADA_ENTRY));
    let attempts = rig.column("SELECT item FROM attempts WHERE concern = 'contributor.deaths'");
    assert_eq!(attempts, [".contributors"]);
}

#[test]
fn only_tmdb_takes_a_date_back() {
    let found = "died: \"2026-11-20\"\ndiedFound: \"2026-11-25\"\n";
    let (person, ids) = ("/3/person/9001", "/3/person/9001/external_ids");
    let cases: [(&str, u16, Value, &str); 9] = [
        (person, 200, ada_answer(Value::Null), ""),
        (person, 200, ada_answer(json!("")), ""),
        (person, 200, ada_answer(json!("2026-11-20")), found),
        (
            person,
            200,
            ada_answer(json!("2026-11-21")),
            "died: \"2026-11-21\"\ndiedFound: \"2026-11-25\"\n",
        ),
        (person, 404, json!({}), found),
        (person, 502, json!({}), found),
        (ids, 404, json!({}), found),
        (person, 200, json!({}), found),
        (person, 200, json!({"id": 9002, "deathday": null}), found),
    ];
    for (path, status, answer, want) in cases {
        let rig = with_ada(found, &[]);
        rig.answer_with(path, status, answer.to_string().as_bytes());
        assert_eq!(one_job(&rig).1, 1, "{path} {status}");
        assert_eq!(
            held(&rig, ADA),
            format!("{ADA_ENTRY}{want}"),
            "{path} {status} {answer}"
        );
    }
    // A date that somebody else wrote stays.
    let others = "died: \"2026-11-20\"\n";
    let rig = with_ada(others, &[]);
    one_job(&rig);
    assert_eq!(held(&rig, ADA), format!("{ADA_ENTRY}{others}"));
}

#[test]
fn the_daily_read_leaves_the_rest_of_the_entry() {
    let rig = with_ada("", &[("imdb", "nm9000001", "2026-11-30")]);
    let before = "name: Ada Example\nids: {imdb: nm9000001, tmdb: 9001, wikidata: Q9001}\nborn: \"1930-04-02\"\n";
    entry(&rig, ADA, before);
    rig.answer(
        "/3/person/9001",
        &json!({"id": 9001, "name": "A.", "birthday": "1931-01-01", "deathday": "2026-11-30"}),
    );
    rig.answer("/3/person/9001/external_ids", &json!({"wikidata_id": "Q1"}));
    one_job(&rig);
    assert_eq!(
        held(&rig, ADA),
        format!("{before}died: \"2026-11-30\"\ndiedFound: \"2026-12-01\"\n")
    );
}

#[test]
fn an_edited_entry_is_not_listed() {
    let rig = with_ada("", &[("imdb", "nm9000001", "2026-11-30")]);
    one_job(&rig);
    let edited = ADA_ENTRY.replace("1930", "1929");
    entry(&rig, ADA, &edited);
    for _ in 0..3 {
        rig.clock.pass(DAY + Duration::from_secs(60));
        assert_eq!(one_job(&rig).1, 0);
    }
    assert_eq!((listed(&rig), held(&rig, ADA)), (0, edited));
    assert!(
        rig.column("SELECT item FROM attempts WHERE result = 'fight'")
            .is_empty()
    );
}

#[test]
fn a_day_without_an_answer_keeps_the_list() {
    for (status, body) in [(502, "down"), (200, "{\"results\":{\"bindings\":[]}}")] {
        let rig = with_ada("", &[("imdb", "nm9000001", "2026-11-03")]);
        one_job(&rig);
        rig.answer_with("/sparql", status, body.as_bytes());
        rig.clock.pass(DAY + Duration::from_secs(60));
        assert_eq!(one_job(&rig), (1, 1));
        rig.clock.pass(Duration::from_secs(3_600));
        assert_eq!(one_job(&rig), (0, 0));
        assert_eq!(listed(&rig), 1);
        assert_eq!(
            result_of(&rig, ".contributors", "contributor.deaths").as_deref(),
            Some(result::ERROR)
        );
        rig.clock.pass(2 * DAY);
        one_job(&rig);
        assert_eq!(listed(&rig), 0);
    }
}

#[test]
fn a_ledger_that_cannot_be_read_asks_nobody() {
    let rig = with_ada("", &[]);
    rig.walk();
    rig.write(
        ".contributors/.liken/contributor.deaths.yaml",
        "attempts: [",
    );
    rig.run(RUNS, "contributor.deaths").unwrap();
    assert!(rig.requests().is_empty());
}

#[test]
fn a_new_catalog_gets_the_list_from_the_volume() {
    let rig = with_ada("", &[("imdb", "nm9000001", "2026-11-28")]);
    one_job(&rig);
    rig.database
        .connect()
        .execute("DELETE FROM attempts", [])
        .unwrap();
    rig.run(RUNS, "contributor.deaths").unwrap();
    assert!(rig.requests().is_empty());
    assert!(rig.work().gap(Fact::ContributorDeaths).unwrap().is_empty());
}
