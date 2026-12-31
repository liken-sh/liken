//! JSON that a program can't read, in an error without its values.
//!
//! serde quotes a value of the wrong type. That value can be what somebody typed, such as
//! the name of a song or a password by mistake, and errors go into logs, a status, and the
//! screen. So the errors here have only the place of the value and the names of the types.

use serde::de::DeserializeOwned;
use serde_json::Value;

pub(crate) fn from_slice<T: DeserializeOwned>(text: &[u8]) -> Result<T, String> {
    let mut reader = serde_json::Deserializer::from_slice(text);
    let value = serde_path_to_error::deserialize(&mut reader).map_err(|error| describe(&error))?;
    reader.end().map_err(|error| without_values(&error))?;
    Ok(value)
}

pub(crate) fn from_value<T: DeserializeOwned>(value: Value) -> Result<T, String> {
    serde_path_to_error::deserialize(value).map_err(|error| describe(&error))
}

/// Takes away each field with `null`, which means the same as no field.
pub(crate) fn without_nulls(value: &mut Value) {
    match value {
        Value::Object(fields) => {
            fields.retain(|_, field| !field.is_null());
            fields.values_mut().for_each(without_nulls);
        }
        Value::Array(values) => values.iter_mut().for_each(without_nulls),
        _ => {}
    }
}

fn describe(error: &serde_path_to_error::Error<serde_json::Error>) -> String {
    let what = without_values(error.inner());
    // The path is a dot when the whole text is wrong.
    match error.path().to_string().as_str() {
        "." => what,
        path => format!("{path}: {what}"),
    }
}

/// What serde says about a value, without the value. Only the kinds of errors that this
/// knows keep their text, because any other one can quote it.
pub(crate) fn without_values(error: &serde_json::Error) -> String {
    let text = error.to_string();
    if !error.is_data() || text.starts_with("missing field ") {
        return text;
    }
    for what in [
        "invalid type",
        "invalid value",
        "invalid length",
        "unknown variant",
    ] {
        let Some(rest) = text.strip_prefix(what) else {
            continue;
        };
        // The value itself can have these words in it, and the types come last.
        let Some((found, expected)) = rest.rsplit_once(", expected ") else {
            continue;
        };
        // The name of the found type ends where the value begins.
        let found = found.split(['`', '"']).next().unwrap_or_default();
        return format!("{what}{}, expected {expected}", found.trim_end());
    }
    "the value isn't a valid one".to_string()
}

#[cfg(test)]
mod tests {
    use super::*;
    use jiff::Timestamp;
    use serde::Deserialize;

    #[derive(Deserialize, Debug)]
    #[serde(rename_all = "camelCase")]
    #[expect(dead_code, reason = "the tests read only the errors")]
    struct Thing {
        #[serde(default)]
        names: Vec<u8>,
        #[serde(default)]
        at: Option<Timestamp>,
        #[serde(default)]
        color: Option<Color>,
        #[serde(default)]
        pair: Option<(u8, u8)>,
        must: bool,
    }

    #[derive(Deserialize, Debug)]
    #[serde(rename_all = "camelCase")]
    enum Color {
        Red,
        Green,
    }

    #[test]
    fn an_error_has_the_place_and_the_types() {
        let cases = [
            (
                r#"{"names": [1, "secret, expected `secret` \"secret"]}"#,
                "names[1]: invalid type: string, expected u8",
            ),
            (
                r#"{"names": [1, 777]}"#,
                "names[1]: invalid value: integer, expected u8",
            ),
            (
                r#"{"names": 7.77}"#,
                "names: invalid type: floating point, expected a sequence",
            ),
            (
                r#"{"names": null}"#,
                "names: invalid type: null, expected a sequence",
            ),
            (r#"{"at": "secret"}"#, "at: the value isn't a valid one"),
            (
                r#"{"color": "secret"}"#,
                "color: unknown variant, expected `red` or `green`",
            ),
            (
                r#"{"pair": [1]}"#,
                "pair: invalid length 1, expected a tuple of size 2",
            ),
            (r"{}", "missing field `must`"),
            (r#""secret""#, "invalid type: string, expected struct Thing"),
        ];
        for (text, want) in cases {
            let value: Value = serde_json::from_str(text).unwrap();
            for got in [
                from_value::<Thing>(value).unwrap_err(),
                from_slice::<Thing>(text.as_bytes()).unwrap_err(),
            ] {
                // Only the one from a text has the line and the column.
                assert!(got.starts_with(want), "{text}: {got}, want {want}");
                assert!(!got.contains("secret") && !got.contains("777"), "{got}");
            }
        }
    }

    #[test]
    fn a_text_that_is_no_json_has_its_place() {
        for (text, want) in [
            (r#"{"must": secret}"#, "expected value at line 1 column 10"),
            (
                r#"{"must": true} secret"#,
                "trailing characters at line 1 column 16",
            ),
            (
                r#"{"must": "#,
                "EOF while parsing a value at line 1 column 9",
            ),
        ] {
            let got = from_slice::<Thing>(text.as_bytes()).unwrap_err();
            assert!(got.ends_with(want), "{got}, want {want}");
        }
    }
}
