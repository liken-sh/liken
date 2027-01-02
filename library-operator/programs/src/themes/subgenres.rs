//! The subgenres of the Catalog: the strips that a household adds to the home page, and the rule
//! that puts a title in each.

use nfo::case::equal;
use serde::Deserialize;

use super::score::{Subject, THRESHOLD};
use crate::catalog::titles::ThemePoint;
use crate::environment::Environment;

/// The list as JSON. The operator sets the variable only for a Catalog that has a subgenre.
const VARIABLE: &str = "LIBRARY_SUBGENRES";

/// The `picture` of a subgenre of films in black and white.
const BLACK_AND_WHITE: &str = "BlackAndWhite";

/// One subgenre. A title is in it when it has one of the keywords as a whole tag, when its pictures
/// fit, or when it is a film that is short enough.
#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Subgenre {
    pub theme: String,
    /// The heading of its strip.
    pub name: String,
    #[serde(deserialize_with = "or_default")]
    pub keywords: Vec<String>,
    pub picture: String,
    /// The length of the longest film in it, and 0 where the length says nothing.
    pub max_minutes: i64,
}

fn or_default<'de, D: serde::Deserializer<'de>>(read: D) -> Result<Vec<String>, D::Error> {
    Ok(Option::deserialize(read)?.unwrap_or_default())
}

/// Reads the list. A variable that is set and has no subgenre is a list that was lost, and a
/// program that scored the titles without it would delete the rows of every strip. So that is an
/// error, and the program does no work.
pub fn of_the_container(environment: &Environment) -> Result<Vec<Subgenre>, String> {
    let Some(list) = environment.given(VARIABLE) else {
        return Ok(Vec::new());
    };
    let said =
        |why: &str| format!("could not read {VARIABLE}, the subgenres of the Catalog: {why}");
    let read: Vec<Subgenre> =
        serde_json::from_str(list).map_err(|error| said(&error.to_string()))?;
    if read.is_empty() {
        return Err(said("the variable is set and has no subgenre"));
    }
    Ok(read)
}

impl Subgenre {
    /// The sign that the title is in the subgenre. A tag, a picture, and a length are each about the
    /// whole title, so one is enough. A class of Wikidata says more than a keyword, so it is the
    /// sign that a person reads where the title has both.
    pub(super) fn point(&self, subject: &Subject) -> Option<ThemePoint> {
        let point = |signal, detail| ThemePoint {
            signal,
            points: THRESHOLD,
            detail,
        };
        let mut named = subject
            .tags
            .iter()
            .filter(|tag| self.names(&tag.name))
            .peekable();
        let first = named.peek().map(|tag| point("keyword", tag.name.clone()));
        if let Some(class) = named.find(|tag| tag.class) {
            return Some(point("class", class.name.clone()));
        }
        first
            .or_else(|| {
                let share = (self.picture == BLACK_AND_WHITE)
                    .then(|| subject.black_and_white())
                    .flatten()?;
                Some(point(
                    "picture",
                    format!("{share}% of the pictures have no color"),
                ))
            })
            .or_else(|| {
                let minutes = subject
                    .minutes()
                    .filter(|minutes| *minutes <= self.max_minutes)?;
                (self.max_minutes > 0).then(|| point("length", format!("{minutes} min")))
            })
    }

    fn names(&self, tag: &str) -> bool {
        self.keywords
            .iter()
            .any(|keyword| equal(keyword.trim(), tag.trim()))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_list_that_was_lost_is_an_error() {
        let read = |value: Option<&str>| {
            let environment = match value {
                Some(value) => Environment::from([(VARIABLE, value)]),
                None => Environment::from([]),
            };
            of_the_container(&environment)
        };
        assert_eq!(read(None), Ok(Vec::new()));
        for lost in ["", " ", "[]", "null", "{"] {
            assert!(read(Some(lost)).is_err(), "{lost:?}");
        }
        let heist = Subgenre {
            theme: "heist".into(),
            name: "Heists".into(),
            keywords: vec!["heist".into()],
            ..Default::default()
        };
        assert_eq!(
            read(Some(
                r#"[{"theme":"heist","name":"Heists","keywords":["heist"]}]"#
            )),
            Ok(vec![heist])
        );
    }
}
