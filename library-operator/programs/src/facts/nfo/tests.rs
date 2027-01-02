use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::time::Duration;

use serde::Deserialize;
use volume::Ids;
use volume::names::Kind;

use super::answer::{Answer, Rating};
use super::line::{Answerer, Asked, Unanswered};
use super::*;
use crate::catalog::days;
use crate::clock::Clock;
use crate::facts::Title;
use crate::facts::testing::Rig;
use crate::providers::credited::{CreditedActor, CreditedPerson};
use crate::providers::{self, Block};

const FOLDER: &str = "Winter Harbour (2011)";
const EPISODE: &str = "Season 01/Winter Harbour S01E02.mkv";
const EPISODE_ID: &str = "episode:tvdb:800001:s01e02";

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
struct Person {
    name: String,
    role: String,
    thumb: String,
    ids: BTreeMap<String, String>,
}

/// One provider, and what it answers.
#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub(super) struct Given {
    block: String,
    /// `error`, `spent`, or `nothing`, and empty for the values below.
    ends: String,
    plot: String,
    tagline: String,
    genres: Vec<String>,
    studios: Vec<String>,
    creators: Vec<String>,
    premiered: String,
    runtime: i64,
    certification: String,
    rating: Option<f64>,
    votes: i64,
    cast: Vec<Person>,
    directors: Vec<Person>,
    writers: Vec<Person>,
}

/// One fact of one item: the files before, what the providers answer, and the files after.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Recorded {
    name: String,
    kind: String,
    fact: String,
    #[serde(default)]
    episode: bool,
    at: String,
    before: BTreeMap<String, String>,
    given: Option<Vec<Given>>,
    /// The `.nfo` file that another program writes while the providers answer.
    meanwhile: Option<String>,
    asked: Vec<String>,
    #[serde(default)]
    asked_of: BTreeMap<String, String>,
    result: String,
    changed: bool,
    after: BTreeMap<String, String>,
    log: Vec<String>,
}

fn ids(ids: &BTreeMap<String, String>) -> Ids {
    let mut all = Ids::default();
    all.extend(ids.clone());
    all
}

impl Given {
    fn block(&self) -> &'static Block {
        let blocks = [
            &providers::tmdb::BLOCK,
            &providers::omdb::BLOCK,
            &providers::tvmaze::BLOCK,
            &providers::imdb::BLOCK,
        ];
        blocks
            .into_iter()
            .find(|block| block.name == self.block)
            .unwrap()
    }

    pub(super) fn answer(&self) -> Answer {
        let person = |person: &Person| CreditedPerson {
            name: person.name.clone(),
            ids: ids(&person.ids),
        };
        let actor = |(person, order): (&Person, i64)| CreditedActor {
            name: person.name.clone(),
            role: person.role.clone(),
            order,
            thumb: person.thumb.clone(),
            ids: ids(&person.ids),
        };
        let mut answer = Answer {
            tagline: self.tagline.clone(),
            certification: self.certification.clone(),
            rating: self.rating.map(|value| Rating {
                value,
                votes: self.votes,
            }),
            ..Answer::default()
        };
        answer.overview = ::nfo::Overview {
            plot: self.plot.clone(),
            genres: self.genres.clone(),
            studios: self.studios.clone(),
            creators: self.creators.clone(),
            premiered: self.premiered.clone(),
            runtime_minutes: self.runtime,
        };
        answer.credits.cast = self.cast.iter().zip(0..).map(actor).collect();
        answer.credits.directors = self.directors.iter().map(person).collect();
        answer.credits.writers = self.writers.iter().map(person).collect();
        answer
    }
}

/// What the providers were asked: their names, and the last ids.
type Questions = Arc<Mutex<(Vec<String>, BTreeMap<String, String>)>>;

struct Provider {
    given: Given,
    asked: Questions,
    meanwhile: Option<(PathBuf, String)>,
}

impl Answerer for Provider {
    fn block(&self) -> &'static Block {
        self.given.block()
    }

    fn serves(&self, _: Fact) -> bool {
        true
    }

    fn answer(&self, _: Fact, title: &Asked) -> Result<Option<Answer>, Unanswered> {
        let mut asked = self.asked.lock().unwrap();
        asked.0.push(self.given.block.clone());
        asked.1.clone_from(&title.ids);
        if let Some((path, text)) = &self.meanwhile {
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, text).unwrap();
        }
        match self.given.ends.as_str() {
            "error" => Err(Unanswered::Failed(format!(
                "{} /x: 500: down",
                self.given.block
            ))),
            "spent" => Err(Unanswered::Spent),
            "nothing" => Ok(None),
            _ => Ok(Some(self.given.answer())),
        }
    }
}

