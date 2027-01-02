use std::cell::RefCell;
use std::collections::BTreeMap;

use media_screen::{Moment, Refused, Waker};
use serde_json::{Value, json};

use super::*;
use crate::catalog::Pair;
use crate::sample;

// A bus that keeps the topics it was given.
#[derive(Debug, Default)]
struct Topics(RefCell<Vec<String>>);

impl Bus for Topics {
    fn drain(&self) -> Vec<Moment> {
        Vec::new()
    }

    fn sleep(&self) {}

    fn event(&self, topic: &str, _payload: Vec<u8>) -> Result<(), Refused> {
        self.0.borrow_mut().push(topic.to_string());
        Ok(())
    }

    fn state(&self, topic: &str, _payload: Vec<u8>) {
        self.0.borrow_mut().push(topic.to_string());
    }

    fn record(&self, topic: &str, _payload: Vec<u8>) {
        self.0.borrow_mut().push(topic.to_string());
    }

    fn wake_on_delivery(&self, _wake: Waker) {}
}

fn press(name: &str, act: Act) -> Press {
    Press {
        name: name.into(),
        work: ("test/films".into(), "movie:tmdb:2101".into()),
        message: progress::Press {
            act,
            player: "den".into(),
            at: 1_766_500_000,
        },
    }
}

fn message(press: &Press) -> Value {
    serde_json::from_slice(&press.message.payload()).unwrap()
}

#[test]
fn a_recommendation_names_the_work_by_its_aliases() {
    let press = press(
        "recommend-den-1",
        Act::Recommend {
            kind: Kind::Movie,
            from: vec!["ada".into()],
            to: vec!["bo".into()],
            aliases: BTreeMap::from([("tmdb".into(), "2101".into())]),
        },
    );
    assert_eq!(
        message(&press),
        json!({
            "act": "recommend", "kind": "movie", "player": "den",
            "from": ["ada"], "to": ["bo"], "aliases": {"tmdb": "2101"},
            "at": 1_766_500_000,
        })
    );
    assert_eq!(
        topic("liken/library/recommendations/house", &press.name),
        "liken/library/recommendations/house/recommend-den-1"
    );
}

#[test]
fn a_withdraw_names_each_row_it_takes_back() {
    let press = press(
        "withdraw-den-2",
        Act::Withdraw {
            rows: vec![Pair {
                recommendation: "recommend-den-1".into(),
                recommender: "ada".into(),
                recipient: "bo".into(),
            }],
        },
    );
    assert_eq!(
        message(&press),
        json!({
            "act": "withdraw", "player": "den", "at": 1_766_500_000,
            "rows": [{"recommendation": "recommend-den-1", "recommender": "ada", "recipient": "bo"}],
        })
    );
}

#[test]
fn a_choice_that_cannot_go_out_is_not_held() {
    let room = Room {
        here: vec!["ada".into()],
        known: vec!["ada".into(), "bo".into()],
    };
    let chosen = vec!["bo".to_string()];
    let choice = |id: &'static str, chosen: &'static [String]| Choice {
        library: "sample/features",
        id,
        kind: Kind::Movie,
        room: &room,
        chosen,
    };
    let chosen: &'static [String] = Box::leak(chosen.into_boxed_slice());
    let bus = Topics::default();
    // The sample recommended the first film to bo already, and it names no
    // work at a provider.
    let cases = [
        ("movie:sample:0001", "branch", true, Sent::Unchanged),
        (
            "movie:sample:0100",
            "branch",
            false,
            Sent::Not("this run has no bus"),
        ),
        (
            "movie:sample:0100",
            "",
            true,
            Sent::Not("the operator named no recommendations topic"),
        ),
        (
            "movie:sample:0100",
            "branch",
            true,
            Sent::Not("the catalog holds no alias for it"),
        ),
    ];
    for (id, branch, connected, expected) in cases {
        let mut presses = Presses::new(branch.into(), "den".into());
        let bus: Option<&dyn Bus> = if connected { Some(&bus) } else { None };
        let sent = presses.choose(&mut sample::Catalog, bus, &choice(id, chosen), "1", 1);
        assert_eq!(sent, expected);
        assert!(presses.held().is_empty());
    }
    assert!(bus.0.borrow().is_empty());
}
