use serde_json::{Value as Json, json};

use super::*;
use crate::facts::testing::Rig;
use crate::providers::NeedsKey;

const FOLDER: &str = "The Long Survey (1982)";
const ID: &str = "movie:path:the-long-survey-1982";

static ALMANAC: Block = Block {
    name: "almanac",
    base: "https://almanac.example",
    pace: Duration::from_millis(50),
    key: NeedsKey::Required,
    endpoint: false,
    facts: &[Fact::Overview],
    fallback: &[],
};

fn rig() -> Rig {
    let rig = Rig::new(Kind::Movies);
    rig.write(&format!("{FOLDER}/{FOLDER}.mkv"), "video");
    rig.walk();
    rig
}

#[test]
fn a_title_is_what_its_row_says() {
    let rig = rig();
    let work = rig.work();
    let title = work.title(ID).unwrap().unwrap();
    assert_eq!(
        (title.path.as_str(), title.name.as_str(), title.year),
        (FOLDER, "The Long Survey", 1982)
    );
    assert_eq!(work.title("movie:tmdb:1").unwrap(), None);
    assert_eq!(work.title_ids(ID).unwrap(), BTreeMap::new());
}

#[test]
fn a_title_whose_path_cannot_be_used_is_none() {
    for path in ["''", "CAST(X'46E96D' AS TEXT)"] {
        let rig = rig();
        let change = format!("UPDATE movies SET path = {path}");
        rig.database.connect().execute(&change, []).unwrap();
        assert_eq!(rig.work().title(ID).unwrap(), None, "{path}");
    }
}

#[test]
fn a_job_is_about_the_title_folder_of_what_it_was_asked() {
    let video = format!("{FOLDER}/{FOLDER}.mkv");
    for (asked, other) in [
        (video.as_str(), false),
        (FOLDER, false),
        // A folder that left the volume makes it a Job for all of them.
        ("Gone (1990)", true),
    ] {
        let work = rig().with("SCAN_PATHS", &json!([asked]).to_string()).work();
        assert!(work.in_scope(FOLDER) && work.in_scope(&video), "{asked}");
        assert_eq!(work.in_scope("The Long Survey (1982) II"), other, "{asked}");
    }
}

#[test]
fn an_edit_gets_a_document_with_the_title_where_there_is_none() {
    let rig = rig();
    let work = rig.work();
    let (path, root) = work.nfo_file(&work.folder(FOLDER));
    let edit = |document: &[u8]| {
        let plot = nfo::text_element("plot", "A walk.");
        let plot = nfo::edit_element(document, &nfo::Element::named("plot"), &plot);
        plot.map(Some).map_err(volume::Error::other)
    };
    work.edit_nfo(&path, root, "The Long Survey", edit).unwrap();
    let written = rig.read(&format!("{FOLDER}/movie.nfo"));
    let movie = nfo::read_movie(written.as_bytes()).unwrap();
    assert_eq!(
        (movie.title.as_str(), movie.plot.as_str()),
        ("The Long Survey", "A walk.")
    );
    work.edit_nfo(&path, root, "", |_| Ok(None)).unwrap();
    assert_eq!(rig.read(&format!("{FOLDER}/movie.nfo")), written);
}

#[test]
fn an_attempt_is_in_the_ledger_and_in_the_catalog() {
    let rig = rig();
    let work = rig.work();
    work.attempt(&work.folder(FOLDER), Fact::Overview, SELF, result::NOTHING);
    let ledger = volume::read_ledger(&work.folder(FOLDER), "overview").unwrap();
    assert_eq!(ledger.attempt_at(SELF).unwrap().result, result::NOTHING);
    assert_eq!(rig.results("overview"), [format!("{ID} nothing")]);
}

#[test]
fn a_fact_needs_the_key_of_its_provider() {
    let rig = rig();
    let error = rig.work().account(Fact::Overview, &ALMANAC).err().unwrap();
    assert_eq!(
        error,
        "ALMANAC_TOKEN is empty, and the overview fact cannot ask a provider without it"
    );
}

#[test]
fn every_request_is_counted() {
    let rig = rig().with("ALMANAC_TOKEN", "k");
    let work = rig.work();
    rig.answer("/films/1", &json!({"plot": "A walk."}));
    rig.answer_with("/films/2", 500, b"down");
    let account = work.account(Fact::Overview, &ALMANAC).unwrap();
    let requests = work.access.requests(&account, None, Vec::new());
    let film: Json = requests.get("/films/1", &[("lang", "en")]).unwrap();
    assert_eq!(film["plot"], "A walk.");
    assert!(requests.get::<Json>("/films/2", &[]).is_err());
    assert_eq!(rig.requests(), ["/films/1?lang=en", "/films/2"]);
    work.tallies.flush().unwrap();
    let counts =
        rig.column("SELECT labels FROM tallies WHERE metric = 'provider_requests' ORDER BY labels");
    assert_eq!(
        counts,
        ["provider=almanac,status=2xx", "provider=almanac,status=5xx"]
    );
}

#[test]
fn what_is_kept_is_made_once() {
    let work = rig().work();
    let first = work.kept(|| vec![1]);
    assert_eq!(*work.kept::<Vec<i32>>(|| vec![2]), [1]);
    assert!(Arc::ptr_eq(&first, &work.kept(|| vec![3])));
}
