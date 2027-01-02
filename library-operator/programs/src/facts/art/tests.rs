//! The recorded answers in `testdata/art.json`, which `record_art_test.go` writes.

use std::collections::BTreeMap;
use std::sync::{Arc, LazyLock, Mutex};

use serde::Deserialize;
use volume::names::Kind;

use super::answers::{Asked, Provider};
use super::choice::{Candidate, chosen};
use super::gap::Gap;
use super::picture::Picture;
use crate::catalog::fact::Fact;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::{Request, Response};
use crate::providers::{self, Access, Account};
use crate::walk::seasons::of_folder;

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Recorded {
    names: Vec<Name>,
    asks: Vec<Ask>,
}

static RECORDED: LazyLock<Recorded> =
    LazyLock::new(|| serde_json::from_str(include_str!("../../../testdata/art.json")).unwrap());

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Name {
    fact: String,
    key: String,
    season: i64,
    file: String,
}

#[test]
fn a_picture_has_the_name_that_players_know() {
    for want in &RECORDED.names {
        let gap = Gap {
            key: want.key.clone(),
            season: want.season,
            ..Gap::default()
        };
        let picture = Picture::of(Fact::named(&want.fact).unwrap());
        assert_eq!(
            picture.file_of(&gap),
            want.file,
            "{} of {}",
            want.fact,
            want.key
        );
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Ask {
    provider: String,
    fact: String,
    kind: String,
    #[serde(rename = "TMDb")]
    tmdb: String,
    season: i64,
    episode: i64,
    #[serde(rename = "IDs")]
    ids: BTreeMap<String, String>,
    shows: BTreeMap<String, Show>,
    /// The file that answers each path.
    answers: BTreeMap<String, String>,
    asked: Vec<String>,
    candidates: Vec<RecordedCandidate>,
    chosen: String,
    error: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Show {
    #[serde(rename = "ID")]
    id: String,
    season: i64,
}

#[derive(Debug, Deserialize, PartialEq)]
#[serde(rename_all = "PascalCase")]
struct RecordedCandidate {
    #[serde(rename = "URL")]
    url: String,
    language: String,
    votes: f64,
}

/// A client of a provider whose server answers each path with a file, and the requests it got.
fn client(name: &str, answers: &BTreeMap<String, String>) -> (Provider, Arc<Mutex<Vec<String>>>) {
    let asked = Arc::<Mutex<Vec<String>>>::default();
    let (answers, requests) = (answers.clone(), asked.clone());
    let server = move |request: &Request| {
        // Go's record has the key, which is empty, in the address.
        let key = if request.key.is_some() && request.address.contains("fanart") {
            "?api_key="
        } else {
            ""
        };
        requests
            .lock()
            .unwrap()
            .push(format!("{}{key}", request.address));
        let path = request
            .address
            .split_once(".example.org")
            .unwrap()
            .1
            .split('?')
            .next()
            .unwrap();
        let (status, body) = match answers.get(path) {
            Some(file) => (
                200,
                std::fs::read(format!("{}/testdata/{file}", env!("CARGO_MANIFEST_DIR"))).unwrap(),
            ),
            None => (404, b"no such page".to_vec()),
        };
        Ok(Response {
            status,
            headers: Vec::new(),
            body: Box::new(std::io::Cursor::new(body)),
        })
    };
    let (ending, end_now) = Ending::by_hand().unwrap();
    let access = Access {
        transport: Arc::new(server),
        clock: Clock::by_hand(std::time::UNIX_EPOCH),
        ending,
        // The end comes when its handle is dropped, so this keeps it.
        counted: Arc::new(move |_| _ = &end_now),
    };
    let blocks = [
        &providers::tmdb::BLOCK,
        &providers::fanart::BLOCK,
        &providers::tvmaze::BLOCK,
    ];
    let block = blocks.into_iter().find(|block| block.name == name).unwrap();
    let account = Account {
        block,
        base: format!("https://{name}.example.org"),
        key: String::new(),
    };
    (Provider::new(&access, &account), asked)
}

#[test]
fn each_answer_of_a_provider_becomes_candidates_and_one_is_chosen() {
    for want in &RECORDED.asks {
        let (provider, requests) = client(&want.provider, &want.answers);
        let picture = Picture::of(Fact::named(&want.fact).unwrap());
        let gap = Gap {
            key: "x/y.jpg".to_owned(),
            tmdb: want.tmdb.clone(),
            season: want.season,
            episode: want.episode,
        };
        let season = tempfile::tempdir().unwrap();
        let folder = season.path().join("Season 9");
        let element = |(provider, show): (&String, &Show)| {
            format!(
                r#"<showid type="{provider}" season="{}">{}</showid>"#,
                show.season, show.id
            )
        };
        let elements: String = want.shows.iter().map(element).collect();
        std::fs::create_dir(&folder).unwrap();
        std::fs::write(
            folder.join("season.nfo"),
            format!("<season>{elements}</season>"),
        )
        .unwrap();
        let shows = of_folder(&folder).unwrap();
        let asked = Asked {
            kind: Kind::named(&want.kind).unwrap(),
            picture,
            gap: &gap,
            ids: &want.ids,
            shows: &shows,
        };
        let (candidates, error) = match provider.candidates(&asked) {
            Ok(candidates) => (candidates, String::new()),
            Err(failed) => (Vec::new(), failed.to_string()),
        };
        let said = format!("{} of {}, {}", want.fact, want.provider, want.kind);
        let one = chosen(&candidates, picture.languages());
        assert_eq!(one.map_or("", |one| &one.address), want.chosen, "{said}");
        let recorded = |one: Candidate| RecordedCandidate {
            url: one.address,
            language: one.language,
            votes: one.votes,
        };
        assert_eq!(
            candidates.into_iter().map(recorded).collect::<Vec<_>>(),
            want.candidates,
            "{said}"
        );
        assert_eq!(error, want.error, "{said}");
        assert_eq!(*requests.lock().unwrap(), want.asked, "{said}");
    }
}
