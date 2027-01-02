//! The recorded answers in `testdata/trailers.json`, which `record_trailers_test.go` writes.

use std::collections::BTreeMap;
use std::sync::{Arc, LazyLock, Mutex};

use serde::Deserialize;
use volume::ledger::Trailer;

use super::answers::{Asked, Provider, archive};
use super::list::{self, File};
use super::names::{self, Kind, folded};
use super::score::{Match, Video, score};
use crate::catalog::titles::TrailerRow;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::{Request, Response};
use crate::providers::{
    self, Access, Account, Block, archive::Archive, peertube::PeerTube, tmdb::Tmdb,
};

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Recorded {
    names: Vec<Named>,
    scores: Vec<Scored>,
    lists: Vec<List>,
    file_picks: Vec<FilePick>,
    answers: Vec<Answer>,
    files: Vec<Files>,
}

static RECORDED: LazyLock<Recorded> = LazyLock::new(|| {
    serde_json::from_str(include_str!("../../../testdata/trailers.json")).unwrap()
});

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Named {
    name: String,
    title: String,
    kind: String,
    folded: String,
    file: String,
    archive_title: String,
    archive_kind: String,
    year: i64,
    height: i64,
    archive_year: i64,
}

#[test]
fn a_name_says_the_title_the_year_the_kind_and_the_height() {
    for want in &RECORDED.names {
        let named = names::read(&want.name);
        assert_eq!(
            (named.title, named.year, named.kind.name()),
            (&*want.title, want.year, &*want.kind),
            "{:?}",
            want.name
        );
        assert_eq!(names::height(&want.name), want.height, "{:?}", want.name);
        assert_eq!(folded(&want.name), want.folded, "{:?}", want.name);
    }
}

#[test]
fn a_name_becomes_the_name_of_a_file() {
    for want in &RECORDED.names {
        assert_eq!(names::of_the_file(&want.name), want.file, "{:?}", want.name);
    }
}

