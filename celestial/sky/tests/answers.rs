//! Checks the default answers of the Go fake in client/clienttest/. Each
//! file in answers/ has a question and its answer, and the server has to
//! give exactly that answer. `make answers` writes the answers again after
//! a change to the calculations.

use std::fs;

use serde_json::{Value, json};
use sky::orientation::Orientation;
use sky::sky::{QUESTIONS, Sky};

/// The orientation is fixed, so a new table of it doesn't change a file.
/// The values are close to the real ones of 2026-12-22.
fn sky() -> Sky {
    Sky::new(Orientation::Fixed {
        ut1_minus_utc_seconds: 0.05,
        pole_x_arcseconds: 0.1,
        pole_y_arcseconds: 0.3,
    })
}

#[test]
fn the_fake_gives_the_answers_of_the_server() {
    let write = std::env::var_os("SKY_WRITE_ANSWERS").is_some();
    for name in QUESTIONS {
        let root = env!("CARGO_MANIFEST_DIR");
        let path = format!("{root}/client/clienttest/answers/{name}.json");
        let file: Value = serde_json::from_str(&fs::read_to_string(&path).unwrap()).unwrap();
        let question = &file["question"];
        let answer = sky().ask(name, question.to_string().as_bytes()).unwrap();
        if write {
            let file = json!({"question": question, "answer": answer});
            fs::write(&path, format!("{file:#}\n")).unwrap();
        } else {
            let hint = "Run `make answers` if the change is right";
            assert_eq!(file["answer"], answer, "{path} differs. {hint}");
        }
    }
}
