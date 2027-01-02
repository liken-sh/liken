//! The recorded arguments of testdata/arguments.json, for each setting of the environment.

use std::collections::HashMap;
use std::ffi::OsString;

use media_player::arguments::{Settings, build};
use serde::Deserialize;

#[derive(Deserialize)]
struct Case {
    name: String,
    environment: HashMap<String, String>,
    items: Vec<String>,
    arguments: Vec<String>,
}

fn os(texts: Vec<String>) -> Vec<OsString> {
    texts.into_iter().map(OsString::from).collect()
}

#[test]
fn the_arguments_are_the_recorded_ones() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../testdata/arguments.json")).unwrap();
    for case in cases {
        let settings = Settings::read(|name| case.environment.get(name).map(OsString::from));
        assert_eq!(
            build(&settings, &os(case.items)),
            os(case.arguments),
            "{}",
            case.name
        );
    }
}