#[test]
fn the_name_of_an_item_has_more_words_than_the_title() {
    for want in &RECORDED.names {
        let kind = Kind::said_by(&want.name).unwrap_or(Kind::Trailer);
        assert_eq!(kind.name(), want.archive_kind, "{:?}", want.name);
        assert_eq!(
            folded(&archive::title_in(&want.name)),
            want.archive_title,
            "{:?}",
            want.name
        );
        assert_eq!(
            archive::year_in(&want.name).unwrap_or(0),
            want.archive_year,
            "{:?}",
            want.name
        );
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Scored {
    r#match: String,
    kind: String,
    language: String,
    unofficial: bool,
    score: i64,
    reason: String,
}

#[test]
fn a_score_says_how_sure_a_trailer_is() {
    let languages = ["de".to_owned(), "en-US".to_owned()];
    for want in &RECORDED.scores {
        let found = match &*want.r#match {
            "id" => Match::ById,
            "year" => Match::of(true, 1940, 1940),
            "name" => Match::of(true, 0, 1940),
            "other year" => Match::of(true, 1941, 1940),
            _ => Match::of(false, 1940, 1940),
        };
        let kinds = [
            Kind::Trailer,
            Kind::Teaser,
            Kind::Spot,
            Kind::Clip,
            Kind::Other,
        ];
        let kind = kinds
            .into_iter()
            .find(|kind| kind.name() == want.kind)
            .unwrap();
        let video = Video {
            kind,
            language: &want.language,
            unofficial: want.unofficial,
        };
        let wanted = (want.score > 0).then(|| (want.score, want.reason.clone()));
        assert_eq!(score(&video, found, &languages), wanted);
    }
}

/// A trailer as the record has it.
#[derive(Clone, Debug, Deserialize, PartialEq)]
struct Entry {
    provider: String,
    key: String,
    site: String,
    url: String,
    name: String,
    kind: String,
    language: String,
    official: bool,
    published: String,
    resolution: i64,
    score: i64,
    reason: String,
}

impl Entry {
    fn of(trailer: Trailer) -> Self {
        assert_eq!(trailer.path, ".");
        Self {
            provider: trailer.provider,
            key: trailer.key,
            site: trailer.site,
            url: trailer.url,
            name: trailer.name,
            kind: trailer.kind,
            language: trailer.language,
            official: trailer.official,
            published: trailer.published,
            resolution: trailer.resolution,
            score: trailer.score,
            reason: trailer.reason,
        }
    }

    fn trailer(self) -> Trailer {
        Trailer {
            path: ".".to_owned(),
            provider: self.provider,
            key: self.key,
            site: self.site,
            url: self.url,
            name: self.name,
            kind: self.kind,
            language: self.language,
            official: self.official,
            published: self.published,
            resolution: self.resolution,
            score: self.score,
            reason: self.reason,
        }
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct List {
    entries: Vec<Entry>,
    kept: Vec<Entry>,
    pulled: String,
}

#[test]
fn a_title_keeps_the_best_trailers_of_each_provider() {
    for want in &RECORDED.lists {
        let kept = list::kept(want.entries.iter().cloned().map(Entry::trailer).collect());
        assert_eq!(
            kept.into_iter().map(Entry::of).collect::<Vec<_>>(),
            want.kept
        );
    }
}

#[test]
fn the_best_trailer_of_a_site_with_files_is_pulled() {
    for want in &RECORDED.lists {
        let row = |entry: &Entry| TrailerRow {
            key: entry.key.clone(),
            site: entry.site.clone(),
            score: entry.score,
            resolution: entry.resolution,
            published: entry.published.clone(),
            ..TrailerRow::default()
        };
        let rows: Vec<_> = want.entries.iter().map(row).collect();
        let chosen = list::chosen(&rows, |site| ["archive", "peertube"].contains(&site));
        assert_eq!(chosen.map_or("", |row| &row.key), want.pulled);
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct FilePick {
    /// The height and the size of each.
    files: Vec<(i64, i64)>,
    /// The place of the chosen file by the height of the film, and -1 for none.
    ceilings: BTreeMap<String, i64>,
}

#[test]
fn the_highest_file_that_is_no_higher_than_the_film_is_pulled() {
    for want in &RECORDED.file_picks {
        let file = |(at, (height, size)): (usize, &(i64, i64))| File {
            address: at.to_string(),
            height: *height,
            size: *size,
        };
        let files: Vec<_> = want.files.iter().enumerate().map(file).collect();
        for (height, place) in &want.ceilings {
            let chosen = list::chosen_file(&files, height.parse().unwrap());
            let chosen = chosen.map_or(-1, |file| file.address.parse().unwrap());
            assert_eq!(chosen, *place, "{:?} for a film of {height}", want.files);
        }
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Answer {
    provider: String,
    title: String,
    kind: String,
    year: i64,
    #[serde(rename = "TMDb")]
    tmdb: String,
    asked: Vec<String>,
    /// The file that answers each path.
    answers: BTreeMap<String, String>,
    trailers: Vec<Entry>,
    error: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Files {
    site: String,
    asked: Vec<String>,
    answers: BTreeMap<String, String>,
    files: Vec<SiteFile>,
}

#[derive(Debug, Deserialize, PartialEq)]
#[serde(rename_all = "PascalCase")]
struct SiteFile {
    #[serde(rename = "URL")]
    url: String,
    height: i64,
    size: i64,
}

type Requests = Arc<Mutex<Vec<String>>>;

/// A client of a provider whose server answers each path with a file, and the requests it got.
fn client(name: &str, answers: &BTreeMap<String, String>) -> (Provider, Requests) {
    let asked = Requests::default();
    let answers = answers.clone();
    let requests = asked.clone();
    let server = move |request: &Request| {
        requests.lock().unwrap().push(request.address.clone());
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
    let account = |block: &'static Block| Account {
        block,
        base: format!("https://{name}.example.org"),
        key: String::new(),
    };
    let provider = match name {
        "tmdb" => Provider::Tmdb(Tmdb::new(&access, &account(&providers::tmdb::BLOCK))),
        "peertube" => Provider::PeerTube(PeerTube::new(
            &access,
            &account(&providers::peertube::BLOCK),
        )),
        _ => Provider::Archive(Archive::new(&access, &account(&providers::archive::BLOCK))),
    };
    (provider, asked)
}

/// The requests that came at the same time have no order, and they are after the first one.
fn in_order(asked: &Requests) -> Vec<String> {
    let mut asked = asked.lock().unwrap().clone();
    if let Some(rest) = asked.get_mut(1..) {
        rest.sort();
    }
    asked
}

#[test]
fn each_answer_of_a_provider_becomes_trailers() {
    for want in &RECORDED.answers {
        let (provider, requests) = client(&want.provider, &want.answers);
        let languages = ["en".to_owned()];
        let asked = Asked {
            kind: volume::names::Kind::named(&want.kind).unwrap_or(volume::names::Kind::Movies),
            tmdb: &want.tmdb,
            title: &want.title,
            year: want.year,
            languages: &languages,
        };
        let (trailers, error) = match provider.trailers(&asked) {
            Ok(trailers) => (trailers, String::new()),
            Err(failed) => (Vec::new(), failed.to_string()),
        };
        assert_eq!(
            trailers.into_iter().map(Entry::of).collect::<Vec<_>>(),
            want.trailers
        );
        assert_eq!(error, want.error);
        assert_eq!(in_order(&requests), want.asked);
    }
}

#[test]
fn a_site_names_the_files_of_a_trailer() {
    for want in &RECORDED.files {
        let (provider, requests) = client(&want.site, &want.answers);
        let file = |file: File| SiteFile {
            url: file.address,
            height: file.height,
            size: file.size,
        };
        let files: Vec<_> = provider
            .files("one")
            .unwrap()
            .into_iter()
            .map(file)
            .collect();
        assert_eq!(files, want.files);
        assert_eq!(in_order(&requests), want.asked);
    }
}
