//! Wikidata: which films and series are in a class such as "heist film", and who died lately.
//!
//! Each request is about everything in Wikidata, and the program looks for its own titles and
//! people in the answer. So no request says what a library has.

use std::collections::BTreeMap;
use std::time::Duration;

use serde::Deserialize;

use super::answer::or_default;
use super::{Access, Account, Block, Failed, NeedsKey, Requests};
use crate::catalog::fact::Fact;
use crate::http::user_agent;

/// Wikidata allows one client 60 seconds of query time in a minute. Its policy asks each client to
/// say what it is.
pub const BLOCK: Block = Block {
    name: "wikidata",
    base: "https://query.wikidata.org",
    pace: Duration::from_secs(5),
    key: NeedsKey::No,
    endpoint: false,
    facts: &[Fact::Keywords, Fact::ContributorDeaths],
    fallback: &[],
};

const PATH: &str = "/sparql";

/// The classes, each with its tag: the English label of the class in lower case, as TMDb writes its
/// keywords.
pub const CLASSES: [(&str, &str); 22] = [
    ("Q28026639", "christmas film"),
    ("Q116918819", "halloween film"),
    ("Q496523", "heist film"),
    ("Q2421031", "neo-noir"),
    ("Q174526", "cyberpunk"),
    ("Q224700", "comedy horror"),
    ("Q1341051", "post-apocalyptic film"),
    ("Q20443008", "dystopian film"),
    ("Q2297927", "spy film"),
    ("Q2137852", "vampire film"),
    ("Q3072049", "zombie film"),
    ("Q853630", "slasher film"),
    ("Q1065444", "kaiju"),
    ("Q846544", "disaster film"),
    ("Q628165", "road movie"),
    ("Q1033891", "martial arts film"),
    ("Q468478", "space opera"),
    ("Q130130466", "sword and sorcery film"),
    ("Q7444356", "gangster film"),
    ("Q4984974", "buddy cop film"),
    ("Q459435", "mockumentary"),
    ("Q222639", "swashbuckler film"),
];

/// The ids on IMDb of the members of each class, by the id of the class.
pub type Members = BTreeMap<String, Vec<String>>;

/// The dates of deaths by the database, `tmdb` or `imdb`, and the person's id there.
pub type Dead = BTreeMap<&'static str, BTreeMap<String, String>>;

pub struct Wikidata {
    requests: Requests,
}

#[derive(Deserialize)]
#[serde(default, bound = "Row: Deserialize<'de>")]
struct Answer<Row> {
    #[serde(deserialize_with = "or_default")]
    results: Rows<Row>,
}

#[derive(Deserialize)]
#[serde(default, bound = "Row: Deserialize<'de>")]
struct Rows<Row> {
    #[serde(deserialize_with = "or_default")]
    bindings: Vec<Row>,
}

impl<Row> Default for Answer<Row> {
    fn default() -> Self {
        Self {
            results: Rows::default(),
        }
    }
}

impl<Row> Default for Rows<Row> {
    fn default() -> Self {
        Self {
            bindings: Vec::new(),
        }
    }
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Value {
    #[serde(deserialize_with = "or_default")]
    value: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Class {
    #[serde(deserialize_with = "or_default")]
    class: Value,
    #[serde(deserialize_with = "or_default")]
    ids: Value,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Death {
    #[serde(deserialize_with = "or_default")]
    died: Value,
    #[serde(deserialize_with = "or_default")]
    imdb: Value,
    #[serde(deserialize_with = "or_default")]
    tmdb: Value,
}

/// The query for the classes: every work whose genre (P136) is one of them, by its id on IMDb
/// (P345), with one row for each class.
pub fn classes_query() -> String {
    let classes: String = CLASSES.iter().map(|(id, _)| format!(" wd:{id}")).collect();
    format!(
        "SELECT ?class (GROUP_CONCAT(DISTINCT ?id; separator=\" \") AS ?ids) WHERE {{ \
         VALUES ?class {{{classes} }} ?work wdt:P136 ?class ; wdt:P345 ?id }} GROUP BY ?class"
    )
}

/// The query for everybody who died (P570) from one day to the day before another, with their ids
/// on IMDb (P345) and on TMDb (P4985). The hint lets the service read its index of dates.
fn deaths_query(since: &str, until: &str) -> String {
    format!(
        "SELECT ?person ?died ?imdb ?tmdb WHERE {{ \
         ?person wdt:P570 ?died . hint:Prior hint:rangeSafe true . \
         FILTER(?died >= \"{since}T00:00:00Z\"^^xsd:dateTime && ?died < \"{until}T00:00:00Z\"^^xsd:dateTime) \
         {{ ?person wdt:P345 ?imdb }} UNION {{ ?person wdt:P4985 ?tmdb }} }}"
    )
}

impl Wikidata {
    pub fn new(access: &Access, account: &Account) -> Self {
        Self {
            requests: access.requests(account, None, vec![("user-agent", user_agent())]),
        }
    }

    fn rows<Row: for<'de> Deserialize<'de>>(&self, query: &str) -> Result<Vec<Row>, Failed> {
        let answer: Answer<Row> = self
            .requests
            .get(PATH, &[("format", "json"), ("query", query)])?;
        Ok(answer.results.bindings)
    }

    /// The members of every class.
    pub fn classes(&self) -> Result<Members, Failed> {
        let mut members = Members::new();
        for row in self.rows::<Class>(&classes_query())? {
            // A person can be in a genre too, and their id starts with nm.
            let ids: Vec<String> = row
                .ids
                .value
                .split_whitespace()
                .filter(|id| id.starts_with("tt"))
                .map(str::to_owned)
                .collect();
            if !ids.is_empty() {
                let class = row
                    .class
                    .value
                    .trim_end_matches('/')
                    .rsplit('/')
                    .next()
                    .unwrap_or_default();
                members.entry(class.to_owned()).or_default().extend(ids);
            }
        }
        // The service sometimes answers with most of its classes empty.
        if members.len() < CLASSES.len() / 2 {
            let (found, all) = (members.len(), CLASSES.len());
            return Err(broken(format!(
                "the answer has members for {found} of {all} classes"
            )));
        }
        Ok(members)
    }

    /// Everybody who died from one day to the day before another. A person with two dates has the
    /// later one.
    pub fn dead(&self, since: &str, until: &str) -> Result<Dead, Failed> {
        let mut dead = Dead::new();
        for row in self.rows::<Death>(&deaths_query(since, until))? {
            let day = row.died.value.split('T').next().unwrap_or_default();
            if !is_day(day) {
                continue;
            }
            for (scheme, id) in [("imdb", row.imdb.value), ("tmdb", row.tmdb.value)] {
                if !id.is_empty() {
                    let held = dead.entry(scheme).or_default().entry(id).or_default();
                    if day > held.as_str() {
                        *held = day.to_owned();
                    }
                }
            }
        }
        // Somebody with one of these ids dies every day.
        if dead.is_empty() {
            return Err(broken("the answer names nobody".to_owned()));
        }
        Ok(dead)
    }
}

fn is_day(text: &str) -> bool {
    text.len() == "2026-12-31".len()
        && crate::catalog::days::time_of(&format!("{text}T00:00:00Z")).is_some()
}

fn broken(reason: String) -> Failed {
    Failed::Broken {
        provider: BLOCK.name,
        path: PATH.to_owned(),
        reason,
    }
}

#[cfg(test)]
mod tests;
