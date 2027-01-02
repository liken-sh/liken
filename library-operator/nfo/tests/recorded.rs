//! Hard documents, and everything that is read from each one and written to it.
//!
//! The answers in `testdata/recorded.json` are those of the reader that wrote
//! the ledgers of every library before this crate. A hash in a ledger has to
//! stay the hash of the same bytes, or a fact takes its own elements for a
//! person's and never writes them again. So an answer here doesn't change.

mod answer;

use serde_json::Value;

#[test]
fn every_document_has_its_recorded_answer() {
    let cases: Vec<Value> =
        serde_json::from_str(include_str!("../testdata/recorded.json")).unwrap();
    assert!(!cases.is_empty());
    for case in cases {
        let document = match case["hex"].as_str() {
            Some(digits) => unhex(digits),
            None => case["document"].as_str().unwrap_or_default().into(),
        };
        let answer = answer::answer(&document);
        let recorded = case["answer"].as_object().unwrap();
        assert_eq!(recorded.len(), answer.as_object().unwrap().len());
        for (part, recorded) in recorded {
            assert_eq!(answer[part], *recorded, "{part} of {}", case["name"]);
        }
    }
}

fn unhex(digits: &str) -> Vec<u8> {
    let pairs = digits.as_bytes().chunks(2);
    pairs
        .map(|pair| u8::from_str_radix(std::str::from_utf8(pair).unwrap(), 16).unwrap())
        .collect()
}