/// The files of a library, and its folders that have none, which end with a slash.
fn tree(root: &Path) -> BTreeMap<String, String> {
    fn add(root: &Path, folder: &Path, files: &mut BTreeMap<String, String>) {
        let name = |path: &Path| {
            path.strip_prefix(root)
                .unwrap()
                .to_str()
                .unwrap()
                .to_owned()
        };
        let mut entries = fs::read_dir(folder)
            .unwrap()
            .map(|entry| entry.unwrap().path())
            .peekable();
        if entries.peek().is_none() && folder != root {
            files.insert(format!("{}/", name(folder)), String::new());
        }
        for path in entries {
            if path.is_dir() {
                add(root, &path, files);
            } else {
                files.insert(name(&path), fs::read_to_string(&path).unwrap());
            }
        }
    }
    let mut files = BTreeMap::new();
    add(root, root, &mut files);
    files
}

fn put(rig: &Rig, files: &BTreeMap<String, String>) {
    for (path, text) in files {
        if path.ends_with('/') {
            fs::create_dir_all(rig.root().join(path)).unwrap();
        } else {
            rig.write(path, text);
        }
    }
}

/// The text of an error of the system or of a parser is that of its library, so only what comes
/// before it is the same.
fn until_the_error(line: &str) -> &str {
    let line = line.strip_prefix("library.liken.sh: ").unwrap_or(line);
    match line.starts_with("could not ") {
        true => line.split_once(": ").map_or(line, |(before, _)| before),
        false => line,
    }
}

impl Recorded {
    fn fill(&self, rig: &Rig, work: &Arc<Work>) -> (Filled, Questions) {
        let given = self.given.clone().unwrap_or_default();
        let at = days::time_of(&self.at).unwrap();
        let read = at - Duration::from_secs(24 * 60 * 60);
        let asked = Questions::default();
        if self.episode {
            let imdb = if given.is_empty() { "" } else { "tt9000011" };
            let rating = given.first().and_then(|given| given.answer().rating);
            imdb::with_an_episode(work, read, EPISODE_ID, ("The Ice", EPISODE, imdb), rating);
            return (episode::fill(work, EPISODE_ID), asked);
        }
        imdb::with_an_episode(work, read, "", ("", "", ""), None);
        let fact = Fact::named(&self.fact).unwrap();
        let title = Title {
            id: "movie:tmdb:4242".to_owned(),
            path: FOLDER.to_owned(),
            name: "Winter & Harbour".to_owned(),
            ..Title::default()
        };
        let filling = Filling::new(work, fact, &title);
        let meanwhile = self
            .meanwhile
            .as_ref()
            .map(|text| (filling.path.clone(), text.clone()));
        let provider = |given: Given| -> Box<dyn Answerer> {
            Box::new(Provider {
                given,
                asked: asked.clone(),
                meanwhile: meanwhile.clone(),
            })
        };
        let line = Line::new(given.into_iter().map(provider).collect());
        assert_eq!(rig.root().join(FOLDER), filling.folder);
        let filled = if fact == Fact::Tagline {
            filling.fill_tagline(&line)
        } else {
            filling.fill(&line)
        };
        (filled, asked)
    }
}

/// The answers of the program that this one replaced, for each fact and for each file that it can
/// meet: one of a person, one of its own that somebody changed, and one that is broken.
#[test]
fn every_file_and_every_ledger_is_the_one_that_was_recorded() {
    let recorded: Vec<Recorded> = [
        include_str!("../../../testdata/nfofacts/ratings.json"),
        include_str!("../../../testdata/nfofacts/texts.json"),
    ]
    .iter()
    .flat_map(|file| serde_json::from_str::<Vec<Recorded>>(file).unwrap())
    .collect();
    assert!(recorded.len() > 300);
    let mut groups: BTreeMap<(&str, &str), Vec<&Recorded>> = BTreeMap::new();
    for one in &recorded {
        groups.entry((&one.kind, &one.fact)).or_default().push(one);
    }
    std::thread::scope(|scope| {
        for ((kind, _), group) in groups {
            scope.spawn(move || check(Kind::named(kind).unwrap(), &group));
        }
    });
}

/// Every case has the library to itself. They share the catalog, because a new one takes a second.
fn check(kind: Kind, recorded: &[&Recorded]) {
    let mut rig = Rig::new(kind);
    for one in recorded {
        let name = format!("{} of {}", one.fact, one.name);
        fs::remove_dir_all(rig.root()).unwrap();
        fs::create_dir(rig.root()).unwrap();
        rig.clock = Clock::by_hand(days::time_of(&one.at).unwrap());
        put(&rig, &one.before);
        let work = rig.work();
        let (filled, asked) = one.fill(&rig, &work);
        assert_eq!(filled.result.unwrap_or_default(), one.result, "{name}");
        assert_eq!(filled.wrote, one.changed, "{name}");
        let asked = asked.lock().unwrap();
        assert_eq!(asked.0, one.asked, "{name}");
        assert_eq!(asked.1, one.asked_of, "{name}");
        assert_eq!(tree(&rig.root()), one.after, "{name}");
        let lines = rig.lines();
        let (lines, log): (Vec<_>, Vec<_>) = (
            lines.iter().map(|line| until_the_error(line)).collect(),
            one.log
                .iter()
                .map(|line| until_the_error(line))
                .filter(|line| !line.is_empty())
                .collect(),
        );
        assert_eq!(lines, log, "{name}");
    }
}
