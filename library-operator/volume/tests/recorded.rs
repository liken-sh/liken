//! Files in YAML, with what the Go library yaml.v3 read from each and wrote back, in
//! `testdata/yaml.json`. This crate reads the same from each, and writes the same
//! bytes.

use serde::Deserialize;
use volume::{Billing, Contributor, Error, Ledger};

#[derive(Deserialize)]
struct Case {
    name: String,
    file: String,
    r#in: String,
    out: String,
    #[serde(default)]
    refused: bool,
}

fn answer(file: &str, text: &str) -> Result<String, Error> {
    let bytes = text.as_bytes();
    match file {
        "ledger" => Ok(Ledger::parse(bytes, "identity")?.to_yaml()),
        "contributor" => Ok(Contributor::parse(bytes)?.to_yaml()),
        "billing" => Ok(Billing::parse(bytes)?.to_yaml()),
        other => panic!("there is no file {other:?}"),
    }
}

// The first line that is not the same.
fn difference(case: &Case) -> Option<String> {
    let name = &case.name;
    match answer(&case.file, &case.r#in) {
        Err(_) if case.refused => None,
        Err(error) => Some(format!("{name}: only this crate refuses it: {error}")),
        Ok(text) if case.refused => Some(format!("{name}: only Go refuses it: {text:?}")),
        Ok(text) if text == case.out => None,
        Ok(text) => {
            let mut lines = case.out.lines().zip(text.lines());
            let (go, own) = lines.find(|(go, own)| go != own).unwrap_or(("", ""));
            Some(format!("{name}: Go writes {go:?}, and this crate {own:?}"))
        }
    }
}

#[test]
fn each_file_reads_and_writes_as_in_go() {
    let cases: Vec<Case> = serde_json::from_str(include_str!("../testdata/yaml.json")).unwrap();
    let differences: Vec<_> = cases.iter().filter_map(difference).collect();
    assert!(cases.len() > 300);
    assert!(differences.is_empty(), "{}", differences.join("\n"));
}
