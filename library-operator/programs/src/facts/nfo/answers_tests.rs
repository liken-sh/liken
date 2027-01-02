//! What each provider's answer becomes, compared with the program that this one replaced.

use std::collections::BTreeMap;
use std::sync::{Arc, Mutex};
use std::time::UNIX_EPOCH;

use serde::Deserialize;
use volume::BilledPerson;
use volume::names::Kind;

use super::answer::Answer;
use super::line::{Answerer, Asked, Unanswered};
use super::tests::Given;
use super::{omdb, tmdb, tvmaze};
use crate::catalog::fact::Fact;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::{Request, Response};
use crate::providers::{self, Access, Account};

#[derive(Clone, Deserialize)]
struct Reply {
    status: u16,
    body: String,
}

/// One fact of one title, what the provider's server answers to each path, and what the fact gets.
#[derive(Deserialize)]
struct Question {
    block: String,
    kind: String,
    fact: String,
    ids: BTreeMap<String, String>,
    replies: Option<BTreeMap<String, Reply>>,
    requests: Vec<String>,
    result: String,
    answer: Option<Given>,
    #[serde(default)]
    billing: Vec<Billed>,
}

#[derive(Deserialize)]
#[serde(rename_all = "PascalCase")]
struct Billed {
    name: String,
    department: String,
    job: String,
}

/// The path of a request with its query in the order of the names, as the recording has it.
fn path_of(request: &Request) -> String {
    let path = request
        .address
        .strip_prefix("http://provider.test")
        .unwrap();
    let Some((path, asked)) = path.split_once('?') else {
        return path.to_owned();
    };
    let mut asked: Vec<&str> = asked.split('&').collect();
    asked.sort_unstable();
    format!("{path}?{}", asked.join("&"))
}

fn answerer(block: &str, access: &Access) -> Box<dyn Answerer> {
    let account = |block| Account {
        block,
        base: "http://provider.test".to_owned(),
        key: "token".to_owned(),
    };
    match block {
        "tmdb" => Box::new(tmdb::Answers::new(
            access,
            &account(&providers::tmdb::BLOCK),
        )),
        "omdb" => Box::new(omdb::Answers::new(
            access,
            &account(&providers::omdb::BLOCK),
        )),
        _ => Box::new(tvmaze::Answers::new(
            access,
            &account(&providers::tvmaze::BLOCK),
        )),
    }
}

impl Question {
    fn expected(&self) -> Option<Answer> {
        let mut answer = self.answer.as_ref()?.answer();
        answer.credits.billing = self
            .billing
            .iter()
            .map(|one| BilledPerson {
                name: one.name.clone(),
                department: one.department.clone(),
                job: one.job.clone(),
            })
            .collect();
        Some(answer)
    }

    fn ask(&self) -> (&'static str, Option<Answer>, Vec<String>) {
        let asked = Arc::new(Mutex::new(Vec::new()));
        let (paths, replies) = (asked.clone(), self.replies.clone().unwrap_or_default());
        let transport = move |request: &Request| {
            let path = path_of(request);
            let reply = replies.get(&path).cloned().unwrap_or(Reply {
                status: 404,
                body: "{}".to_owned(),
            });
            paths.lock().unwrap().push(path);
            Ok(Response {
                status: reply.status,
                headers: Vec::new(),
                body: Box::new(std::io::Cursor::new(reply.body)),
            })
        };
        let (ending, _end) = Ending::by_hand().unwrap();
        let access = Access {
            transport: Arc::new(transport),
            clock: Clock::by_hand(UNIX_EPOCH),
            ending,
            counted: Arc::new(|_| ()),
        };
        let provider = answerer(&self.block, &access);
        let (fact, kind) = (
            Fact::named(&self.fact).unwrap(),
            Kind::named(&self.kind).unwrap(),
        );
        if !provider.serves(fact) {
            return ("unserved", None, Vec::new());
        }
        let (result, answer) = match provider.answer(
            fact,
            &Asked {
                kind,
                ids: self.ids.clone(),
            },
        ) {
            Ok(Some(answer)) => ("found", Some(answer)),
            Ok(None) => ("nothing", None),
            Err(Unanswered::Spent) => ("spent", None),
            Err(Unanswered::Failed(_)) => ("error", None),
        };
        let requests = asked.lock().unwrap().clone();
        (result, answer, requests)
    }
}

#[test]
fn each_answer_is_the_one_that_was_recorded() {
    let recorded: Vec<Question> =
        serde_json::from_str(include_str!("../../../testdata/nfofacts/answers.json")).unwrap();
    for one in recorded {
        let name = format!(
            "{} of {} for {} with {:?}",
            one.fact, one.block, one.kind, one.ids
        );
        let (result, answer, requests) = one.ask();
        assert_eq!(requests, one.requests, "{name}");
        assert_eq!(result, one.result, "{name}");
        assert_eq!(answer, one.expected(), "{name}");
    }
}
