// A person recommends a title to somebody, or takes it back. The browser
// publishes each press retained on a topic of its own, and the recorder clears
// it once the store has it. The bus can deliver a press twice and in any order.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

use crate::message::{Message, Unreadable, null_is_empty};

/// What the aliases name. A provider can number its films and its series apart.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Kind {
    Movie,
    Series,
}

impl Kind {
    pub fn word(self) -> &'static str {
        match self {
            Self::Movie => "movie",
            Self::Series => "series",
        }
    }
}

/// One row of the store: who recommended the work to whom, and the name of the
/// press that did it.
#[derive(Debug, Clone, Default, PartialEq, Eq, PartialOrd, Ord, Serialize, Deserialize)]
#[serde(default)]
pub struct Pair {
    #[serde(deserialize_with = "null_is_empty")]
    pub recommendation: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub recommender: String,
    #[serde(deserialize_with = "null_is_empty")]
    pub recipient: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "act", rename_all = "lowercase")]
pub enum Act {
    Recommend {
        kind: Kind,
        #[serde(default, deserialize_with = "null_is_empty")]
        from: Vec<String>,
        #[serde(default, deserialize_with = "null_is_empty")]
        to: Vec<String>,
        #[serde(default, deserialize_with = "null_is_empty")]
        aliases: BTreeMap<String, String>,
    },
    /// Takes back the rows of earlier presses.
    Withdraw {
        #[serde(default, deserialize_with = "null_is_empty")]
        rows: Vec<Pair>,
    },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Press {
    #[serde(flatten)]
    pub act: Act,
    #[serde(default, deserialize_with = "null_is_empty")]
    pub player: String,
    /// The Unix second of the press.
    #[serde(default, deserialize_with = "null_is_empty")]
    pub at: i64,
}

impl Message for Press {
    /// Also refuses a press that has no row to write.
    fn read(payload: &[u8]) -> Result<Self, Unreadable> {
        let press: Self =
            serde_json::from_slice(payload).map_err(|error| Unreadable(error.to_string()))?;
        // The store says with a time of 0 that nobody took a pair back.
        if press.at <= 0 {
            return Err(Unreadable(format!("the time of the press is {}", press.at)));
        }
        let nothing = match &press.act {
            Act::Recommend { aliases, .. } if aliases.is_empty() => "the work has no alias",
            Act::Recommend { .. } if press.pairs("").is_empty() => {
                "nobody recommends it to anybody else"
            }
            Act::Withdraw { rows } if rows.is_empty() => "the withdraw names no row",
            _ => return Ok(press),
        };
        Err(Unreadable(nothing.into()))
    }
}

impl Press {
    /// The rows that the press with this name makes: everybody who recommends
    /// with everybody they recommend to, and nobody with themselves. None for a
    /// withdraw.
    pub fn pairs(&self, name: &str) -> Vec<Pair> {
        let Act::Recommend { from, to, .. } = &self.act else {
            return Vec::new();
        };
        from.iter()
            .flat_map(|recommender| to.iter().map(move |recipient| (recommender, recipient)))
            .filter(|(recommender, recipient)| recommender != recipient)
            .map(|(recommender, recipient)| Pair {
                recommendation: name.to_string(),
                recommender: recommender.clone(),
                recipient: recipient.clone(),
            })
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_press_with_nothing_to_write_is_refused() {
        let cases = [
            (
                r#"{"act":"recommend","kind":"movie","from":["a"],"to":["b"],"aliases":{"tmdb":"1"}}"#,
                "the time of the press is 0",
            ),
            (
                r#"{"act":"recommend","kind":"movie","from":["a"],"to":["b"],"at":1}"#,
                "the work has no alias",
            ),
            (
                r#"{"act":"recommend","kind":"movie","from":["a"],"to":["a"],"aliases":{"tmdb":"1"},"at":1}"#,
                "nobody recommends it to anybody else",
            ),
            (
                r#"{"act":"withdraw","rows":null,"at":1}"#,
                "the withdraw names no row",
            ),
        ];
        for (payload, expected) in cases {
            let error = Press::read(payload.as_bytes()).unwrap_err();
            assert_eq!(error.to_string(), expected);
        }
        for payload in [
            r#"{"act":"recommend","kind":"book","from":["a"],"to":["b"],"aliases":{"x":"1"},"at":1}"#,
            r#"{"act":"forget","at":1}"#,
            r#"[]"#,
        ] {
            assert!(Press::read(payload.as_bytes()).is_err(), "{payload}");
        }
    }

    #[test]
    fn everybody_recommends_to_everybody_else() {
        let press = Press::read(
            br#"{"act":"recommend","kind":"series","from":["a","b"],"to":["b","c"],"aliases":{"tvdb":"1"},"at":1}"#,
        )
        .unwrap();
        let pairs: Vec<_> = press
            .pairs("p")
            .into_iter()
            .map(|pair| (pair.recommender, pair.recipient))
            .collect();
        let expected = [("a", "b"), ("a", "c"), ("b", "c")];
        assert_eq!(pairs, expected.map(|(a, b)| (a.to_string(), b.to_string())));
    }

    #[test]
    fn a_withdraw_makes_no_pair() {
        let press = Press::read(br#"{"act":"withdraw","rows":[{}],"at":1}"#).unwrap();
        assert!(press.pairs("p").is_empty());
        assert_eq!(
            [Kind::Movie, Kind::Series].map(Kind::word),
            ["movie", "series"]
        );
    }
}
