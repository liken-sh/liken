use std::collections::{BTreeMap, VecDeque};
use std::sync::{Arc, Mutex};
use std::time::UNIX_EPOCH;

use serde::Deserialize;

use super::*;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::http::{Request, Response};

#[derive(Deserialize)]
struct Recorded {
    body: String,
    found: bool,
    facts: BTreeMap<String, Values>,
}

#[derive(Debug, Default, Deserialize, PartialEq)]
struct Values {
    held: bool,
    plot: String,
    genres: Option<Vec<String>>,
    premiered: String,
    runtime: i64,
    certification: String,
    rating: Option<f64>,
    votes: i64,
}

fn values_of(title: &Title, fact: &str) -> Values {
    let scored = |score: Option<(f64, i64)>| Values {
        held: score.is_some(),
        rating: score.map(|(value, _)| value),
        votes: score.map_or(0, |(_, votes)| votes),
        ..Values::default()
    };
    match fact {
        "overview" => {
            let (plot, genres, premiered) =
                (title.plot().to_owned(), title.genres(), title.premiered());
            let runtime = title.runtime_minutes();
            Values {
                held: !plot.is_empty()
                    || !genres.is_empty()
                    || !premiered.is_empty()
                    || runtime > 0,
                plot,
                genres: Some(genres).filter(|genres| !genres.is_empty()),
                premiered,
                runtime,
                ..Values::default()
            }
        }
        "certification" => Values {
            held: !title.certification().is_empty(),
            certification: title.certification().to_owned(),
            ..Values::default()
        },
        "rating.imdb" => scored(title.imdb()),
        "rating.rottentomatoes" => scored(title.rotten_tomatoes().map(|score| (score, 0))),
        "rating.metacritic" => scored(title.metacritic().map(|score| (score, 0))),
        other => panic!("OMDb does not serve {other}"),
    }
}

#[test]
fn the_values_are_those_that_were_recorded() {
    let recorded: Vec<Recorded> =
        serde_json::from_str(include_str!("../../../testdata/omdb/answers.json")).unwrap();
    for one in &recorded {
        let title: Title = serde_json::from_str(&one.body).unwrap();
        assert_eq!(title.found(), one.found, "{}", one.body);
        assert_eq!(one.facts.len(), BLOCK.facts.len());
        for (fact, values) in &one.facts {
            assert_eq!(&values_of(&title, fact), values, "{fact} of {}", one.body);
        }
    }
}

#[derive(Clone, Deserialize)]
struct Step {
    status: u16,
    body: String,
}

#[derive(Deserialize)]
struct Run {
    asks: Vec<(String, String)>,
    answers: VecDeque<Step>,
    requests: Vec<String>,
    results: Vec<String>,
}

#[test]
fn each_title_costs_one_request_until_the_day_is_spent() {
    let runs: Vec<Run> =
        serde_json::from_str(include_str!("../../../testdata/omdb/runs.json")).unwrap();
    for run in runs {
        let (ending, _end) = Ending::by_hand().unwrap();
        let clock = Clock::by_hand(UNIX_EPOCH);
        let asked = Arc::new(Mutex::new((Vec::new(), run.answers.clone())));
        let served = asked.clone();
        let transport = move |request: &Request| {
            let mut served = served.lock().unwrap();
            let Some(Key::Query(name, _)) = &request.key else {
                panic!("the key is in the query")
            };
            let path = request.address.strip_prefix(BLOCK.base).unwrap();
            served
                .0
                .push(path.replacen('?', &format!("?{name}=KEY&"), 1));
            let step = served.1.pop_front().ok_or("there is no other answer")?;
            Ok(Response {
                status: step.status,
                headers: Vec::new(),
                body: Box::new(std::io::Cursor::new(step.body)),
            })
        };
        let access = Access {
            transport: Arc::new(transport),
            clock: clock.clone(),
            ending,
            counted: Arc::new(|_| ()),
        };
        let account = Account {
            block: &BLOCK,
            base: BLOCK.base.to_owned(),
            key: "s3cret".to_owned(),
        };
        let omdb = Omdb::new(&access, &account);
        // The facts ask OMDb only for what it serves, and only with an id.
        let asks = run
            .asks
            .iter()
            .zip(&run.results)
            .filter(|((fact, imdb), _)| fact != "credits" && !imdb.is_empty());
        let mut spent = false;
        for ((fact, imdb), want) in asks {
            // Nobody asks it again after its day is spent.
            if spent {
                assert_eq!(want, "nothing");
                continue;
            }
            let result = match omdb.title(imdb.trim()) {
                Ok(Some(title)) if values_of(&title, fact).held => "found",
                Ok(_) => "nothing",
                Err(Unanswered::Spent) => "spent",
                Err(Unanswered::Failed(_)) => "error",
            };
            assert_eq!(result, want, "{fact} of {imdb}");
            spent = result == "spent";
        }
        assert_eq!(asked.lock().unwrap().0, run.requests);
        assert_eq!(clock.waited().len() + 1, run.requests.len());
    }
}
